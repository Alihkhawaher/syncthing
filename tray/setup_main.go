//go:build setup

package main

import (
	_ "embed"
	"os"

	"gioui.org/app"
)

// SyncthingTray-Setup-<version>.exe: built by release-fork.ps1 with
//
//	go build -tags setup -ldflags "-H windowsgui -X main.version=<v>" -o SyncthingTray-Setup-<v>.exe .
//
// after it has written setup_payload.zip (sttray.exe and syncthing.exe of the
// same release) into this folder. The window is in setup_ui.go.
//
//	setup.exe [--to <folder>]   opens with that folder chosen
//	setup.exe --silent [--to <folder>] [--desktop-icon] [--no-start-menu] [--no-autostart] [--no-start]
//	                            installs without a window (exit code 1 on failure; details in
//	                            <folder>\local\<PC>\logs\setup.log)

//go:embed setup_payload.zip
var setupPayload []byte

func main() {
	dir, existing := setupDefaultDir()
	silent := false
	for i := 1; i < len(os.Args); i++ {
		switch os.Args[i] {
		case "--to":
			if i+1 < len(os.Args) {
				dir = os.Args[i+1]
				existing = isInstallDir(dir)
				i++
			}
		case "--silent":
			silent = true
		}
	}
	if silent {
		opt := defaultInstallOptions(dir)
		applyInstallFlags(&opt, os.Args[1:])
		if _, err := runInstallFromPayload(setupPayload, dir, opt); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	applyPalette(darkPalette)
	light := readSystemLight()
	if light {
		applyPalette(lightPalette)
	}
	u := newSetupUI(setupPayload, dir, existing)
	setThemePalette(u.th)
	setTitleBarTheme(light, cSidebar)
	go func() {
		u.run()
		os.Exit(0)
	}()
	app.Main()
}
