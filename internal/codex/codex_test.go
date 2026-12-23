package codex

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestParseLimitsReadsBothWindows(t *testing.T) {
	got, err := parseLimits(fixture(t, "limits-two-windows.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Plan != "Pro" || got.AccountRef != "acct-invented" {
		t.Errorf("plan %q, account %q", got.Plan, got.AccountRef)
	}
	if want := (Window{37, time.Unix(1786200000, 0)}); got.Session == nil || *got.Session != want {
		t.Errorf("session = %+v, want %+v", got.Session, want)
	}
	if want := (Window{12, time.Unix(1786500000, 0)}); got.Weekly == nil || *got.Weekly != want {
		t.Errorf("weekly = %+v, want %+v", got.Weekly, want)
	}
	if got.ModelWeekly == nil || got.ModelWeekly.Name != "Example-Model" || got.ModelWeekly.Percent != 5 {
		t.Errorf("model weekly = %+v", got.ModelWeekly)
	}
}

// Codex can put the weekly limit in the "primary" slot and leave the session
// limit out. A missing window must stay missing.
func TestParseLimitsSortsByLengthNotBySlot(t *testing.T) {
	got, err := parseLimits(fixture(t, "limits-weekly-only.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Session != nil {
		t.Errorf("session = %+v, want none", got.Session)
	}
	if got.Weekly == nil || got.Weekly.Percent != 25 {
		t.Errorf("weekly = %+v", got.Weekly)
	}
	if got.Plan != "" || got.ModelWeekly != nil {
		t.Errorf("made up plan %q or model %+v", got.Plan, got.ModelWeekly)
	}
}

func TestParseLimitsLeavesOutWhatItCannotLabel(t *testing.T) {
	for name, primary := range map[string]string{
		"no length":   `{"usedPercent":50,"windowDurationMins":null,"resetsAt":1786200000}`,
		"monthly":     `{"usedPercent":50,"windowDurationMins":43200,"resetsAt":1786200000}`,
		"daily":       `{"usedPercent":50,"windowDurationMins":1440,"resetsAt":1786200000}`,
		"no figure":   `{"windowDurationMins":300,"resetsAt":1786200000}`,
		"no window":   `null`,
		"zero length": `{"usedPercent":50,"windowDurationMins":0}`,
	} {
		got, err := parseLimits([]byte(`{"rateLimits":{"primary":` + primary + `}}`))
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got.Session != nil || got.Weekly != nil {
			t.Errorf("%s: session %+v, weekly %+v, want none", name, got.Session, got.Weekly)
		}
	}
	got, err := parseLimits([]byte(`{"rateLimits":{"primary":{"usedPercent":9,"windowDurationMins":300,"resetsAt":null}}}`))
	if err != nil || got.Session == nil || !got.Session.ResetsAt.IsZero() {
		t.Errorf("limit without a reset time: %+v, %v", got.Session, err)
	}
}

func TestParseLimitsRejectsOtherAnswers(t *testing.T) {
	for _, raw := range []string{"", "null", "{}", "[]", `{"rateLimits":null}`, `{"rateLimits":"full"}`} {
		if _, err := parseLimits([]byte(raw)); err == nil {
			t.Errorf("answer %q was accepted", raw)
		}
	}
}
