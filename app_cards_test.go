package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"use-ai/internal/config"
	"use-ai/internal/limits"
	"use-ai/internal/monitor"
)

// cardApp is an App in a throwaway home with two accounts per provider. The
// Codex program is a script; the real one is never started.
func cardApp(t *testing.T, codexScript string) *App {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg := config.Defaults()
	for _, label := range []string{"Personal", "Work"} {
		dir := strings.ToLower(label)
		cfg.Accounts = append(cfg.Accounts, config.Account{
			Label: label, ConfigDir: filepath.Join(home, "claude-"+dir), Provider: config.ProviderClaude})
		cfg.CodexAccounts = append(cfg.CodexAccounts, config.Account{
			Label: label, ConfigDir: filepath.Join(home, "codex-"+dir), Provider: config.ProviderCodex})
	}
	if codexScript != "" {
		cfg.CodexBin = filepath.Join(home, "codex")
		if err := os.WriteFile(cfg.CodexBin, []byte("#!/bin/sh\n"+codexScript), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	app := NewApp()
	app.cfg = cfg
	app.tracker = nil // a test must not send notifications
	return app
}

func (a *App) card(t *testing.T, id string) AccountDTO {
	t.Helper()
	for _, card := range a.GetUsage().Accounts {
		if card.ID == id {
			return card
		}
	}
	t.Fatalf("no card %s", id)
	return AccountDTO{}
}

func saveLimits(t *testing.T, app *App, account int, five, seven *limits.Figure, measured time.Time) {
	t.Helper()
	path, err := limitsPath(app.cfg.Accounts[account].ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	r := limits.Reading{FiveHour: five, SevenDay: seven, MeasuredAt: measured}
	if err := limits.Update(path, r, measured); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeCardBeforeTheFirstReply(t *testing.T) {
	app := cardApp(t, "")
	app.refreshClaude()
	card := app.card(t, "claude:Personal")
	if !card.OK || card.Error != "" || card.Notice == "" {
		t.Errorf("want a calm notice, got %+v", card)
	}
	if card.Session != nil || card.Weekly != nil {
		t.Errorf("made-up numbers: %+v %+v", card.Session, card.Weekly)
	}
}

func TestClaudeCardsShowEachAccountsNumbersAndAge(t *testing.T) {
	app := cardApp(t, "")
	now := time.Now()
	measured := now.Add(-20 * time.Minute)
	saveLimits(t, app, 0, &limits.Figure{Percent: 23.5, ResetsAt: now.Add(time.Hour)}, &limits.Figure{Percent: 41.2, ResetsAt: now.Add(50 * time.Hour)}, measured)
	saveLimits(t, app, 1, &limits.Figure{Percent: 90, ResetsAt: now.Add(2 * time.Hour)}, nil, measured)
	app.refreshClaude()

	personal, work := app.card(t, "claude:Personal"), app.card(t, "claude:Work")
	if personal.Session == nil || personal.Session.Percent != 24 || personal.Weekly == nil || personal.Weekly.Percent != 41 {
		t.Errorf("personal: session %+v, weekly %+v", personal.Session, personal.Weekly)
	}
	if personal.Session != nil && personal.Session.AsOf != measured.Format(time.RFC3339) {
		t.Errorf("as of %s, want %s", personal.Session.AsOf, measured.Format(time.RFC3339))
	}
	if work.Session == nil || work.Session.Percent != 90 || work.Weekly != nil {
		t.Errorf("work: session %+v, weekly %+v", work.Session, work.Weekly)
	}
	if personal.Notice != "" || personal.Plan != "" || personal.WeeklyModel != nil {
		t.Errorf("card shows something it has no source for: %+v", personal)
	}
}

// 99% before the reset is not 99% now.
func TestPercentageIsDroppedAfterTheReset(t *testing.T) {
	app := cardApp(t, "")
	now := time.Now()
	saveLimits(t, app, 0, &limits.Figure{Percent: 99, ResetsAt: now.Add(-time.Minute)}, &limits.Figure{Percent: 50, ResetsAt: now.Add(time.Hour)}, now.Add(-time.Hour))
	app.refreshClaude()

	card := app.card(t, "claude:Personal")
	if card.Session == nil || !card.Session.Ended || card.Session.Percent != 0 {
		t.Errorf("session = %+v, want ended without a percentage", card.Session)
	}
	if card.Weekly == nil || card.Weekly.Ended || card.Weekly.Percent != 50 {
		t.Errorf("weekly = %+v", card.Weekly)
	}
}

func TestUnreadableLimitsAreAnError(t *testing.T) {
	app := cardApp(t, "")
	path, err := limitsPath(app.cfg.Accounts[0].ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{half"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.refreshClaude()
	if card := app.card(t, "claude:Personal"); card.OK || card.Error == "" {
		t.Errorf("card = %+v, want an error", card)
	}
	if card := app.card(t, "claude:Work"); !card.OK {
		t.Errorf("the other account suffers too: %+v", card)
	}
}

func TestWatcherNoticesNewLimits(t *testing.T) {
	app := cardApp(t, "")
	before := app.claudeFileTimes()
	saveLimits(t, app, 1, &limits.Figure{Percent: 1, ResetsAt: time.Now().Add(time.Hour)}, nil, time.Now())
	if app.claudeFileTimes() == before {
		t.Error("a new file was not noticed")
	}
}

// codexAnswer replies with 80% for the work account and 10% for the other.
func codexAnswer(resetsAt time.Time) string {
	return fmt.Sprintf(`read a; echo '{"id":0,"result":{}}'; read b; read c
case "$CODEX_HOME" in *work) p=80;; *) p=10;; esac
echo '{"id":1,"result":{"rateLimits":{"planType":"pro","primary":{"usedPercent":'$p',"windowDurationMins":300,"resetsAt":%d}}}}'
`, resetsAt.Unix())
}

func TestCodexCardsAskOncePerAccount(t *testing.T) {
	app := cardApp(t, codexAnswer(time.Now().Add(time.Hour)))
	app.refreshCodex()

	personal, work := app.card(t, "codex:Personal"), app.card(t, "codex:Work")
	if !personal.OK || personal.Plan != "Pro" || personal.Session == nil || personal.Session.Percent != 10 {
		t.Errorf("personal = %+v, session %+v", personal, personal.Session)
	}
	if !work.OK || work.Session == nil || work.Session.Percent != 80 || work.Session.AsOf == "" {
		t.Errorf("work = %+v, session %+v", work, work.Session)
	}
	if personal.Weekly != nil {
		t.Errorf("made-up weekly limit: %+v", personal.Weekly)
	}
}

func TestCodexProblemsAreExplained(t *testing.T) {
	signedOut := `read a; echo '{"id":0,"result":{}}'; read b; read c
echo '{"id":1,"error":{"code":-32600,"message":"codex account authentication required to read rate limits"}}'`
	for script, want := range map[string]string{"": "not found", signedOut: "signed out", "exit 1": "without an answer"} {
		app := cardApp(t, script)
		app.refreshCodex()
		card := app.card(t, "codex:Personal")
		if card.OK || !strings.Contains(card.Error, want) || card.Session != nil {
			t.Errorf("card = %+v, want error with %q and no numbers", card, want)
		}
	}
}

// When Codex stops working, the last numbers stay with their real age, but only
// until the limit resets.
func TestCodexKeepsLastNumbersUntilTheReset(t *testing.T) {
	resetsAt := time.Now().Add(time.Hour)
	app := cardApp(t, codexAnswer(resetsAt))
	app.refreshCodex()
	first := app.card(t, "codex:Work")
	if first.Session == nil {
		t.Fatalf("no session to begin with: %+v", first)
	}

	later := app.degraded(AccountDTO{ID: "codex:Work"}, "offline", time.Now().Add(30*time.Minute))
	if !later.Stale || later.Session == nil || later.Session.Percent != 80 || later.Session.AsOf != first.Session.AsOf {
		t.Errorf("before the reset: %+v, session %+v", later, later.Session)
	}
	after := app.degraded(AccountDTO{ID: "codex:Work"}, "offline", resetsAt.Add(time.Minute))
	if after.Session == nil || !after.Session.Ended || after.Session.Percent != 0 {
		t.Errorf("after the reset: session %+v", after.Session)
	}
}

// Older versions cached Claude numbers from the private source, and Codex
// numbers without an age. Neither may come back as current.
func TestOldCacheIsNotShownAsCurrent(t *testing.T) {
	app := cardApp(t, "exit 1")
	path, err := usageCachePath()
	if err != nil {
		t.Fatal(err)
	}
	window := fmt.Sprintf(`{"percent":66,"resetsAt":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339))
	old := fmt.Sprintf(`{"claude:Personal":{"id":"claude:Personal","provider":"claude","plan":"Max (20x)","ok":true,"session":%[1]s,"weeklyModel":%[1]s},
		"codex:Personal":{"id":"codex:Personal","provider":"codex","plan":"Pro","ok":true,"session":%[1]s}}`, window)
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	app.loadUsageCache()
	app.refreshClaude()
	app.refreshCodex()
	for _, id := range []string{"claude:Personal", "codex:Personal"} {
		if card := app.card(t, id); card.Session != nil || card.WeeklyModel != nil {
			t.Errorf("%s shows cached numbers of unknown age: %+v", id, card.Session)
		}
	}
	if _, kept := app.lastGood["claude:Personal"]; kept {
		t.Error("a Claude card from the old source is still in the cache")
	}
}

// A card can wait in memory past its reset time, so the alert has to check the
// time itself. If a figure had been used, its alert would be used up.
func TestNoAlertForALimitThatHasReset(t *testing.T) {
	now := time.Unix(1782900000, 0)
	for name, w := range map[string]*WindowDTO{
		"marked as ended": {Percent: 99, Ended: true, ResetsAt: now.Add(time.Hour).Format(time.RFC3339)},
		"reset meanwhile": {Percent: 99, ResetsAt: now.Add(-time.Second).Format(time.RFC3339)},
		"resets now":      {Percent: 99, ResetsAt: now.Format(time.RFC3339)},
		"no reset time":   {Percent: 99},
		"no window":       nil,
	} {
		tracker := monitor.NewTracker([]int{75})
		if text, _ := alertText(tracker, "claude:Work", "Work", "session", w, now); text != "" {
			t.Errorf("%s: alert %q", name, text)
		}
	}
}

func TestAlertSaysHowOldTheNumberIs(t *testing.T) {
	now := time.Date(2026, 7, 6, 15, 0, 0, 0, time.Local)
	for asOf, want := range map[time.Time]string{
		now.Add(-46 * time.Minute):   "Work weekly limit at 80% as of 2:14 PM — resets in 1h 0m",
		now.Add(-5 * 24 * time.Hour): "Work weekly limit at 80% as of Jul 1, 3:00 PM — resets in 1h 0m",
	} {
		w := &WindowDTO{Percent: 80, ResetsAt: now.Add(time.Hour).Format(time.RFC3339), AsOf: asOf.Format(time.RFC3339)}
		text, critical := alertText(monitor.NewTracker([]int{75}), "claude:Work", "Work", "weekly", w, now)
		if text != want || critical {
			t.Errorf("alert = %q (critical %v), want %q", text, critical, want)
		}
	}
}

// The last reply before a pause must be counted too, even if it comes right
// after a scan.
func TestTranscriptScansAreSpacedButNeverSkipped(t *testing.T) {
	start := time.Unix(1782900000, 0)
	plan := scanPlan{last: start}
	for _, step := range []struct {
		after         time.Duration
		changed, want bool
	}{
		{5 * time.Second, false, false},
		{10 * time.Second, true, false},
		{30 * time.Second, false, false},
		{60 * time.Second, false, true},
		{65 * time.Second, false, false},
		{300 * time.Second, false, false},
		{305 * time.Second, true, true},
	} {
		if got := plan.due(step.changed, start.Add(step.after)); got != step.want {
			t.Errorf("after %v (changed %v): due = %v, want %v", step.after, step.changed, got, step.want)
		}
	}
}

func TestEstimatedAgeIsMarked(t *testing.T) {
	app := cardApp(t, "")
	now := time.Now()
	path, err := limitsPath(app.cfg.Accounts[0].ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	r := limits.Reading{FiveHour: &limits.Figure{Percent: 80, ResetsAt: now.Add(time.Hour)}} // no time of its own
	if err := limits.Update(path, r, now); err != nil {
		t.Fatal(err)
	}
	app.refreshClaude()
	session := app.card(t, "claude:Personal").Session
	if session == nil || !session.AsOfEstimated {
		t.Fatalf("session = %+v, want its age marked as estimated", session)
	}
	if text, _ := alertText(monitor.NewTracker([]int{75}), "x", "Personal", "session", session, now); !strings.Contains(text, "as of about ") {
		t.Errorf("alert = %q", text)
	}
}

func TestTokenCountsStillComeFromTranscripts(t *testing.T) {
	app := cardApp(t, "")
	now := time.Now()
	dir := filepath.Join(app.cfg.Accounts[0].ConfigDir, "projects", "p")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m","model":"claude-opus-example","usage":{"input_tokens":100,"output_tokens":20}}}`,
		now.Add(-10*time.Minute).Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(dir, "s.jsonl"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	saveLimits(t, app, 0, &limits.Figure{Percent: 5, ResetsAt: now.Add(time.Hour)}, &limits.Figure{Percent: 5, ResetsAt: now.Add(time.Hour)}, now)
	app.scanTranscripts()
	app.refreshClaude()

	card := app.card(t, "claude:Personal")
	if card.Session.TokensIn != 100 || card.Session.TokensOut != 20 || card.Weekly.TokensIn != 100 {
		t.Errorf("session %+v, weekly %+v", card.Session, card.Weekly)
	}
	if len(card.WeeklyMix) != 1 || card.WeeklyMix[0].Family != "opus" {
		t.Errorf("mix = %+v", card.WeeklyMix)
	}
}
