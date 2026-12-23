// Package config loads and seeds the app configuration stored in
// ~/Library/Application Support/use-ai/config.json.
package config

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const appDirName = "use-ai"

// legacyAppDirName is the directory from before the app was renamed. Its
// contents move once, on first run: without them the settings would be lost and
// alerts that were already seen would fire again.
const legacyAppDirName = "use-claude"

// legacyDefaultTheme is what the default theme, coral-dark, was called before.
const legacyDefaultTheme = "claude-dark"

// Provider names. An account's identity is provider + label, because both
// providers independently produce accounts labelled "Personal" and "Work".
const (
	ProviderClaude = "claude"
	ProviderCodex  = "codex"
)

// Account identifies one subscription login by its config directory.
// Provider is derived at load time, never stored in the config file.
type Account struct {
	Label     string `json:"label"`
	ConfigDir string `json:"configDir"`
	Provider  string `json:"-"`
}

// ID is the account's unique key: provider-qualified so a Claude "Personal"
// and a Codex "Personal" never share cached usage, backoff, or alert state.
func (a Account) ID() string {
	return a.Provider + ":" + a.Label
}

// QuietHours suppresses alert banners inside a daily window. Alerts are
// deferred, not dropped: the first check after the window ends fires them.
type QuietHours struct {
	Enabled bool   `json:"enabled"`
	Start   string `json:"start"` // "HH:MM", machine-local
	End     string `json:"end"`   // may wrap past midnight
}

// Alerts configures threshold notifications per window type.
type Alerts struct {
	Session    bool       `json:"session"`
	Weekly     bool       `json:"weekly"`
	Thresholds []int      `json:"thresholds"`
	Quiet      QuietHours `json:"quietHours"`

	// present distinguishes "alerts key absent from the file" (apply
	// defaults) from "user explicitly disabled both toggles".
	present bool
}

// UnmarshalJSON marks the struct as explicitly present in the source JSON.
func (a *Alerts) UnmarshalJSON(data []byte) error {
	type plain Alerts
	var tmp plain
	if err := json.Unmarshal(data, &tmp); err != nil {
		return err
	}
	*a = Alerts(tmp)
	a.present = true
	return nil
}

// Display picks which elements the account cards render.
type Display struct {
	Session   bool `json:"session"`   // 5-hour session row
	Weekly    bool `json:"weekly"`    // weekly all-models row
	Tokens    bool `json:"tokens"`    // in/out counts on rows
	Mix       bool `json:"mix"`       // weekly model-mix line
	Sparkline bool `json:"sparkline"` // 7-day daily usage bars
	Status    bool `json:"status"`    // per-provider service status lines

	// ModelWeekly is the per-model weekly row, which only Codex reports. Named "fable" before Codex
	// support, when Fable was the only per-model limit; the legacy key is
	// still read so existing configs do not silently lose the row.
	ModelWeekly bool  `json:"modelWeekly"`
	LegacyFable *bool `json:"fable,omitempty"`

	present bool // same absent-vs-all-off trick as Alerts
}

// defaultDisplay is Display's built-in value, factored out so it can seed
// UnmarshalJSON below as well as Defaults.
func defaultDisplay() Display {
	return Display{
		Session:     true,
		Weekly:      true,
		Tokens:      true,
		Mix:         true,
		Sparkline:   true,
		Status:      true,
		ModelWeekly: true,
		present:     true,
	}
}

// UnmarshalJSON starts from the defaults rather than Go's zero value, then
// lets the source JSON override whatever fields it actually sets. A config
// file written before a row existed has a "display" block without that
// row's key — Session/Weekly/etc. did not need special-casing when Display
// first shipped because every field was new at once, but each field added
// afterward (Status, and whatever is added next) would otherwise
// silently collapse to false for every file that predates it. Unmarshalling
// on top of the defaults makes an absent key inherit its default and a
// present key (including an explicit false) override it, for every field,
// with no per-field guard required.
func (d *Display) UnmarshalJSON(data []byte) error {
	type plain Display
	tmp := plain(defaultDisplay())
	if err := json.Unmarshal(data, &tmp); err != nil {
		return err
	}
	*d = Display(tmp)
	d.present = true
	return nil
}

// StatusFeed configures the per-provider service-status lines.
type StatusFeed struct {
	Enabled     bool `json:"enabled"`
	PollSeconds int  `json:"pollSeconds"`

	present bool // same absent-vs-explicitly-off trick as Alerts
}

