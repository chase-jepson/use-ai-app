package main

import (
	"bytes"
	"os"
	"testing"

	"use-ai/internal/config"
)

// After a load error the app holds an empty config. Saving it would replace
// the user's file, accounts and all, so no action may write while the error
// stands.
func TestNothingSavesOverAConfigThatFailedToLoad(t *testing.T) {
	files := map[string]string{
		"no accounts":     `{"accounts":[],"theme":"harbor-light"}`,
		"bad quiet hours": `{"accounts":[{"label":"Main","configDir":"/tmp/a"}],"alerts":{"session":true,"thresholds":[75],"quietHours":{"enabled":true,"start":"9am","end":"08:00"}}}`,
		"stray comma":     `{"accounts":[{"label":"Main","configDir":"/tmp/a"}],}`,
	}
	actions := map[string]func(*App){
		"SetCollapsed":      func(a *App) { _ = a.SetCollapsed("claude:", true) },
		"ToggleAlwaysOnTop": func(a *App) { a.ToggleAlwaysOnTop() },
		"SaveConfig": func(a *App) {
			valid := config.Defaults()
			valid.Accounts = []config.Account{{Label: "Other", ConfigDir: "/tmp/b"}}
			if err := a.SaveConfig(valid); err == nil {
				t.Error("SaveConfig reported success without saving")
			}
		},
	}
	for fileName, body := range files {
		for actionName, act := range actions {
			t.Run(fileName+"/"+actionName, func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				path, err := config.Path()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}

				app := NewApp()
				if app.loadConfig(home) {
					t.Fatal("test setup: this config should fail to load")
				}
				close(app.ready)
				act(app)

				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, []byte(body)) {
					t.Errorf("config.json was overwritten with:\n%s", got)
				}
			})
		}
	}
}
