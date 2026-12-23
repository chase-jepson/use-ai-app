// Package limits stores the plan limits that Claude Code hands to a status line
// command, so that the app can show them. The status line helper writes the
// file; the app only reads it.
//
// Source: the documented rate_limits object,
// https://code.claude.com/docs/en/statusline
package limits

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"time"
)

const (
	fiveHours = 5 * time.Hour
	sevenDays = 7 * 24 * time.Hour

	// clockSlack allows for a Mac clock that is somewhat off.
	clockSlack = time.Hour

	// sameWindow is how far apart two reset times of one window may be.
	sameWindow = 5 * time.Minute
)

// Figure is one limit as Claude Code reported it.
type Figure struct {
	Percent  float64
	ResetsAt time.Time
}

// Reading is what one status line payload says about the plan limits.
type Reading struct {
	FiveHour *Figure
	SevenDay *Figure

	// MeasuredAt is when Claude Code got its last reply, or zero if the payload
	// does not say. A status line also runs without a new reply, for example
	// when an idle session changes mode, and then repeats old figures.
	MeasuredAt time.Time
}

type payloadWire struct {
	RateLimits *struct {
		FiveHour *figureWire `json:"five_hour"`
		SevenDay *figureWire `json:"seven_day"`
	} `json:"rate_limits"`
	PromptCache *struct {
		TTL       string `json:"ttl"`
		ExpiresAt *int64 `json:"expires_at"`
	} `json:"prompt_cache"`
}

// SessionFolder returns the Claude Code folder that a session's transcript is
// in, or "" if the payload does not say. The documented place is
// <folder>/projects/<project>/<session>.jsonl:
// https://code.claude.com/docs/en/sessions
func SessionFolder(raw []byte) string {
	var wire struct {
		TranscriptPath string `json:"transcript_path"`
	}
	if json.Unmarshal(raw, &wire) != nil || !filepath.IsAbs(wire.TranscriptPath) {
		return ""
	}
	projects := filepath.Dir(filepath.Dir(filepath.Clean(wire.TranscriptPath)))
	if filepath.Base(projects) != "projects" {
		return ""
	}
	return filepath.Dir(projects)
}

type figureWire struct {
	UsedPercentage *float64 `json:"used_percentage"`
	ResetsAt       *int64   `json:"resets_at"` // Unix seconds
}

// ParsePayload reads the limits from a status line payload. Limits that are
// absent, already reset or not believable are left out: a wrong reset time far
// in the future would otherwise block every later figure.
func ParsePayload(raw []byte, now time.Time) (Reading, error) {
	var wire payloadWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return Reading{}, fmt.Errorf("parse status line payload: %w", err)
	}
	if wire.RateLimits == nil {
		return Reading{}, nil
	}
	return Reading{
		FiveHour:   figureFrom(wire.RateLimits.FiveHour, fiveHours, now),
		SevenDay:   figureFrom(wire.RateLimits.SevenDay, sevenDays, now),
		MeasuredAt: wire.measuredAt(now),
	}, nil
}

func figureFrom(w *figureWire, length time.Duration, now time.Time) *Figure {
	if w == nil || w.UsedPercentage == nil || w.ResetsAt == nil {
		return nil
	}
	percent, resetsAt := *w.UsedPercentage, time.Unix(*w.ResetsAt, 0)
	if math.IsNaN(percent) || percent < 0 || percent > 100 {
		return nil
	}
	if !resetsAt.After(now) || resetsAt.After(now.Add(length+clockSlack)) {
		return nil
	}
	return &Figure{Percent: percent, ResetsAt: resetsAt}
}

// measuredAt works out the time of the last reply from the prompt cache: each
// reply renews the cache, which then expires one lifetime later.
func (p payloadWire) measuredAt(now time.Time) time.Time {
	if p.PromptCache == nil || p.PromptCache.ExpiresAt == nil {
		return time.Time{}
	}
	lifetimes := map[string]time.Duration{"5m": 5 * time.Minute, "1h": time.Hour}
	lifetime, known := lifetimes[p.PromptCache.TTL]
	if !known {
		return time.Time{}
	}
	at := time.Unix(*p.PromptCache.ExpiresAt, 0).Add(-lifetime)
	if at.After(now) {
		return now
	}
	return at
}

// Window is one stored limit. AsOf is when the figure was true. It is Estimated
// if the payload had no time of its own for this figure.
type Window struct {
	Percent   float64   `json:"percent"`
	ResetsAt  time.Time `json:"resetsAt"`
	AsOf      time.Time `json:"asOf"`
	Estimated bool      `json:"asOfEstimated,omitempty"`
}

// Record is everything stored for one Claude Code folder.
type Record struct {
	FiveHour *Window `json:"fiveHour,omitempty"`
	SevenDay *Window `json:"sevenDay,omitempty"`
}

// Merge returns old with every figure from the reading that is newer. Several
// sessions of one account report in any order, and an idle one can repeat an
// old figure, so the last to arrive is not always the newest.
func Merge(old Record, r Reading, now time.Time) Record {
	return Record{
		FiveHour: mergeWindow(old.FiveHour, r.FiveHour, r.MeasuredAt, now),
		SevenDay: mergeWindow(old.SevenDay, r.SevenDay, r.MeasuredAt, now),
	}
}

func mergeWindow(old *Window, f *Figure, measuredAt, now time.Time) *Window {
	if f == nil {
		return old
	}
	at := measuredAt
	if at.IsZero() {
		at = now
	}
	next := &Window{Percent: f.Percent, ResetsAt: f.ResetsAt, AsOf: at, Estimated: measuredAt.IsZero()}
	if old == nil || !old.ResetsAt.After(now) {
		return next
	}

	laterWindow := f.ResetsAt.After(old.ResetsAt.Add(sameWindow))
	earlierWindow := f.ResetsAt.Before(old.ResetsAt.Add(-sameWindow))
	if !laterWindow && !earlierWindow {
		next.ResetsAt = old.ResetsAt // the same window: do not alert for it twice
	}
	// Use only grows within a window, so a higher figure is a newer one.
	advanced := laterWindow || (!earlierWindow && f.Percent > old.Percent)

	if !measuredAt.IsZero() && measuredAt.After(old.AsOf) {
		return next
	}
	if !advanced {
		return old
	}
	if !measuredAt.IsZero() {
		// Newer, but the payload cannot say by how much. Do not overstate it.
		next.AsOf = old.AsOf
		next.Estimated = true
	}
	return next
}