// UnmarshalJSON marks the struct as explicitly present in the source JSON.
func (s *StatusFeed) UnmarshalJSON(data []byte) error {
	type plain StatusFeed
	var tmp plain
	if err := json.Unmarshal(data, &tmp); err != nil {
		return err
	}
	*s = StatusFeed(tmp)
	s.present = true
	return nil
}

// Config is the full app configuration.
type Config struct {
	Accounts      []Account  `json:"accounts"`
	CodexAccounts []Account  `json:"codexAccounts"`
	PollSeconds   int        `json:"pollSeconds"`
	Alerts        Alerts     `json:"alerts"`
	AlwaysOnTop   *bool      `json:"alwaysOnTop,omitempty"` // nil = default (true)
	StartHidden   bool       `json:"startHidden"`           // boot to menu bar only
	Display       Display    `json:"display"`
	Status        StatusFeed `json:"status"`
	Theme         string     `json:"theme"` // frontend falls back to the default for unknown names

	// Collapsed holds the IDs (provider:label, plus "provider:" for a whole
	// section) of cards the user has collapsed.
	Collapsed []string `json:"collapsed"`

	// CodexBin is the Codex program that reports the Codex limits.
	CodexBin string `json:"codexBin"`

	// LegacyPings holds the settings of scheduled pings, a removed feature. Only
	// the Codex path is still of use; the rest goes at the next save.
	LegacyPings json.RawMessage `json:"pings,omitempty"`

	// LegacyAlertThresholds is the pre-Alerts field, migrated on load.
	LegacyAlertThresholds []int `json:"alertThresholds,omitempty"`
}

// Defaults returns the built-in configuration before account discovery.
func Defaults() Config {
	return Config{
		// Each refresh starts the Codex program once per account. Refreshing
		// again at a reset time keeps rollovers feeling instant.
		PollSeconds: 600,
		Alerts: Alerts{
			Session:    true,
			Weekly:     true,
			Thresholds: []int{75, 90},
			Quiet:      QuietHours{Enabled: false, Start: "23:00", End: "08:00"},
			present:    true,
		},
		Display: defaultDisplay(),
		Status:  StatusFeed{Enabled: true, PollSeconds: 60, present: true},
		Theme:   "coral-dark",
	}
}

// AlwaysOnTopEnabled resolves the tri-state field (absent means on).
func (c Config) AlwaysOnTopEnabled() bool {
	return c.AlwaysOnTop == nil || *c.AlwaysOnTop
}

// Dir returns the app's config directory, creating it if needed and
// migrating the pre-rename directory on first run.
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return dirIn(base)
}

// dirIn is Dir with an injectable base, so migration is testable.
func dirIn(base string) (string, error) {
	dir := filepath.Join(base, appDirName)

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		legacy := filepath.Join(base, legacyAppDirName)
		if info, lerr := os.Stat(legacy); lerr == nil && info.IsDir() {
			if rerr := os.Rename(legacy, dir); rerr != nil {
				// Non-fatal: a fresh directory is still usable, just empty.
				log.Printf("migrating %s -> %s: %v", legacy, dir, rerr)
			}
		}
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// Path returns the config file path.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Load reads the config file, seeding it via discovery on first run.
func Load(home string) (Config, error) {
	path, err := Path()
	if err != nil {
		return Config{}, err
	}

	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		cfg := Defaults()
		cfg.Accounts = DiscoverAccounts(home)
		cfg.CodexAccounts = DiscoverCodexAccounts(home)
		cfg.CodexBin = DiscoverCodexBin(home)
		if err := Save(cfg); err != nil {
			return Config{}, err
		}
		return cfg, cfg.Validate()
	}
	if err != nil {
		return Config{}, err
	}

	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg.applyDefaults()
	// Empty means the first run found no sign-in; look again, or the app would
	// stay without accounts after the user signs in.
	if len(cfg.Accounts) == 0 {
		cfg.Accounts = DiscoverAccounts(home)
	}
	if len(cfg.CodexAccounts) == 0 {
		cfg.CodexAccounts = DiscoverCodexAccounts(home)
	}
	for i := range cfg.CodexAccounts {
		cfg.CodexAccounts[i].Provider = ProviderCodex
	}
	if !isFile(cfg.CodexBin) {
		// Never set, or moved by an update.
		cfg.CodexBin = DiscoverCodexBin(home)
	}
	return cfg, cfg.Validate()
}

