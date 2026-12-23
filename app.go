package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/menu"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"use-ai/internal/codex"
	"use-ai/internal/config"
	"use-ai/internal/loginitem"
	"use-ai/internal/macwin"
	"use-ai/internal/monitor"
	"use-ai/internal/notify"
	"use-ai/internal/statusitem"
	"use-ai/internal/statuspage"
	"use-ai/internal/tokencount"
)

const windowWidth = 300

// WindowDTO is one limit as sent to the frontend. Token counts come from local
// transcripts (0 = unknown); In includes cache reads and writes.
type WindowDTO struct {
	Percent  int    `json:"percent"`
	ResetsAt string `json:"resetsAt"` // RFC3339, or "" if unknown
	AsOf     string `json:"asOf"`     // RFC3339: when the percentage was true
	// AsOfEstimated: the source gave no time for this percentage.
	AsOfEstimated bool  `json:"asOfEstimated,omitempty"`
	Ended         bool  `json:"ended,omitempty"` // reset since then, so there is no percentage
	TokensIn      int64 `json:"tokensIn,omitempty"`
	TokensOut     int64 `json:"tokensOut,omitempty"`
}

// AccountDTO is one account's usage as sent to the frontend.
type AccountDTO struct {
	ID              string     `json:"id"`       // provider:label — unique, used for state keys
	Provider        string     `json:"provider"` // "claude" | "codex"
	Label           string     `json:"label"`
	Plan            string     `json:"plan"`
	OK              bool       `json:"ok"`
	Stale           bool       `json:"stale"`
	Error           string     `json:"error,omitempty"`
	Notice          string     `json:"notice,omitempty"` // why there are no numbers, when that is normal
	Session         *WindowDTO `json:"session,omitempty"`
	Weekly          *WindowDTO `json:"weekly,omitempty"`
	WeeklyModel     *WindowDTO `json:"weeklyModel,omitempty"`
	WeeklyModelName string     `json:"weeklyModelName,omitempty"`
	WeeklyMix       []MixEntry `json:"weeklyMix,omitempty"` // per-family weekly split, largest first
	Spark           []int64    `json:"spark,omitempty"`     // daily token totals, oldest first (7 days)
	Duplicate       bool       `json:"duplicate,omitempty"`

	// AccountRef detects duplicate logins across config dirs; never serialized, logged, or cached.
	AccountRef string `json:"-"`
}

// MixEntry is one model family's share of the weekly token volume.
type MixEntry struct {
	Family string `json:"family"`
	Tokens int64  `json:"tokens"`
}

// Snapshot is the full state pushed to the frontend on every refresh.
type Snapshot struct {
	Accounts   []AccountDTO        `json:"accounts"`
	UpdatedAt  string              `json:"updatedAt"`
	ConfigPath string              `json:"configPath"`
	Display    config.Display      `json:"display"`
	Theme      string              `json:"theme"`
	Status     []ProviderStatusDTO `json:"status"`
	Collapsed  []string            `json:"collapsed"`
}

// App is the Wails-bound application core.
type App struct {
	ctx     context.Context
	cfg     config.Config
	codex   *codex.Client
	tracker *monitor.Tracker
	tokens  *tokencount.Scanner
	status  *statuspage.Client

	mu         sync.Mutex
	cards      map[string]AccountDTO // by account ID; the snapshot is built from these
	lastGood   map[string]AccountDTO // last Codex card that had numbers
	snapshot   Snapshot
	lastStatus map[string]ProviderStatusDTO

	claudeMu sync.Mutex // one Claude refresh at a time
	codexMu  sync.Mutex // one round of Codex programs at a time

	stop    chan struct{}
	ready   chan struct{} // closed once startup finished loading config
	loadErr error

	// alwaysOnTopItem is the menu checkbox, set by main before wails.Run so
	// startup can sync it to the stored config value.
	alwaysOnTopItem *menu.MenuItem
}

// NewApp creates the application struct.
func NewApp() *App {
	return &App{
		codex:      codex.NewClient(),
		tokens:     tokencount.NewScanner(),
		status:     statuspage.NewClient(),
		cards:      map[string]AccountDTO{},
		lastGood:   map[string]AccountDTO{},
		lastStatus: map[string]ProviderStatusDTO{},
		stop:       make(chan struct{}),
		ready:      make(chan struct{}),
	}
}

