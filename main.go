package main

import (
	"embed"
	"log"
	"os"

	"use-ai/internal/config"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
)

//go:embed all:frontend
var assets embed.FS

func main() {
	app := NewApp()

	// StartHidden is a launch-time option, so peek at the config before
	// wails.Run; startup() loads it again for everything else (idempotent).
	startHidden := false
	if home, err := os.UserHomeDir(); err == nil {
		if cfg, err := config.Load(home); err == nil {
			startHidden = cfg.StartHidden
		}
	}

	// On macOS the first submenu becomes the application menu.
	appMenu := menu.NewMenu()
	appSub := appMenu.AddSubmenu("UseAI")
	appSub.AddText("Settings…", keys.CmdOrCtrl(","), func(*menu.CallbackData) {
		app.OpenSettings()
	})
	appSub.AddText("Refresh Now", keys.CmdOrCtrl("r"), func(*menu.CallbackData) {
		app.Refresh()
	})
	app.alwaysOnTopItem = appSub.AddCheckbox("Always on Top", true, keys.CmdOrCtrl("t"), func(cd *menu.CallbackData) {
		cd.MenuItem.Checked = app.ToggleAlwaysOnTop()
	})
	appSub.AddText("Hide Window", keys.CmdOrCtrl("w"), func(*menu.CallbackData) {
		app.HideWindow()
	})
	appSub.AddSeparator()
	appSub.AddText("Quit UseAI", keys.CmdOrCtrl("q"), func(*menu.CallbackData) {
		app.Quit()
	})
	// Edit menu enables copy/paste inside the settings inputs.
	appMenu.Append(menu.EditMenu())

	err := wails.Run(&options.App{
		Title:     "UseAI",
		Width:     300,
		Height:    150,
		MinWidth:  300,
		MinHeight: 100,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		// Transparent window: the frontend's .shell paints the rounded card.
		BackgroundColour: &options.RGBA{R: 0, G: 0, B: 0, A: 0},
		OnStartup:        app.startup,
		OnDomReady:       app.domReady,
		OnShutdown:       app.shutdown,
		Bind:             []interface{}{app},
		Menu:             appMenu,
		AlwaysOnTop:      true,
		Frameless:        true,
		DisableResize:    true,
		// WebviewIsTransparent + alpha-0 BackgroundColour give a fully clear
		// window; WindowIsTranslucent would instead add a rectangular
		// NSVisualEffectView (frosted glass) that paints square corners.
		// The menu bar icon is the way back; closing/hiding never quits.
		HideWindowOnClose: true,
		StartHidden:       startHidden,
		Mac: &mac.Options{
			WebviewIsTransparent: true,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