// Save writes the config file atomically.
func Save(cfg Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (c *Config) applyDefaults() {
	d := Defaults()
	// Provider is json:"-", so accounts read from disk come back with it
	// empty.
	for i := range c.Accounts {
		c.Accounts[i].Provider = ProviderClaude
	}
	for i := range c.CodexAccounts {
		c.CodexAccounts[i].Provider = ProviderCodex
	}
	// Configs saved before labels had to be unique may hold duplicates.
	c.Accounts = withUniqueLabels(c.Accounts)
	c.CodexAccounts = withUniqueLabels(c.CodexAccounts)
	if c.PollSeconds == 0 {
		c.PollSeconds = d.PollSeconds
	}
	if !c.Alerts.present {
		// File predates the alerts block: enable both windows and migrate
		// the legacy threshold list if one was set.
		c.Alerts = d.Alerts
		if len(c.LegacyAlertThresholds) > 0 {
			c.Alerts.Thresholds = c.LegacyAlertThresholds
		}
	}
	if len(c.Alerts.Thresholds) == 0 {
		c.Alerts.Thresholds = d.Alerts.Thresholds
	}
	if c.Alerts.Quiet.Start == "" && c.Alerts.Quiet.End == "" {
		c.Alerts.Quiet = d.Alerts.Quiet
	}
	if c.Display.LegacyFable != nil {
		c.Display.ModelWeekly = *c.Display.LegacyFable
		c.Display.LegacyFable = nil
	}
	if !c.Display.present {
		c.Display = d.Display
	}
	if !c.Status.present {
		c.Status = d.Status
	}
	if c.Status.PollSeconds < 30 {
		c.Status.PollSeconds = d.Status.PollSeconds
	}
	if c.Theme == "" || c.Theme == legacyDefaultTheme {
		c.Theme = d.Theme
	}
	c.LegacyAlertThresholds = nil
	if c.CodexBin == "" {
		c.CodexBin = legacyCodexBin(c.LegacyPings)
	}
	c.LegacyPings = nil
}

// legacyCodexBin finds the Codex path in the settings of the removed pings.
// Whatever else is in there, or wrong with it, no longer matters.
func legacyCodexBin(pings json.RawMessage) string {
	var old struct {
		Codex struct {
			CodexBin string `json:"codexBin"`
		} `json:"codex"`
	}
	if json.Unmarshal(pings, &old) != nil {
		return ""
	}
	return old.Codex.CodexBin
}

// Validate rejects configurations the rest of the app cannot run with.
func (c Config) Validate() error {
	if c.PollSeconds < 30 {
		return fmt.Errorf("pollSeconds must be >= 30 (got %d)", c.PollSeconds)
	}
	if len(c.Accounts) == 0 {
		return fmt.Errorf("no accounts configured and none discovered; add one to the config file")
	}
	// An empty Label collapses Account.ID() (provider + ":" + Label) down to
	// "provider:" — the exact key the frontend uses for a whole provider
	// section's collapse state. Toggling that one account would then collapse
	// or expand its entire section instead.
	// Two equal labels would share one ID, and so one set of saved state.
	for _, accounts := range [][]Account{c.Accounts, c.CodexAccounts} {
		seen := map[string]bool{}
		for _, a := range accounts {
			if a.Label == "" {
				return fmt.Errorf("account at %q has an empty label", a.ConfigDir)
			}
			if seen[a.Label] {
				return fmt.Errorf("account label %q is used more than once", a.Label)
			}
			seen[a.Label] = true
		}
	}
	if len(c.Alerts.Thresholds) == 0 {
		return fmt.Errorf("alerts.thresholds must not be empty")
	}
	for _, t := range c.Alerts.Thresholds {
		if t < 1 || t > 100 {
			return fmt.Errorf("alert threshold %d out of range 1-100", t)
		}
	}
	if c.Alerts.Quiet.Enabled {
		for _, t := range []string{c.Alerts.Quiet.Start, c.Alerts.Quiet.End} {
			if _, err := time.Parse("15:04", t); err != nil {
				return fmt.Errorf("invalid quiet-hours time %q (want HH:MM)", t)
			}
		}
	}
	return nil
}

// DiscoverAccounts scans home for Claude Code config directories
// (.claude and .claude-*) and derives an account per directory.
func DiscoverAccounts(home string) []Account {
	entries, err := os.ReadDir(home)
	if err != nil {
		return nil
	}

	var accounts []Account
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() {
			continue
		}
		if name != ".claude" && !strings.HasPrefix(name, ".claude-") {
			continue
		}
		dir := filepath.Join(home, name)
		if !looksLikeClaudeConfig(dir) {
			continue
		}
		accounts = append(accounts, Account{Label: labelFor(name), ConfigDir: dir, Provider: ProviderClaude})
	}

	sort.Slice(accounts, func(i, j int) bool {
		// Default dir first, then alphabetical.
		if filepath.Base(accounts[i].ConfigDir) == ".claude" {
			return true
		}
		if filepath.Base(accounts[j].ConfigDir) == ".claude" {
			return false
		}
		return accounts[i].Label < accounts[j].Label
	})
	return withUniqueLabels(accounts)
}

