package main

import (
	"fmt"
	"time"

	"use-ai/internal/monitor"
	"use-ai/internal/notify"
)

func (a *App) fireAlerts(snap Snapshot, now time.Time) {
	a.mu.Lock()
	tracker, alerts := a.tracker, a.cfg.Alerts
	a.mu.Unlock()
	if tracker == nil {
		return
	}
	// Deferred, not dropped: skipping the tracker entirely means nothing is
	// marked fired, so the first check after quiet hours alerts normally.
	if alerts.Quiet.Enabled && monitor.InQuietHours(alerts.Quiet.Start, alerts.Quiet.End, now) {
		return
	}
	check := func(acct AccountDTO, kind string, w *WindowDTO) {
		if text, critical := alertText(tracker, acct.ID, acct.Label, kind, w, now); text != "" {
			notify.Send("UseAI", text, critical)
		}
	}
	for _, acct := range snap.Accounts {
		if !acct.OK {
			continue
		}
		if alerts.Session {
			check(acct, "session", acct.Session)
		}
		if alerts.Weekly {
			check(acct, "weekly", acct.Weekly)
		}
	}
}

// alertText returns the alert that is now due for a limit, or "". A card can
// wait in memory past its reset time, so the time is checked again here: a
// limit that has reset says nothing about now.
func alertText(tracker *monitor.Tracker, id, label, kind string, w *WindowDTO, now time.Time) (text string, critical bool) {
	if w == nil || w.Ended {
		return "", false
	}
	resetsAt, err := time.Parse(time.RFC3339, w.ResetsAt)
	if err != nil || !resetsAt.After(now) {
		return "", false
	}
	event := tracker.Check(id, kind, w.Percent, resetsAt, now)
	if event == nil {
		return "", false
	}

	windowName := "session"
	if kind == "weekly" {
		windowName = "weekly limit"
	}
	return fmt.Sprintf("%s %s at %d%%%s — resets in %s",
		label, windowName, event.Percent, asOfText(w, now), humanUntil(resetsAt, now)), event.Threshold >= 90
}

// asOfText is " as of 2:14 PM", with the date if that is not today.
func asOfText(w *WindowDTO, now time.Time) string {
	at, err := time.Parse(time.RFC3339, w.AsOf)
	if err != nil {
		return ""
	}
	at, now = at.Local(), now.Local()
	layout := "3:04 PM"
	if at.YearDay() != now.YearDay() || at.Year() != now.Year() {
		layout = "Jan 2, 3:04 PM"
	}
	about := ""
	if w.AsOfEstimated {
		about = "about "
	}
	return " as of " + about + at.Format(layout)
}

func humanUntil(t, now time.Time) string {
	d := t.Sub(now)
	if d <= 0 {
		return "moments"
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if h > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	return fmt.Sprintf("%dm", m)
}
