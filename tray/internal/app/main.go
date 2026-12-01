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
package app

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/app"
)

var pageNames = map[string]page{
	"overview": pageOverview, "folders": pageFolders, "devices": pageDevices, "conflicts": pageConflicts, "activity": pageActivity, "settings": pageSettings,
}

// version is the fork's release (e.g. v2.1.7-win.1), set at build time with
// -ldflags "-X github.com/Alihkhawaher/syncthing/tray/internal/app.version=..." by
// tools/release-fork.ps1; "dev" otherwise.
var version = "dev"

// Main runs Syncthing Tray (cmd/sttray).
func Main() {
	if runSetup(os.Args[1:]) {
		return
	}
	for _, arg := range os.Args[1:] {
		if arg == "--demo" {
			runDemo()
			return
		}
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
	log.Println("sttray", version, "starting")

	a := newTrayApp(loadSettings())
	go a.run()
	if show >= 0 {
		a.ui.Open(page(show))
	}
	app.Main() // Gio's event loop; never returns (Quit calls os.Exit)
}

// runDemo opens the window with made-up data (demo.go): no Syncthing, no
// tray icon, no settings or logs written. --show=<page> picks the page,
// --theme=light|dark|system the theme (default: system).
func runDemo() {
	log.SetOutput(io.Discard)
	show := pageOverview
	s := defaultSettings()
	for _, arg := range os.Args[1:] {
		if v, ok := strings.CutPrefix(arg, "--show="); ok {
			if p, ok := pageNames[strings.ToLower(v)]; ok {
				show = p
			}
		}
		if v, ok := strings.CutPrefix(arg, "--theme="); ok {
			s.Theme = normalizeTheme(v)
		}
	}
	a := newTrayApp(s)
	a.demo = true
	a.gate = newNotifyGate()
	a.st.loadDemo()
	a.ui.Open(show)
	go func() {
		// Quit when the window closes.
		for {
			time.Sleep(500 * time.Millisecond)
			a.ui.mu.Lock()
			open := a.ui.win != nil
			a.ui.mu.Unlock()
			if !open {
				os.Exit(0)
			}
		}
	}()
	app.Main()
}