// withUniqueLabels returns a copy of one provider's accounts in which every
// repeated label has a number: "Personal", "Personal 2". The first account
// with a label keeps it, and with it any state already saved under that ID.
// Empty labels are left for Validate to reject.
func withUniqueLabels(accounts []Account) []Account {
	taken := map[string]bool{}
	for _, a := range accounts {
		taken[a.Label] = true
	}

	out := append([]Account(nil), accounts...)
	seen := map[string]bool{}
	for i, a := range out {
		if a.Label != "" && seen[a.Label] {
			label := a.Label
			for n := 2; taken[label]; n++ {
				label = fmt.Sprintf("%s %d", a.Label, n)
			}
			out[i].Label = label
			taken[label] = true
		}
		seen[out[i].Label] = true
	}
	return out
}

func looksLikeClaudeConfig(dir string) bool {
	return hasAny(dir, "settings.json", "projects", "statsig")
}

// hasAny reports whether dir contains at least one of the names.
func hasAny(dir string, names ...string) bool {
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func labelFor(dirName string) string {
	if dirName == ".claude" {
		return "Personal"
	}
	suffix := strings.TrimPrefix(dirName, ".claude-")
	if suffix == "" {
		return dirName
	}
	return strings.ToUpper(suffix[:1]) + suffix[1:]
}

// DiscoverCodexAccounts scans home for Codex config directories (.codex and
// .codex-*) that the Codex program has used. It does not look at the sign-in.
//
// Bare ~/.codex mirrors bare ~/.claude: it is the default (personal)
// account's home, and .codex-work (etc.) hold the rest. It is also shared
// with the Codex desktop app and the VS Code ChatGPT extensions, which
// re-authenticate it on their own schedule. If one of them signs .codex in to
// an account that another directory already holds, markDuplicates in
// app_codex.go flags both cards, because they resolve to the same provider
// account id.
func DiscoverCodexAccounts(home string) []Account {
	entries, err := os.ReadDir(home)
	if err != nil {
		return nil
	}

	var accounts []Account
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() {
			continue
		}
		if name != ".codex" && !strings.HasPrefix(name, ".codex-") {
			continue
		}
		dir := filepath.Join(home, name)
		if !hasAny(dir, "config.toml", "sessions", "installation_id") {
			continue
		}
		accounts = append(accounts, Account{
			Label:     codexLabelFor(name),
			ConfigDir: dir,
			Provider:  ProviderCodex,
		})
	}

	sort.Slice(accounts, func(i, j int) bool {
		// Default dir first, then alphabetical.
		if filepath.Base(accounts[i].ConfigDir) == ".codex" {
			return true
		}
		if filepath.Base(accounts[j].ConfigDir) == ".codex" {
			return false
		}
		return accounts[i].Label < accounts[j].Label
	})
	return withUniqueLabels(accounts)
}

func codexLabelFor(dirName string) string {
	if dirName == ".codex" {
		return "Personal"
	}
	suffix := strings.TrimPrefix(dirName, ".codex-")
	if suffix == "" {
		return dirName
	}
	return strings.ToUpper(suffix[:1]) + suffix[1:]
}

// DiscoverCodexBin finds the codex CLI, checking common install locations
// first since GUI apps run with a minimal PATH.
func DiscoverCodexBin(home string) string {
	candidates := []string{
		"/opt/homebrew/bin/codex",
		"/usr/local/bin/codex",
		filepath.Join(home, ".local", "bin", "codex"),
	}
	for _, c := range candidates {
		if isFile(c) {
			return c
		}
	}
	if p, err := exec.LookPath("codex"); err == nil {
		return p
	}
	return ""
}
