package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func jsonUnmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

func makeClaudeDir(t *testing.T, home, name string) {
	t.Helper()
	dir := filepath.Join(home, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverAccounts(t *testing.T) {
	home := t.TempDir()
	makeClaudeDir(t, home, ".claude")
	makeClaudeDir(t, home, ".claude-work")

	// Distractors: a bare dir with no Claude markers, and a non-claude dir.
	if err := os.MkdirAll(filepath.Join(home, ".claude-empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	makeClaudeDir(t, home, ".config")

	accounts := DiscoverAccounts(home)
	if len(accounts) != 2 {
		t.Fatalf("accounts = %+v, want 2", accounts)
	}
	if accounts[0].Label != "Personal" || filepath.Base(accounts[0].ConfigDir) != ".claude" {
		t.Errorf("first account = %+v, want Personal/.claude", accounts[0])
	}
	if accounts[1].Label != "Work" || filepath.Base(accounts[1].ConfigDir) != ".claude-work" {
		t.Errorf("second account = %+v, want Work/.claude-work", accounts[1])
	}
	for _, acct := range accounts {
		if acct.Provider != ProviderClaude {
			t.Errorf("account %+v: Provider = %q, want %q", acct, acct.Provider, ProviderClaude)
		}
	}
}

func TestDiscoverAccountsEmptyHome(t *testing.T) {
	if accounts := DiscoverAccounts(t.TempDir()); len(accounts) != 0 {
		t.Fatalf("accounts = %+v, want none", accounts)
	}
}

func TestLegacyAlertThresholdsMigrate(t *testing.T) {
	// A config file written before the alerts block existed.
	var cfg Config
	legacy := []byte(`{"accounts":[{"label":"A","configDir":"/tmp/a"}],"pollSeconds":60,"alertThresholds":[80,95]}`)
	if err := jsonUnmarshal(legacy, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.applyDefaults()

	if !cfg.Alerts.Session || !cfg.Alerts.Weekly {
		t.Error("legacy config should enable both alert windows")
	}
	if len(cfg.Alerts.Thresholds) != 2 || cfg.Alerts.Thresholds[0] != 80 {
		t.Errorf("legacy thresholds not migrated: %v", cfg.Alerts.Thresholds)
	}
	if cfg.LegacyAlertThresholds != nil {
		t.Error("legacy field should be cleared after migration")
	}
}

// Provider is json:"-", so it comes back empty after unmarshalling a config
// file — applyDefaults must stamp it, or every loaded account's ID collapses
// to ":Personal", still colliding across providers.
func TestApplyDefaultsStampsProviderOnLoadedAccounts(t *testing.T) {
	var cfg Config
	raw := []byte(`{"accounts":[{"label":"Personal","configDir":"/tmp/a"},{"label":"Work","configDir":"/tmp/b"}]}`)
	if err := jsonUnmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.applyDefaults()

	for _, acct := range cfg.Accounts {
		if acct.Provider != ProviderClaude {
			t.Errorf("account %+v: Provider = %q, want %q", acct, acct.Provider, ProviderClaude)
		}
	}
}

// Mirrors TestApplyDefaultsStampsProviderOnLoadedAccounts for CodexAccounts.
// Account.Provider is json:"-", so entries read from disk come back with an
// empty Provider; without the stamping loop in applyDefaults, ID() collapses
// to ":Personal" / ":Work" and collides with any Claude account of the same
// label.
func TestApplyDefaultsStampsProviderOnLoadedCodexAccounts(t *testing.T) {
	var cfg Config
	raw := []byte(`{"accounts":[{"label":"Personal","configDir":"/tmp/a"}],"codexAccounts":[{"label":"Personal","configDir":"/tmp/c"},{"label":"Work","configDir":"/tmp/d"}]}`)
	if err := jsonUnmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.applyDefaults()

	for _, acct := range cfg.CodexAccounts {
		if acct.Provider != ProviderCodex {
			t.Errorf("account %+v: Provider = %q, want %q", acct, acct.Provider, ProviderCodex)
		}
		if want := "codex:" + acct.Label; acct.ID() != want {
			t.Errorf("account %+v: ID() = %q, want %q", acct, acct.ID(), want)
		}
	}
}

// A config file written before Display.Status existed has a "display" block
// without a "status" key. The whole-struct present guard in applyDefaults
// only backfills Display when the block is missing entirely, which it isn't
// here — so Status must be defaulted on by the field-level check inside
// Display.UnmarshalJSON instead, or every upgrading user loses the row.
func TestDisplayStatusDefaultsOnForPreExistingDisplayBlock(t *testing.T) {
	var cfg Config
	raw := []byte(`{"accounts":[{"label":"A","configDir":"/tmp/a"}],"display":{"session":true,"weekly":true,"fable":true,"tokens":true,"mix":false,"sparkline":false}}`)
	if err := jsonUnmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.applyDefaults()

	if !cfg.Display.Status {
		t.Error("status row should default on for a display block that predates it")
	}
	// The rest of the pre-existing block must survive untouched.
	if cfg.Display.Mix || cfg.Display.Sparkline {
		t.Error("pre-existing explicit false values were overwritten")
	}
}

// Once a user has saved with the status key present (Settings always writes
// the full display object), an explicit false must stick — the same
// stay-off guarantee TestExplicitAlertsOffStayOff proves for alerts.
func TestExplicitDisplayStatusOffStaysOff(t *testing.T) {
	var cfg Config
	raw := []byte(`{"accounts":[{"label":"A","configDir":"/tmp/a"}],"display":{"session":true,"weekly":true,"fable":true,"tokens":true,"mix":true,"sparkline":true,"status":false}}`)
	if err := jsonUnmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.applyDefaults()

	if cfg.Display.Status {
		t.Error("explicitly disabled status row was re-enabled by defaults")
	}
}

// Field-agnostic guard: TestDisplayStatusDefaultsOnForPreExistingDisplayBlock
// above only proves Status specifically defaults on. This proves the
// mechanism generalizes to any field, so the next row added
// (such as Display.ModelWeekly) is covered without a dedicated test of its own. A
// display block that sets only "session" must still default every other row
// — including Status — rather than leaving them at Go's zero value.
func TestDisplayUnmarshalDefaultsEveryAbsentField(t *testing.T) {
	var cfg Config
	raw := []byte(`{"accounts":[{"label":"A","configDir":"/tmp/a"}],"display":{"session":false}}`)
	if err := jsonUnmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.applyDefaults()

	if cfg.Display.Session {
		t.Error("explicit session:false was not honored")
	}
	got := cfg.Display
	got.Session = true // the one field this config set explicitly; ignore it below
	if want := Defaults().Display; got != want {
		t.Errorf("absent Display fields did not inherit the defaults: got %+v, want %+v", got, want)
	}
}

func TestExplicitAlertsOffStayOff(t *testing.T) {
	var cfg Config
	raw := []byte(`{"accounts":[{"label":"A","configDir":"/tmp/a"}],"alerts":{"session":false,"weekly":false,"thresholds":[75,90]}}`)
	if err := jsonUnmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.applyDefaults()

	if cfg.Alerts.Session || cfg.Alerts.Weekly {
		t.Error("explicitly disabled alerts were re-enabled by defaults")
	}
}

// Mirrors TestExplicitAlertsOffStayOff for StatusFeed: once a user has
// explicitly turned status off, applyDefaults must not silently flip it back
// on just because the block is present in the file.
func TestExplicitStatusFeedOffStaysOff(t *testing.T) {
	var cfg Config
	raw := []byte(`{"accounts":[{"label":"A","configDir":"/tmp/a"}],"status":{"enabled":false,"pollSeconds":45}}`)
	if err := jsonUnmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.applyDefaults()

	if cfg.Status.Enabled {
		t.Error("explicitly disabled status feed was re-enabled by defaults")
	}
}

func TestValidate(t *testing.T) {
	valid := Defaults()
	valid.Accounts = []Account{{Label: "A", ConfigDir: "/tmp/a"}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"no accounts", func(c *Config) { c.Accounts = nil }},
		{"poll too aggressive", func(c *Config) { c.PollSeconds = 5 }},
		{"bad quiet hours", func(c *Config) { c.Alerts.Quiet = QuietHours{Enabled: true, Start: "25:00", End: "08:00"} }},
		{"empty thresholds", func(c *Config) { c.Alerts.Thresholds = nil }},
		{"threshold out of range", func(c *Config) { c.Alerts.Thresholds = []int{75, 150} }},
		// An empty Label produces "provider:" via Account.ID() — the exact
		// string used as the collapse key for a whole provider section
		// (frontend/main.js's sectionID). A hand-edited config.json with a
		// blank label would collapse the wrong thing when that one account is
		// toggled, so it must never load.
		{"empty account label", func(c *Config) {
			c.Accounts = append(c.Accounts, Account{Label: "", ConfigDir: "/tmp/b"})
		}},
		{"duplicate account label", func(c *Config) {
			c.Accounts = append(c.Accounts, Account{Label: "A", ConfigDir: "/tmp/b"})
		}},
		{"empty codex account label", func(c *Config) {
			c.CodexAccounts = []Account{{Label: "", ConfigDir: "/tmp/c", Provider: ProviderCodex}}
		}},
	}
	for _, tc := range cases {
		cfg := Defaults()
		cfg.Accounts = []Account{{Label: "A", ConfigDir: "/tmp/a"}}
		tc.mutate(&cfg)
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: expected validation error", tc.name)
		}
	}
}

func TestDirInMigratesLegacyDirectory(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "use-claude")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(legacy, "alert-state.json")
	if err := os.WriteFile(marker, []byte(`{"Personal|x":"t"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	dir, err := dirIn(base)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := dir, filepath.Join(base, "use-ai"); got != want {
		t.Fatalf("dir = %q, want %q", got, want)
	}
	moved, err := os.ReadFile(filepath.Join(dir, "alert-state.json"))
	if err != nil {
		t.Fatalf("alert state did not survive migration: %v", err)
	}
	if string(moved) != `{"Personal|x":"t"}` {
		t.Fatalf("alert state corrupted: %s", moved)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy dir still present after migration")
	}
}

func TestDirInPrefersExistingNewDirectory(t *testing.T) {
	base := t.TempDir()
	for _, name := range []string{"use-claude", "use-ai"} {
		if err := os.MkdirAll(filepath.Join(base, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "use-ai", "config.json"), []byte(`{"new":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "use-claude", "config.json"), []byte(`{"old":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	dir, err := dirIn(base)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"new":true}` {
		t.Fatalf("existing new config was overwritten by legacy: %s", got)
	}
}

func TestDirInCreatesFreshWhenNeitherExists(t *testing.T) {
	base := t.TempDir()
	dir, err := dirIn(base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("fresh dir not created: %v", err)
	}
}

func TestLabelFor(t *testing.T) {
	cases := map[string]string{
		".claude":         "Personal",
		".claude-work":    "Work",
		".claude-sandbox": "Sandbox",
	}
	for in, want := range cases {
		if got := labelFor(in); got != want {
			t.Errorf("labelFor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDiscoverCodexAccountsLabelsDirectories(t *testing.T) {
	home := t.TempDir()
	// Bare .codex is the personal account (mirroring bare .claude);
	// .codex-work is the work account.
	for _, name := range []string{".codex", ".codex-work"} {
		dir := filepath.Join(home, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A directory that Codex never used is not an account.
	if err := os.MkdirAll(filepath.Join(home, ".codex-empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	got := DiscoverCodexAccounts(home)
	if len(got) != 2 {
		t.Fatalf("discovered %d accounts, want 2: %+v", len(got), got)
	}
	labels := map[string]string{}
	for _, a := range got {
		if a.Provider != ProviderCodex {
			t.Fatalf("account %q has provider %q", a.Label, a.Provider)
		}
		labels[a.Label] = filepath.Base(a.ConfigDir)
	}
	if labels["Personal"] != ".codex" {
		t.Fatalf("Personal maps to %q, want .codex", labels["Personal"])
	}
	if labels["Work"] != ".codex-work" {
		t.Fatalf("Work maps to %q, want .codex-work", labels["Work"])
	}
}

// Bare ~/.codex mirrors bare ~/.claude: it is the default account's home, so
// it must be discovered like any other Codex config directory, even though the
// Codex desktop app and the VS Code ChatGPT extensions share it and can
// re-authenticate it. A resulting duplicate login is caught by markDuplicates
// in app_codex.go, not by exclusion here.
func TestDiscoverCodexAccountsIncludesSharedDefaultDir(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{".codex", ".codex-work"} {
		dir := filepath.Join(home, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got := DiscoverCodexAccounts(home)
	if len(got) != 2 {
		t.Fatalf("discovered %d accounts, want 2 (.codex must be included): %+v", len(got), got)
	}
	var foundDefault bool
	for _, a := range got {
		if filepath.Base(a.ConfigDir) != ".codex" {
			continue
		}
		foundDefault = true
		if a.Label != "Personal" {
			t.Fatalf(".codex labelled %q, want Personal", a.Label)
		}
	}
	if !foundDefault {
		t.Fatal(".codex was not discovered")
	}
}

func TestLegacyFableKeyUpgradesToModelWeekly(t *testing.T) {
	var cfg Config
	raw := []byte(`{"display":{"session":true,"weekly":true,"fable":true,"tokens":true,"mix":true,"sparkline":true}}`)
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.applyDefaults()
	if !cfg.Display.ModelWeekly {
		t.Fatal("legacy display.fable=true did not carry over to ModelWeekly")
	}
}

func TestExplicitModelWeeklyOffIsRespected(t *testing.T) {
	var cfg Config
	raw := []byte(`{"display":{"session":true,"weekly":true,"modelWeekly":false,"tokens":true,"mix":true,"sparkline":true}}`)
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.applyDefaults()
	if cfg.Display.ModelWeekly {
		t.Fatal("explicit modelWeekly=false was overridden")
	}
}

// loadIn runs Load against a throwaway home, so the real config is never read.
func loadIn(t *testing.T, home string) (Config, error) {
	t.Helper()
	t.Setenv("HOME", home)
	return Load(home)
}

func writeConfig(t *testing.T, home, body string) {
	t.Helper()
	t.Setenv("HOME", home)
	path, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func accountIDs(accounts []Account) []string {
	ids := make([]string, 0, len(accounts))
	for _, a := range accounts {
		ids = append(ids, a.ID())
	}
	return ids
}

// The first Load can happen before the user signs in to Claude Code: `wails
// build` runs one. It saves a config with no accounts, which must not stop a
// later launch from finding them.
func TestLoadFindsClaudeAccountsAddedAfterFirstRun(t *testing.T) {
	home := t.TempDir()
	if _, err := loadIn(t, home); err == nil {
		t.Fatal("first load without any account should report an error")
	}

	makeClaudeDir(t, home, ".claude")
	cfg, err := loadIn(t, home)
	if err != nil {
		t.Fatalf("second load: %v", err)
	}
	if got, want := accountIDs(cfg.Accounts), []string{"claude:Personal"}; !slices.Equal(got, want) {
		t.Fatalf("account IDs = %v, want %v", got, want)
	}
}

// ~/.claude and ~/.claude-personal both derive the label "Personal". Sharing
// one ID would share cached usage and alert state.
func TestDiscoveredAccountsHaveUniqueIDs(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{".claude", ".claude-personal", ".codex", ".codex-personal"} {
		makeClaudeDir(t, home, name)
		if err := os.WriteFile(filepath.Join(home, name, "config.toml"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	claude, codex := DiscoverAccounts(home), DiscoverCodexAccounts(home)
	if got, want := accountIDs(claude), []string{"claude:Personal", "claude:Personal 2"}; !slices.Equal(got, want) {
		t.Errorf("claude IDs = %v, want %v", got, want)
	}
	if got, want := accountIDs(codex), []string{"codex:Personal", "codex:Personal 2"}; !slices.Equal(got, want) {
		t.Errorf("codex IDs = %v, want %v", got, want)
	}
	// The default directory keeps the plain label, and so its saved state.
	if got := filepath.Base(claude[0].ConfigDir); got != ".claude" {
		t.Errorf("claude:Personal is %q, want .claude", got)
	}
	if got := filepath.Base(codex[0].ConfigDir); got != ".codex" {
		t.Errorf("codex:Personal is %q, want .codex", got)
	}
}

// A config saved before labels were unique must still load. The first account
// keeps its label; a generated label must not take one already in use.
func TestLoadRepairsDuplicateLabelsInSavedConfig(t *testing.T) {
	home := t.TempDir()
	writeConfig(t, home, `{"accounts":[
		{"label":"Personal","configDir":"/tmp/a"},
		{"label":"Personal","configDir":"/tmp/b"},
		{"label":"Personal 2","configDir":"/tmp/c"}]}`)

	cfg, err := loadIn(t, home)
	if err != nil {
		t.Fatalf("saved config with duplicate labels no longer loads: %v", err)
	}
	want := []string{"claude:Personal", "claude:Personal 3", "claude:Personal 2"}
	if got := accountIDs(cfg.Accounts); !slices.Equal(got, want) {
		t.Fatalf("account IDs = %v, want %v", got, want)
	}
}

// Saved accounts win over discovery: edited labels and the choice of accounts
// must survive, or alert state would no longer match.
func TestLoadKeepsSavedAccounts(t *testing.T) {
	home := t.TempDir()
	makeClaudeDir(t, home, ".claude")
	makeClaudeDir(t, home, ".claude-work")
	writeConfig(t, home, `{"accounts":[{"label":"Main","configDir":"/tmp/a"}],
		"codexAccounts":[{"label":"Main","configDir":"/tmp/b"}]}`)

	cfg, err := loadIn(t, home)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := accountIDs(cfg.Accounts), []string{"claude:Main"}; !slices.Equal(got, want) {
		t.Errorf("claude IDs = %v, want %v", got, want)
	}
	if got, want := accountIDs(cfg.CodexAccounts), []string{"codex:Main"}; !slices.Equal(got, want) {
		t.Errorf("codex IDs = %v, want %v", got, want)
	}
}

// The default theme was called "claude-dark" before. A saved old name must
// keep the same look, and other themes must not change.
func TestOldDefaultThemeNameIsRenamed(t *testing.T) {
	for saved, want := range map[string]string{
		"claude-dark": "coral-dark", "": "coral-dark", "harbor-light": "harbor-light",
	} {
		home := t.TempDir()
		writeConfig(t, home, fmt.Sprintf(`{"accounts":[{"label":"A","configDir":"/tmp/a"}],"theme":%q}`, saved))
		cfg, err := loadIn(t, home)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Theme != want {
			t.Errorf("saved theme %q loads as %q, want %q", saved, cfg.Theme, want)
		}
	}
}

// A status block that is missing from an older file must default to on.
func TestStatusFeedDefaultsOnForOlderConfig(t *testing.T) {
	home := t.TempDir()
	writeConfig(t, home, `{"accounts":[{"label":"A","configDir":"/tmp/a"}],"pollSeconds":600}`)
	cfg, err := loadIn(t, home)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Status.Enabled || cfg.Status.PollSeconds != 60 {
		t.Errorf("status = %+v, want on, every 60 seconds", cfg.Status)
	}
}

// Scheduled pings were removed. A config that still has them must load, whatever
// is in them, keep everything else, and lose them at the next save.
func TestOldPingSettingsAreIgnored(t *testing.T) {
	for name, pings := range map[string]string{
		"on":         `{"enabled":true,"times":["03:00"],"timezone":"America/Mexico_City","message":"Hey","claudeBin":"/x","codex":{"enabled":true,"codexBin":""}}`,
		"bad values": `{"enabled":true,"times":["9am"],"timezone":"Mars/Olympus_Mons"}`,
		"wrong type": `"yes"`,
		"null":       `null`,
	} {
		home := t.TempDir()
		writeConfig(t, home, `{"accounts":[{"label":"Main","configDir":"/tmp/a"}],"pollSeconds":300,"theme":"harbor-light","pings":`+pings+`}`)
		cfg, err := loadIn(t, home)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if cfg.Accounts[0].Label != "Main" || cfg.PollSeconds != 300 || cfg.Theme != "harbor-light" {
			t.Errorf("%s: other settings changed: %+v", name, cfg)
		}
		if err := Save(cfg); err != nil {
			t.Fatal(err)
		}
		path, _ := Path()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "pings") {
			t.Errorf("%s: ping settings were saved again", name)
		}
	}
}

// The path to Codex used to sit in the ping settings. A path the user set there
// must not be lost with them.
func TestCodexPathMovesOutOfPingSettings(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "my-codex")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, home, fmt.Sprintf(`{"accounts":[{"label":"A","configDir":"/tmp/a"}],"pings":{"codex":{"codexBin":%q}}}`, bin))
	for _, run := range []string{"first", "second"} {
		cfg, err := loadIn(t, home)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.CodexBin != bin {
			t.Errorf("%s load: codexBin = %q, want %q", run, cfg.CodexBin, bin)
		}
		if err := Save(cfg); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCodexIsSearchedAgainWhenItsPathIsGone(t *testing.T) {
	home := t.TempDir()
	writeConfig(t, home, `{"accounts":[{"label":"A","configDir":"/tmp/a"}],"codexBin":"/no/such/codex"}`)
	cfg, err := loadIn(t, home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CodexBin != DiscoverCodexBin(home) {
		t.Errorf("codexBin = %q", cfg.CodexBin)
	}
}
