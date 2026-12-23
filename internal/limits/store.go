package limits

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"time"
)

const (
	dirName = "claude-limits"

	lockAttempts = 25
	lockPause    = 10 * time.Millisecond
)

// Path returns the file that holds one Claude Code folder's limits. stateDir is
// the app's own directory.
func Path(stateDir, configDir string) string {
	if resolved, err := filepath.EvalSymlinks(configDir); err == nil {
		configDir = resolved
	}
	sum := sha256.Sum256([]byte(filepath.Clean(configDir)))
	return filepath.Join(stateDir, dirName, fmt.Sprintf("%x.json", sum[:8]))
}

// Load reads a stored record. A missing file is an empty record: nothing has
// been reported yet.
func Load(path string) (Record, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, nil
	}
	if err != nil {
		return Record{}, err
	}
	var record Record
	if err := json.Unmarshal(raw, &record); err != nil {
		return Record{}, fmt.Errorf("read %s: %w", path, err)
	}
	return record, nil
}

// Update merges a reading into the stored record. Only this user can read the
// file. A reader never sees a half-written one, and helpers of two sessions
// take turns.
func Update(path string, r Reading, now time.Time) error {
	if r.FiveHour == nil && r.SevenDay == nil {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	unlock, err := lock(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()

	// A damaged file is replaced: the next figures are worth more.
	old, err := Load(path)
	if err != nil {
		old = Record{}
	}
	next := Merge(old, r, now)
	if err == nil && reflect.DeepEqual(old, next) {
		return nil
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomically(path, append(data, '\n'))
}

// writeAtomically is for the holder of the lock, so one fixed name for the
// unfinished file is enough. If the helper is stopped halfway, the next update
// writes over what it left.
func writeAtomically(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return nil
}

// lock waits briefly, never long: Claude Code's status line waits for us.
func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for range lockAttempts {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil // closing releases the lock
		}
		time.Sleep(lockPause)
	}
	f.Close()
	return nil, fmt.Errorf("limits file is busy: %w", err)
}
