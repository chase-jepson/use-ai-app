package tokencount

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var base = time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)

func line(id, model string, ts time.Time, in, out, cacheRead, cacheWrite int64) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":%q,"model":%q,"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d}}}`,
		ts.Format(time.RFC3339), id, model, in, out, cacheRead, cacheWrite)
}

func writeTranscript(t *testing.T, dir, name string, lines ...string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := ""
	for _, l := range lines {
		content += l + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSumWindowAndFamilies(t *testing.T) {
	configDir := t.TempDir()
	writeTranscript(t, configDir, "projects/p1/session.jsonl",
		line("m1", "claude-fable-5", base, 100, 50, 1000, 200),                    // in window: 1350
		line("m2", "claude-opus-4-8", base.Add(time.Hour), 10, 5, 100, 0),         // in window: 115
		line("m3", "claude-fable-5", base.Add(-10*time.Hour), 999, 999, 999, 999), // before window
		`not json at all`,
		`{"type":"user","timestamp":"2026-07-28T12:00:00Z"}`,
	)
	// Agent transcripts count too — subagents drain the same quota.
	writeTranscript(t, configDir, "projects/p1/agent-abc.jsonl",
		line("m4", "claude-sonnet-5", base.Add(2*time.Hour), 20, 10, 0, 0), // 30
	)

	s := NewScanner()
	s.Refresh(configDir, base.Add(-24*time.Hour))

	got := s.Sum(configDir, base.Add(-time.Hour), base.Add(3*time.Hour))
	// In = input + cache read + cache write; Out = output tokens.
	wantIn := int64((100 + 1000 + 200) + (10 + 100 + 0) + (20 + 0 + 0))
	wantOut := int64(50 + 5 + 10)
	if got.All.In != wantIn || got.All.Out != wantOut {
		t.Errorf("All = %+v, want In=%d Out=%d", got.All, wantIn, wantOut)
	}
	if f := got.ByFamily["fable"]; f.In != 1300 || f.Out != 50 {
		t.Errorf("fable = %+v, want In=1300 Out=50", f)
	}
	if o := got.ByFamily["opus"]; o.In != 110 || o.Out != 5 {
		t.Errorf("opus = %+v", o)
	}
	if sn := got.ByFamily["sonnet"]; sn.In != 20 || sn.Out != 10 {
		t.Errorf("sonnet = %+v", sn)
	}
}

func TestDuplicateMessageIDCountedOnce(t *testing.T) {
	configDir := t.TempDir()
	dup := line("same-id", "claude-fable-5", base, 100, 100, 0, 0)
	writeTranscript(t, configDir, "projects/p/s.jsonl", dup, dup, dup)

	s := NewScanner()
	s.Refresh(configDir, base.Add(-time.Hour))

	if got := s.Sum(configDir, base.Add(-time.Hour), base.Add(time.Hour)); got.All.In != 100 || got.All.Out != 100 {
		t.Errorf("All = %+v, want In=100 Out=100 (dedup by message id)", got.All)
	}
}

func TestIncrementalReparseOnChange(t *testing.T) {
	configDir := t.TempDir()
	path := writeTranscript(t, configDir, "projects/p/s.jsonl",
		line("m1", "claude-fable-5", base, 100, 0, 0, 0))

	s := NewScanner()
	s.Refresh(configDir, base.Add(-time.Hour))
	if got := s.Sum(configDir, base.Add(-time.Hour), base.Add(time.Hour)); got.All.In != 100 {
		t.Fatalf("initial In = %d", got.All.In)
	}

	// Append a message; bump mtime to force detection.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(f, line("m2", "claude-fable-5", base.Add(time.Minute), 50, 0, 0, 0))
	f.Close()
	if err := os.Chtimes(path, time.Now(), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	s.Refresh(configDir, base.Add(-time.Hour))
	if got := s.Sum(configDir, base.Add(-time.Hour), base.Add(time.Hour)); got.All.In != 150 {
		t.Errorf("after append In = %d, want 150", got.All.In)
	}
}

func TestOldFilesSkipped(t *testing.T) {
	configDir := t.TempDir()
	path := writeTranscript(t, configDir, "projects/p/old.jsonl",
		line("m1", "claude-fable-5", base, 100, 0, 0, 0))
	old := base.Add(-48 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}

	s := NewScanner()
	s.Refresh(configDir, base.Add(-time.Hour)) // oldest is after the file's mtime

	if got := s.Sum(configDir, base.Add(-time.Hour), base.Add(time.Hour)); got.All.In != 0 || got.All.Out != 0 {
		t.Errorf("All = %+v, want zero (file predates window)", got.All)
	}
}

func TestAccountsIsolated(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	writeTranscript(t, dirA, "projects/p/s.jsonl", line("m1", "claude-fable-5", base, 100, 0, 0, 0))
	writeTranscript(t, dirB, "projects/p/s.jsonl", line("m2", "claude-fable-5", base, 7, 0, 0, 0))

	s := NewScanner()
	s.Refresh(dirA, base.Add(-time.Hour))
	s.Refresh(dirB, base.Add(-time.Hour))

	if got := s.Sum(dirA, base.Add(-time.Hour), base.Add(time.Hour)); got.All.In != 100 {
		t.Errorf("dirA In = %d, want 100", got.All.In)
	}
	if got := s.Sum(dirB, base.Add(-time.Hour), base.Add(time.Hour)); got.All.In != 7 {
		t.Errorf("dirB In = %d, want 7", got.All.In)
	}
}
