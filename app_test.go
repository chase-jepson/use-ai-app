package main

import (
	"testing"
	"time"

	"use-ai/internal/config"
	"use-ai/internal/monitor"
)

// Two providers each have an account labelled "Personal". They must not share
// alerts.
func TestAlertTrackerIsPerAccountNotPerLabel(t *testing.T) {
	tracker := monitor.NewTracker([]int{75})
	resets := time.Now().Add(time.Hour)
	now := time.Now()

	claude := config.Account{Label: "Personal", Provider: config.ProviderClaude}
	codex := config.Account{Label: "Personal", Provider: config.ProviderCodex}

	if got := tracker.Check(claude.ID(), "weekly", 80, resets, now); got == nil {
		t.Fatal("first account did not alert")
	}
	if got := tracker.Check(codex.ID(), "weekly", 80, resets, now); got == nil {
		t.Fatal("second account was silenced by the first account's alert")
	}
}

func TestAccountIDCombinesProviderAndLabel(t *testing.T) {
	a := config.Account{Label: "Work", Provider: config.ProviderCodex}
	if got, want := a.ID(), "codex:Work"; got != want {
		t.Fatalf("ID() = %q, want %q", got, want)
	}
}

// Two Codex folders signed in to one account show two identical cards. That is
// a sign-in mistake, not a UI bug, and the badge says so.
func TestMarkDuplicatesFlagsSameProviderAccountRef(t *testing.T) {
	accounts := []AccountDTO{
		{ID: "codex:Work", Provider: "codex", AccountRef: "acct-1"},
		{ID: "codex:Personal", Provider: "codex", AccountRef: "acct-1"},
	}
	markDuplicates(accounts)

	for _, acct := range accounts {
		if !acct.Duplicate {
			t.Errorf("account %q: Duplicate = false, want true", acct.ID)
		}
	}
}

func TestMarkDuplicatesLeavesDistinctAccountRefsAlone(t *testing.T) {
	accounts := []AccountDTO{
		{ID: "codex:Work", Provider: "codex", AccountRef: "acct-1"},
		{ID: "codex:Personal", Provider: "codex", AccountRef: "acct-2"},
	}
	markDuplicates(accounts)

	for _, acct := range accounts {
		if acct.Duplicate {
			t.Errorf("account %q: Duplicate = true, want false", acct.ID)
		}
	}
}

// An account that could not be read carries an empty AccountRef and
// must never be called a duplicate of another failure.
func TestMarkDuplicatesIgnoresEmptyAccountRef(t *testing.T) {
	accounts := []AccountDTO{
		{ID: "codex:Work", Provider: "codex", AccountRef: ""},
		{ID: "codex:Personal", Provider: "codex", AccountRef: ""},
	}
	markDuplicates(accounts)

	for _, acct := range accounts {
		if acct.Duplicate {
			t.Errorf("account %q: Duplicate = true, want false for empty AccountRef", acct.ID)
		}
	}
}

// A transient error must not make a genuine duplicate's badge flicker off:
// degraded() falls back to lastGood for display fields, and AccountRef has to
// be one of them or markDuplicates loses track of the account until the next
// successful poll.
func TestDegradedPreservesAccountRefForDuplicateDetection(t *testing.T) {
	app := NewApp()
	app.lastGood["codex:Work"] = AccountDTO{
		ID:         "codex:Work",
		Provider:   "codex",
		AccountRef: "acct-1",
		OK:         true,
	}

	dto := app.degraded(AccountDTO{ID: "codex:Work", Provider: "codex"}, "network error", time.Now())

	if dto.AccountRef != "acct-1" {
		t.Fatalf("degraded() AccountRef = %q, want %q", dto.AccountRef, "acct-1")
	}
}

// Two accounts that are genuine duplicates must still be flagged as such
// after one of them goes through degraded() on a transient error — otherwise
// the duplicate warning badge blinks in and out across polls.
func TestDegradedAccountStillFlaggedAsDuplicate(t *testing.T) {
	app := NewApp()
	app.lastGood["codex:Work"] = AccountDTO{
		ID:         "codex:Work",
		Provider:   "codex",
		AccountRef: "acct-1",
		OK:         true,
	}

	degraded := app.degraded(AccountDTO{ID: "codex:Work", Provider: "codex"}, "network error", time.Now())
	healthy := AccountDTO{ID: "codex:Personal", Provider: "codex", AccountRef: "acct-1", OK: true}

	accounts := []AccountDTO{degraded, healthy}
	markDuplicates(accounts)

	for _, acct := range accounts {
		if !acct.Duplicate {
			t.Errorf("account %q: Duplicate = false, want true", acct.ID)
		}
	}
}
