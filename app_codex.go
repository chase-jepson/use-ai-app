package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"use-ai/internal/codex"
	"use-ai/internal/config"
)

// refreshCodex asks the Codex program about every Codex account at once. A
// round that is still running is enough: a second one would only start more
// programs.
func (a *App) refreshCodex() {
	if !a.codexMu.TryLock() {
		return
	}
	cfg := a.currentConfig()
	var wg sync.WaitGroup
	for _, acct := range cfg.CodexAccounts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.setCard(a.codexCard(acct, cfg.CodexBin))
		}()
	}
	wg.Wait()
	a.codexMu.Unlock()

	if len(cfg.CodexAccounts) > 0 {
		a.saveUsageCache()
		a.publish()
	}
}

func (a *App) codexCard(acct config.Account, bin string) AccountDTO {
	dto := AccountDTO{ID: acct.ID(), Provider: acct.Provider, Label: acct.Label}
	got, err := a.codex.ReadLimits(context.Background(), bin, acct.ConfigDir)
	if err != nil {
		return a.degraded(dto, codexProblem(err), time.Now())
	}

	now := time.Now()
	dto.OK = true
	dto.Plan = got.Plan
	dto.AccountRef = got.AccountRef
	// Only what Codex reports gets a row. Never fill a gap with a zero.
	dto.Session = codexWindow(got.Session, now)
	dto.Weekly = codexWindow(got.Weekly, now)
	if got.ModelWeekly != nil {
		dto.WeeklyModelName = got.ModelWeekly.Name
		dto.WeeklyModel = codexWindow(&got.ModelWeekly.Window, now)
	}
	if dto.Session == nil && dto.Weekly == nil && dto.WeeklyModel == nil {
		dto.Notice = "Codex reports no session or weekly limit for this account."
	}

	a.mu.Lock()
	a.lastGood[dto.ID] = dto
	a.mu.Unlock()
	return dto
}

func codexWindow(w *codex.Window, now time.Time) *WindowDTO {
	if w == nil {
		return nil
	}
	return windowDTO(w.Percent, w.ResetsAt, now, now)
}

func codexProblem(err error) string {
	switch {
	case errors.Is(err, codex.ErrNotInstalled):
		return "Codex program not found — install it, or set codexBin in the config file"
	case errors.Is(err, codex.ErrSignedOut):
		return "signed out — sign in with this account's Codex program"
	default:
		return err.Error()
	}
}

// degraded fills a failing card with the last good numbers, if any, so a short
// problem never blanks the display. Each row still says how old it is, and one
// whose reset time has passed loses its percentage.
func (a *App) degraded(dto AccountDTO, errMsg string, now time.Time) AccountDTO {
	dto.OK = false
	dto.Error = errMsg

	a.mu.Lock()
	defer a.mu.Unlock()
	last, ok := a.lastGood[dto.ID]
	if !ok {
		return dto
	}
	dto.Plan = last.Plan
	dto.Session = aged(last.Session, now)
	dto.Weekly = aged(last.Weekly, now)
	dto.WeeklyModel = aged(last.WeeklyModel, now)
	dto.WeeklyModelName = last.WeeklyModelName
	dto.AccountRef = last.AccountRef
	dto.Stale = true
	return dto
}

// aged returns the window as it looks now.
func aged(w *WindowDTO, now time.Time) *WindowDTO {
	if w == nil {
		return nil
	}
	resetsAt, err := time.Parse(time.RFC3339, w.ResetsAt)
	if err != nil {
		resetsAt = time.Time{}
	}
	asOf, err := time.Parse(time.RFC3339, w.AsOf)
	if err != nil {
		return nil // of unknown age
	}
	return windowDTO(float64(w.Percent), resetsAt, asOf, now)
}

// usageCachePath is the on-disk copy of the last good Codex cards, so that a
// relaunch without Codex still shows the last numbers and their age.
func usageCachePath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "usage-cache.json"), nil
}

func (a *App) loadUsageCache() {
	path, err := usageCachePath()
	if err != nil {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	cached := map[string]AccountDTO{}
	if err := json.Unmarshal(raw, &cached); err != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, dto := range cached {
		// Older versions also cached Claude numbers, from a source that is gone.
		if dto.Provider == config.ProviderCodex {
			a.lastGood[id] = dto
		}
	}
}

func (a *App) saveUsageCache() {
	path, err := usageCachePath()
	if err != nil {
		return
	}
	a.mu.Lock()
	data, err := json.MarshalIndent(a.lastGood, "", "  ")
	a.mu.Unlock()
	if err != nil {
		return
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		log.Printf("usage cache write failed: %v", err)
	}
}

// markDuplicates flags accounts that resolve to the same provider-side
// account. Two config dirs holding one subscription would otherwise render as
// two identical cards, reading as a UI bug rather than a sign-in mistake.
func markDuplicates(accounts []AccountDTO) {
	seen := map[string][]int{}
	for i, acct := range accounts {
		if acct.AccountRef == "" {
			continue
		}
		key := acct.Provider + "|" + acct.AccountRef
		seen[key] = append(seen[key], i)
	}
	for _, idxs := range seen {
		if len(idxs) < 2 {
			continue
		}
		for _, i := range idxs {
			accounts[i].Duplicate = true
		}
	}
}
