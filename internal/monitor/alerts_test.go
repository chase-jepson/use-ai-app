package monitor

import (
	"path/filepath"
	"testing"
	"time"
)

var (
	now      = time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	resetsAt = now.Add(2 * time.Hour)
)

func TestFiresOncePerThreshold(t *testing.T) {
	tr := NewTracker([]int{75, 90})

	if e := tr.Check("Work", "session", 80, resetsAt, now); e == nil || e.Threshold != 75 {
		t.Fatalf("first check = %+v, want 75 crossing", e)
	}
	if e := tr.Check("Work", "session", 82, resetsAt, now); e != nil {
		t.Fatalf("repeat check fired again: %+v", e)
	}
	if e := tr.Check("Work", "session", 91, resetsAt, now); e == nil || e.Threshold != 90 {
		t.Fatalf("90 crossing = %+v", e)
	}
}

func TestBigJumpFiresOnlyHighest(t *testing.T) {
	tr := NewTracker([]int{75, 90})

	e := tr.Check("Work", "session", 95, resetsAt, now)
	if e == nil || e.Threshold != 90 {
		t.Fatalf("jump to 95 = %+v, want single 90 event", e)
	}
	// Both thresholds must now be marked, not just 90.
	if e := tr.Check("Work", "session", 95, resetsAt, now); e != nil {
		t.Fatalf("75 fired later despite the jump: %+v", e)
	}
}

func TestNewWindowRearms(t *testing.T) {
	tr := NewTracker([]int{75, 90})
	tr.Check("Work", "session", 80, resetsAt, now)

	later := resetsAt.Add(time.Minute)
	newReset := later.Add(5 * time.Hour)
	if e := tr.Check("Work", "session", 76, newReset, later); e == nil {
		t.Fatal("new window did not re-arm the 75 alert")
	}
}

// Pins the relaunch-spam bug: an alert that fired before a restart must not
// fire again for the same window instance in a fresh tracker.
func TestPersistedStateSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alert-state.json")

	first := NewPersistentTracker([]int{75, 90}, path)
	if e := first.Check("Personal", "weekly", 94, resetsAt, now); e == nil {
		t.Fatal("first run should fire")
	}

	restarted := NewPersistentTracker([]int{75, 90}, path)
	if e := restarted.Check("Personal", "weekly", 94, resetsAt, now); e != nil {
		t.Fatalf("relaunch re-fired the same alert: %+v", e)
	}

	// A new window after restart must still alert.
	later := resetsAt.Add(time.Minute)
	if e := restarted.Check("Personal", "weekly", 94, later.Add(7*24*time.Hour), later); e == nil {
		t.Fatal("new window after restart should fire")
	}
}

func TestAccountsAndWindowsIndependent(t *testing.T) {
	tr := NewTracker([]int{75})
	if e := tr.Check("Work", "session", 80, resetsAt, now); e == nil {
		t.Fatal("work session should fire")
	}
	if e := tr.Check("Personal", "session", 80, resetsAt, now); e == nil {
		t.Fatal("personal session should fire independently")
	}
	if e := tr.Check("Work", "weekly", 80, resetsAt, now); e == nil {
		t.Fatal("work weekly should fire independently")
	}
}
