// Package monitor tracks threshold crossings so each alert fires exactly once
// per rate-limit window.
package monitor

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"
)

// Event is a threshold crossing that should produce a notification.
type Event struct {
	Account   string
	Window    string // "session" or "weekly"
	Threshold int
	Percent   int
	ResetsAt  time.Time
}

// Tracker remembers which (account, window-instance, threshold) alerts fired.
// A window instance is identified by its resets_at time, so a new window
// automatically re-arms its alerts. With a state path, fired alerts persist
// across app restarts — a relaunch must not re-notify inside the same window.
type Tracker struct {
	mu         sync.Mutex
	thresholds []int
	fired      map[string]time.Time // key -> resetsAt, kept for pruning
	path       string               // "" = in-memory only
}

// NewTracker returns an in-memory tracker for the given thresholds.
func NewTracker(thresholds []int) *Tracker {
	sorted := append([]int(nil), thresholds...)
	sort.Ints(sorted)
	return &Tracker{
		thresholds: sorted,
		fired:      map[string]time.Time{},
	}
}

// NewPersistentTracker returns a tracker whose fired-alert state survives
// restarts via the given JSON file.
func NewPersistentTracker(thresholds []int, path string) *Tracker {
	t := NewTracker(thresholds)
	t.path = path
	raw, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(raw, &t.fired)
	}
	return t
}

// persist writes the fired map; call with mu held.
func (t *Tracker) persist() {
	if t.path == "" {
		return
	}
	data, err := json.MarshalIndent(t.fired, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(t.path, data, 0o600)
}

// Check records the current percent and returns at most one Event: the
// highest threshold newly crossed for this window instance. Crossing several
// thresholds at once marks all of them fired but alerts only the highest, so
// a jump from 10% to 95% produces one notification, not two.
func (t *Tracker) Check(account, window string, percent int, resetsAt time.Time, now time.Time) *Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune(now)

	var highest *Event
	for _, threshold := range t.thresholds {
		if percent < threshold {
			continue
		}
		key := fmt.Sprintf("%s|%s|%d|%d", account, window, threshold, resetsAt.Unix())
		if _, done := t.fired[key]; done {
			continue
		}
		t.fired[key] = resetsAt
		highest = &Event{
			Account:   account,
			Window:    window,
			Threshold: threshold,
			Percent:   percent,
			ResetsAt:  resetsAt,
		}
	}
	if highest != nil {
		t.persist()
	}
	return highest
}

// prune drops entries whose window already reset.
func (t *Tracker) prune(now time.Time) {
	for key, resetsAt := range t.fired {
		if now.After(resetsAt) {
			delete(t.fired, key)
		}
	}
}
