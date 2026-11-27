// SPDX-License-Identifier: MIT
//
// Copyright (C) 2026 CFBTEL. All Rights Reserved.

// CFBTEL VPN for Mac: the window. The tunnels themselves run in the background service (cfbtelvpnd).
package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/cfbtel/cfbtel-vpn-macos/internal/version"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var icon []byte

func main() {
	app := NewApp()

	m := menu.NewMenu()
	appMenu := m.AddSubmenu("CFBTEL VPN")
	appMenu.AddText("About CFBTEL VPN", nil, func(*menu.CallbackData) { runtime.EventsEmit(app.ctx, "show:about") })
	appMenu.AddText("Check for Updates…", nil, func(*menu.CallbackData) { runtime.EventsEmit(app.ctx, "do:update-check") })
	appMenu.AddSeparator()
	appMenu.AddText("Hide CFBTEL VPN", keys.CmdOrCtrl("h"), func(*menu.CallbackData) { runtime.Hide(app.ctx) })
	appMenu.AddSeparator()
	appMenu.AddText("Quit CFBTEL VPN", keys.CmdOrCtrl("q"), func(*menu.CallbackData) { runtime.Quit(app.ctx) })
	m.Append(menu.EditMenu())
	view := m.AddSubmenu("View")
	view.AddText("Home", keys.CmdOrCtrl("1"), func(*menu.CallbackData) { runtime.EventsEmit(app.ctx, "show:page", "home") })
	view.AddText("Speed test", keys.CmdOrCtrl("2"), func(*menu.CallbackData) { runtime.EventsEmit(app.ctx, "show:page", "speed") })
	view.AddText("Diagnostics", keys.CmdOrCtrl("3"), func(*menu.CallbackData) { runtime.EventsEmit(app.ctx, "show:page", "diag") })
	m.Append(menu.WindowMenu())
	help := m.AddSubmenu("Help")
	help.AddText("Email CFBTEL support", nil, func(*menu.CallbackData) { app.OpenURL("mailto:" + supportEmail) })

	err := wails.Run(&options.App{
		Title:             "CFBTEL VPN",
		Width:             460,
		Height:            760,
		DisableResize:     true,
		HideWindowOnClose: true,
		BackgroundColour:  &options.RGBA{R: 0x0E, G: 0x22, B: 0x38, A: 255},
		AssetServer:       &assetserver.Options{Assets: assets},
		Menu:              m,
		OnStartup:         app.startup,
		Bind:              []interface{}{app},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "com.cfbtel.vpn.app",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) { runtime.WindowShow(app.ctx) },
		},
		Mac: &mac.Options{
			TitleBar:   mac.TitleBarHiddenInset(),
			Appearance: mac.NSAppearanceNameDarkAqua,
			About: &mac.AboutInfo{
				Title:   "CFBTEL VPN " + version.Number,
				Message: "© 2026 CFBTEL. All rights reserved.\n" + supportEmail,
				Icon:    icon,
			},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
