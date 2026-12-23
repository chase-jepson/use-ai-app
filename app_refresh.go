package main

import (
	"sync"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"use-ai/internal/config"
	"use-ai/internal/monitor"
)

// refreshLoop re-reads the interval each cycle so Settings changes apply
// without a restart. It also wakes right after a Codex limit resets.
func (a *App) refreshLoop() {
	a.refreshNow()
	for {
		base := time.Duration(a.currentConfig().PollSeconds) * time.Second
		interval := monitor.NextPoll(base, a.codexResets(), time.Now())
		select {
		case <-a.stop:
			return
		case <-time.After(interval):
			a.refreshNow()
		}
	}
}

// codexResets collects the Codex reset times on show. Claude's are left out:
// asking again would not bring newer Claude numbers.
func (a *App) codexResets() []time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()

	var resets []time.Time
	for _, card := range a.cards {
		if card.Provider != config.ProviderCodex {
			continue
		}
		for _, w := range []*WindowDTO{card.Session, card.Weekly} {
			if w == nil {
				continue
			}
			if t, err := time.Parse(time.RFC3339, w.ResetsAt); err == nil {
				resets = append(resets, t)
			}
		}
	}
	return resets
}

// refreshNow refreshes every account. The providers run side by side, so a slow
// Codex program does not hold up the Claude cards.
func (a *App) refreshNow() {
	if a.loadErr != nil {
		a.publish()
		return
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		a.refreshClaude() // the saved limits are there at once
		a.scanTranscripts()
		a.refreshClaude() // now with token counts
	}()
	go func() {
		defer wg.Done()
		a.refreshCodex()
	}()
	wg.Wait()
}

// setCard stores one account's card.
func (a *App) setCard(card AccountDTO) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cards[card.ID] = card
}

// publish rebuilds the snapshot from the cards, sends it to the frontend and
// checks the alerts.
func (a *App) publish() {
	configPath, _ := config.Path()

	a.mu.Lock()
	snap := Snapshot{
		Accounts:   a.orderedCards(),
		UpdatedAt:  time.Now().Format(time.RFC3339),
		ConfigPath: configPath,
		Display:    a.cfg.Display,
		Theme:      a.cfg.Theme,
		Collapsed:  a.cfg.Collapsed,
		Status:     a.snapshot.Status,
	}
	a.snapshot = snap
	a.mu.Unlock()

	if a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "usage", snap)
	}
	a.fireAlerts(snap, time.Now())
}

// orderedCards lists the cards in config order. Call with mu held.
func (a *App) orderedCards() []AccountDTO {
	if a.loadErr != nil {
		return []AccountDTO{{Label: "Configuration", OK: false, Error: a.loadErr.Error()}}
	}
	var cards []AccountDTO
	for _, accounts := range [][]config.Account{a.cfg.Accounts, a.cfg.CodexAccounts} {
		for _, acct := range accounts {
			card, known := a.cards[acct.ID()]
			if !known {
				card = AccountDTO{ID: acct.ID(), Provider: acct.Provider, Label: acct.Label, OK: true, Notice: "Loading…"}
			}
			cards = append(cards, card)
		}
	}
	markDuplicates(cards)
	return cards
}

// windowDTO describes a limit as of a moment. Once its reset time has passed,
// the percentage says nothing about the present, so it is dropped.
func windowDTO(percent float64, resetsAt, asOf, now time.Time) *WindowDTO {
	dto := &WindowDTO{Percent: int(percent + 0.5), AsOf: asOf.Format(time.RFC3339)}
	if resetsAt.IsZero() {
		return dto
	}
	dto.ResetsAt = resetsAt.Format(time.RFC3339)
	if !resetsAt.After(now) {
		dto.Percent = 0
		dto.Ended = true
	}
	return dto
}
