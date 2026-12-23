// Package codex gets a ChatGPT plan's Codex limits by asking the official Codex
// program. It starts `codex app-server`, sends the documented
// account/rateLimits/read request and stops the program again. The program does
// its own sign-in; this package never sees a token.
//
// Protocol: https://learn.chatgpt.com/docs/app-server
package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrNotInstalled means the Codex program was not found.
var ErrNotInstalled = errors.New("codex program not found")

// ErrSignedOut means Codex has no ChatGPT sign-in for this folder.
var ErrSignedOut = errors.New("codex is not signed in with ChatGPT")

const (
	minutesPerDay  = 24 * 60
	minutesPerWeek = 7 * minutesPerDay

	mainLimitID = "codex"
)

// Window is one limit.
type Window struct {
	Percent  float64
	ResetsAt time.Time // zero if Codex does not say
}

// ModelWindow is the weekly limit of one model.
type ModelWindow struct {
	Name string
	Window
}

// Limits is what Codex reports for one account. A nil window was not reported:
// never fill it in with a zero.
type Limits struct {
	Plan        string
	AccountRef  string // only for spotting two folders with one account
	Session     *Window
	Weekly      *Window
	ModelWeekly *ModelWindow
}

type windowWire struct {
	UsedPercent        *float64 `json:"usedPercent"`
	WindowDurationMins *int64   `json:"windowDurationMins"`
	ResetsAt           *int64   `json:"resetsAt"` // Unix seconds
}

type snapshotWire struct {
	LimitID   string      `json:"limitId"`
	LimitName string      `json:"limitName"`
	Primary   *windowWire `json:"primary"`
	Secondary *windowWire `json:"secondary"`
	PlanType  string      `json:"planType"`
}

type limitsWire struct {
	RateLimits *snapshotWire           `json:"rateLimits"`
	ByLimitID  map[string]snapshotWire `json:"rateLimitsByLimitId"`
	AccountID  string                  `json:"accountId"`
}

func parseLimits(raw []byte) (Limits, error) {
	var wire limitsWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return Limits{}, fmt.Errorf("unexpected answer from codex: %w", err)
	}
	if wire.RateLimits == nil {
		return Limits{}, errors.New("unexpected answer from codex: no limits in it")
	}
	session, weekly := wire.RateLimits.windows()
	return Limits{
		Plan:        planLabel(wire.RateLimits.PlanType),
		AccountRef:  wire.AccountID,
		Session:     session,
		Weekly:      weekly,
		ModelWeekly: wire.modelWeekly(),
	}, nil
}

// windows sorts the two slots by length, not by slot name: Codex can report the
// weekly limit as "primary". A window of unknown or other length is left out,
// because its row would carry the wrong label.
func (s snapshotWire) windows() (session, weekly *Window) {
	for _, w := range []*windowWire{s.Primary, s.Secondary} {
		if w == nil || w.UsedPercent == nil || w.WindowDurationMins == nil {
			continue
		}
		window := &Window{Percent: *w.UsedPercent}
		if w.ResetsAt != nil {
			window.ResetsAt = time.Unix(*w.ResetsAt, 0)
		}
		switch minutes := *w.WindowDurationMins; {
		case minutes > 0 && minutes < minutesPerDay:
			session = window
		case minutes > minutesPerWeek-minutesPerDay && minutes < minutesPerWeek+minutesPerDay:
			weekly = window
		}
	}
	return session, weekly
}

// modelWeekly picks the first named extra limit that has a weekly window.
func (l limitsWire) modelWeekly() *ModelWindow {
	main := l.RateLimits.LimitID
	if main == "" {
		main = mainLimitID
	}
	var ids []string
	for id := range l.ByLimitID {
		ids = append(ids, id)
	}
	slices.Sort(ids) // map order is random; the row must not jump about
	for _, id := range ids {
		snapshot := l.ByLimitID[id]
		if id == main || snapshot.LimitName == "" {
			continue
		}
		if _, weekly := snapshot.windows(); weekly != nil {
			return &ModelWindow{Name: snapshot.LimitName, Window: *weekly}
		}
	}
	return nil
}

func planLabel(planType string) string {
	if planType == "" || planType == "unknown" {
		return ""
	}
	return strings.ToUpper(planType[:1]) + planType[1:]
}