// waitReady blocks briefly until startup has loaded the config, so a fast
// first click on Settings cannot observe the zero-value config.
func (a *App) waitReady() {
	select {
	case <-a.ready:
	case <-time.After(5 * time.Second):
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx

	defer close(a.ready)

	home, err := os.UserHomeDir()
	if err != nil {
		a.loadErr = err
		return
	}
	if !a.loadConfig(home) {
		return
	}
	cfg := a.cfg
	notify.Init()

	stateDir, err := config.Dir()
	if err == nil {
		a.tracker = monitor.NewPersistentTracker(cfg.Alerts.Thresholds, filepath.Join(stateDir, "alert-state.json"))
	} else {
		a.tracker = monitor.NewTracker(cfg.Alerts.Thresholds)
	}
	a.loadUsageCache()

	if !cfg.AlwaysOnTopEnabled() {
		wailsRuntime.WindowSetAlwaysOnTop(ctx, false)
		if a.alwaysOnTopItem != nil {
			a.alwaysOnTopItem.Checked = false
			wailsRuntime.MenuUpdateApplicationMenu(ctx)
		}
	}

	statusitem.Install(a.showWindow)

	go a.refreshLoop()
	go a.watchClaudeLoop()
	if cfg.Status.Enabled {
		go a.statusLoop()
	}
}

// loadConfig reads the config file. On failure it records loadErr, which the
// error card shows, and reports false.
func (a *App) loadConfig(home string) bool {
	cfg, err := config.Load(home)
	if err != nil {
		a.loadErr = err
		log.Printf("config error: %v", err)
		return false
	}
	a.cfg = cfg
	return true
}

// saveConfig is the only way the app writes the config file. After a load error
// a.cfg is empty, so saving it would erase the user's accounts and settings.
func (a *App) saveConfig(cfg config.Config) error {
	if a.loadErr != nil {
		return fmt.Errorf("not saved, because the config could not be loaded: %w", a.loadErr)
	}
	return config.Save(cfg)
}

// showWindow restores and focuses the main window (menu bar icon click).
func (a *App) showWindow() {
	if a.ctx == nil {
		return
	}
	wailsRuntime.WindowUnminimise(a.ctx)
	wailsRuntime.WindowShow(a.ctx)
	statusitem.ActivateApp()
}

// HideWindow hides the window; the menu bar icon brings it back (menu ⌘W).
func (a *App) HideWindow() {
	if a.ctx != nil {
		wailsRuntime.WindowHide(a.ctx)
	}
}

func (a *App) domReady(ctx context.Context) {
	screens, err := wailsRuntime.ScreenGetAll(ctx)
	if err != nil || len(screens) == 0 {
		return
	}
	screen := screens[0]
	for _, s := range screens {
		if s.IsPrimary {
			screen = s
			break
		}
	}
	const margin = 20
	wailsRuntime.WindowSetPosition(ctx, screen.Size.Width-windowWidth-margin, margin)
	macwin.JoinAllSpaces()
}

func (a *App) shutdown(ctx context.Context) {
	close(a.stop)
}

// GetUsage returns the latest snapshot (bound to the frontend).
func (a *App) GetUsage() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshot
}

// Refresh forces an immediate re-fetch (bound to the frontend).
func (a *App) Refresh() {
	go a.refreshNow()
}

// GetConfig returns the live configuration (bound to the frontend).
func (a *App) GetConfig() config.Config {
	a.waitReady()
	return a.currentConfig()
}

// SaveConfig validates, persists, and hot-applies a configuration edited in
// the Settings panel (bound to the frontend). Accounts and the codex program
// path are not editable from the UI, so they are preserved from the live
// config regardless of what the frontend sends.
func (a *App) SaveConfig(cfg config.Config) error {
	a.waitReady()
	live := a.currentConfig()
	cfg.Accounts = live.Accounts
	cfg.CodexAccounts = live.CodexAccounts
	cfg.CodexBin = live.CodexBin
	cfg.AlwaysOnTop = live.AlwaysOnTop
	cfg.Collapsed = live.Collapsed

	if a.loadErr == nil {
		if err := cfg.Validate(); err != nil {
			return err
		}
	}
	if err := a.saveConfig(cfg); err != nil {
		return err
	}

	a.mu.Lock()
	a.cfg = cfg
	if dir, dirErr := config.Dir(); dirErr == nil {
		a.tracker = monitor.NewPersistentTracker(cfg.Alerts.Thresholds, filepath.Join(dir, "alert-state.json"))
	} else {
		a.tracker = monitor.NewTracker(cfg.Alerts.Thresholds)
	}
	a.mu.Unlock()

	go a.refreshNow()
	return nil
}

// ToggleAlwaysOnTop flips the floating behavior, applies it live, and
// persists it. Returns the new state (used by the menu checkbox).
func (a *App) ToggleAlwaysOnTop() bool {
	a.waitReady()
	a.mu.Lock()
	enabled := !a.cfg.AlwaysOnTopEnabled()
	a.cfg.AlwaysOnTop = &enabled
	cfg := a.cfg
	a.mu.Unlock()

	if err := a.saveConfig(cfg); err != nil {
		log.Printf("saving alwaysOnTop: %v", err)
	}
	if a.ctx != nil {
		wailsRuntime.WindowSetAlwaysOnTop(a.ctx, enabled)
	}
	return enabled
}

// SetCollapsed toggles one card's or section's collapsed state and persists it
// (bound to the frontend).
func (a *App) SetCollapsed(id string, collapsed bool) error {
	a.waitReady()

	a.mu.Lock()
	next := make([]string, 0, len(a.cfg.Collapsed)+1)
	for _, existing := range a.cfg.Collapsed {
		if existing != id {
			next = append(next, existing)
		}
	}
	if collapsed {
		next = append(next, id)
	}
	a.cfg.Collapsed = next
	a.snapshot.Collapsed = next
	cfg := a.cfg
	snap := a.snapshot
	a.mu.Unlock()

	// With an unusable config the card still collapses, but only until quit.
	if a.loadErr == nil {
		if err := a.saveConfig(cfg); err != nil {
			return err
		}
	}
	if a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "usage", snap)
	}
	return nil
}

// GetLaunchAtLogin reports the login-item state (bound to the frontend).
func (a *App) GetLaunchAtLogin() bool {
	return loginitem.Enabled()
}

// SetLaunchAtLogin registers/unregisters the login item (bound to the frontend).
func (a *App) SetLaunchAtLogin(enable bool) error {
	return loginitem.SetEnabled(enable)
}

// OpenSettings asks the frontend to show the settings panel (used by the
// native menu item).
func (a *App) OpenSettings() {
	if a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "open-settings")
	}
}

// Quit exits the app (used by the native menu item).
func (a *App) Quit() {
	if a.ctx != nil {
		wailsRuntime.Quit(a.ctx)
	}
}

func (a *App) currentConfig() config.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}
