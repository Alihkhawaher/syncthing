package app

import (
	"os"

	gioapp "gioui.org/app"
)

// RunSetup runs the setup program (cmd/setup) with the programs it carries
// (payload: a zip with sttray.exe and syncthing.exe) and its command line:
//
//	setup.exe [--to <folder>]   opens with that folder chosen
//	setup.exe --silent [--to <folder>] [--desktop-icon | --no-desktop-icon] [--no-start-menu] [--no-autostart] [--no-start]
//	                            installs or updates without a window
//
// Exit codes without a window: 0 done; 1 failed (details in
// <folder>\local\<PC>\logs\setup.log); 2 an option it doesn't know; 4 a newer
// version is installed; 5 the folder can't be used or its drive is full.
// After 2, 4 and 5 nothing was written. The page is in setup_ui.go.
func RunSetup(payload []byte, args []string) {
	dir, _ := setupDefaultDir()
	silent, unknown := false, false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--to" && i+1 < len(args):
			dir = args[i+1]
			i++
		case a == "--silent" || a == "--quiet":
			silent = true
		case !isInstallFlag(a):
			unknown = true
		}
	}
	if silent {
		if unknown {
			os.Exit(2)
		}
		os.Exit(silentSetup(payload, dir, args))
	}
	u := newSetupUI(windowsLang(), payload, dir, isInstallDir(dir))
	go func() {
		u.run()
		os.Exit(0)
	}()
	gioapp.Main()
}

func silentSetup(payload []byte, dir string, args []string) int {
	if f := lookAtSetup(payload, dir); f.newerThere() {
		return 4
	} else if !f.mayInstall() {
		return 5
	}
	opt := defaultInstallOptions(dir)
	applyInstallFlags(&opt, args)
	if _, err := runInstallFromPayload(payload, dir, opt); err != nil {
		return 1
	}
	return 0
}
