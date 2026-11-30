// Command sttray is a light native tray app for Syncthing on Windows: it runs
// Syncthing, shows its state in the notification area, notifies about
// conflicts and errors, and resolves conflicts without walking the folders.
// It replaces SyncTrayzor, without its embedded browser or log parsing.
//
//	sttray.exe                   start (or, if running, show its window)
//	sttray.exe --show=conflicts  open the window on a page: overview,
//	                             conflicts, activity or settings
//	sttray.exe install           install into <project>\bin (+ local\), see install_windows.go
//	sttray.exe uninstall         remove it again (--purge: also settings and logs)
package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"gioui.org/app"
)

var pageNames = map[string]page{
	"overview": pageOverview, "conflicts": pageConflicts, "activity": pageActivity, "settings": pageSettings,
}

func main() {
	if runSetup(os.Args[1:]) {
		return
	}
	show := -1
	for _, arg := range os.Args[1:] {
		if v, ok := strings.CutPrefix(arg, "--show="); ok {
			if p, ok := pageNames[strings.ToLower(v)]; ok {
				show = int(p)
			}
		}
		if arg == "--dump" {
			show = dumpRequest // the running instance logs all goroutine stacks
		}
	}
	if alreadyRunning(show) {
		return // the running one was asked to show its window
	}
	_ = os.MkdirAll(logsDir(), 0o755)
	if f, err := os.OpenFile(filepath.Join(logsDir(), "sttray.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		if st, err := f.Stat(); err == nil && st.Size() > 5<<20 {
			_ = f.Truncate(0)
		}
		log.SetOutput(io.MultiWriter(f))
	}
	log.SetFlags(log.LstdFlags)
	log.Println("sttray starting")

	a := newTrayApp(loadSettings())
	go a.run()
	if show >= 0 {
		a.ui.Open(page(show))
	}
	app.Main() // Gio's event loop; never returns (Quit calls os.Exit)
}
