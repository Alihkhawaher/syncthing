package app

import (
	"os"

	gioapp "gioui.org/app"
)

// RunSetup runs the setup program (cmd/setup) with the programs it carries
// (payload: a zip with sttray.exe and syncthing.exe) and its command line:
//
//	setup.exe [--to <folder>]   opens with that folder chosen
//	setup.exe --silent [--to <folder>] [--desktop-icon] [--no-start-menu] [--no-autostart] [--no-start]
//	                            installs without a window (exit code 1 on failure; details in
//	                            <folder>\local\<PC>\logs\setup.log)
//
// The window is in setup_ui.go.
func RunSetup(payload []byte, args []string) {
	dir, existing := setupDefaultDir()
	silent := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--to":
			if i+1 < len(args) {
				dir = args[i+1]
				existing = isInstallDir(dir)
				i++
			}
		case "--silent":
			silent = true
		}
	}
	if silent {
		opt := defaultInstallOptions(dir)
		applyInstallFlags(&opt, args)
		if _, err := runInstallFromPayload(payload, dir, opt); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	applyPalette(darkPalette)
	light := readSystemLight()
	if light {
		applyPalette(lightPalette)
	}
	u := newSetupUI(payload, dir, existing)
	setThemePalette(u.th)
	setTitleBarTheme(light, cSidebar)
	go func() {
		u.run()
		os.Exit(0)
	}()
	gioapp.Main()
}
