package main

import (
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"
)

// Notifications must be rare (Ali, 2026-11-30: "I hate notifications, so
// maybe once a day ... not per folder, globally"). One shared budget for every
// kind: at most one notification per Settings.NotifyEveryHours (default 24).
// What is held back stays visible on the tray icon (red for errors, amber dot
// for conflicts) and in the window, and is logged.
//
// On top of that, a folder error is only considered when it is still there a
// minute later: Syncthing's error counts drop to 0 and come back on every
// pull retry.

const errorSettle = time.Minute

// notifyGate remembers when the last notification was shown, in a file
// (path; empty = memory only), so restarting the tray or signing in again
// does not reset the daily budget.
type notifyGate struct {
	mu   sync.Mutex
	path string
	last time.Time
}

func newNotifyGate() *notifyGate { return &notifyGate{} }

func newNotifyGateFile(path string) *notifyGate {
	g := &notifyGate{path: path}
	if bs, err := os.ReadFile(path); err == nil {
		var st struct {
			Last time.Time `json:"lastNotification"`
		}
		if json.Unmarshal(bs, &st) == nil {
			g.last = st.Last
		}
	}
	return g
}

// allow reports whether a notification may be shown now (one per interval,
// whatever its kind), and if so records it.
func (g *notifyGate) allow(every time.Duration, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.last.IsZero() && now.Sub(g.last) < every {
		return false
	}
	g.last = now
	if g.path != "" {
		bs, _ := json.Marshal(map[string]time.Time{"lastNotification": now})
		_ = os.WriteFile(g.path, bs, 0o644)
	}
	return true
}

// notifyInterval: NotifyEveryHours as a duration; 0 means no limit.
func (a *trayApp) notifyInterval() time.Duration {
	h := a.Settings().NotifyEveryHours
	if h < 0 {
		h = 24
	}
	return time.Duration(h * float64(time.Hour))
}

// notify shows a notification if the shared budget allows it; either way
// it is logged. kind is only for the log.
func (a *trayApp) notify(kind, title, msg string) bool {
	if !a.gate.allow(a.notifyInterval(), time.Now()) {
		log.Printf("notify held back (%s; one per %v): %s - %s", kind, a.notifyInterval(), title, msg)
		return false
	}
	log.Printf("notify (%s): %s - %s", kind, title, msg)
	a.tray.Notify(title, msg)
	return true
}

// folderErrored is called when a folder's error count goes from 0 to more.
// It notifies only if the folder still has errors after errorSettle.
func (a *trayApp) folderErrored(folderName string) {
	go func() {
		time.Sleep(errorSettle)
		for _, f := range a.st.Snapshot().Folders {
			if f.Name() == folderName && !f.Paused && (f.Status.Errors > 0 || f.Status.Error != "") {
				a.notify("error", "Sync error", folderName+" has files that could not be synced. Open Syncthing Tray for details.")
				return
			}
		}
	}()
}
