package app

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

const (
	cmdOpen = iota + 1
	cmdConflicts
	cmdWeb
	cmdPauseResume
	cmdRescan
	cmdRestart
	cmdQuit
)

type trayApp struct {
	settingsMu sync.Mutex
	settings   Settings

	st   *State
	sup  *Supervisor
	tray *Tray
	ui   *UI

	clientMu sync.Mutex
	client   *syncthing.Client

	ctx    context.Context
	cancel context.CancelFunc

	refreshConflicts chan struct{}
	trayDirty        chan struct{}
	conflictsLoaded  bool
	demo             bool            // --demo: made-up data, no Syncthing, nothing saved
	announced        map[string]bool // conflicts already announced (or there at start)
	gate             *notifyGate     // one notification per NotifyEveryHours, all kinds

	// Devices whose disconnect is pending notification.
	discMu  sync.Mutex
	discGen map[string]int
}

func newTrayApp(s Settings) *trayApp {
	a := &trayApp{
		settings:         s,
		refreshConflicts: make(chan struct{}, 1),
		trayDirty:        make(chan struct{}, 1),
		discGen:          map[string]int{},
		announced:        map[string]bool{},
		gate:             newNotifyGateFile(filepath.Join(dataDir(), "notify-state.json")),
	}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.st = newState(a.stateChanged)
	a.sup = newSupervisor(s, a.getClient, a.syncthingExited)
	a.ui = newUI(a)
	a.tray = &Tray{
		menu:      a.menu,
		onCommand: a.command,
		onOpen:    func() { a.ui.Open(pageOverview) },
		onShow: func(p int) {
			if p == dumpRequest {
				dumpGoroutines()
				return
			}
			a.ui.Open(page(p))
		},
		onBalloon:    func() { a.ui.Open(a.ui.balloonPage()) },
		onQuit:       a.Quit,
		onEndSession: a.EndSession,
	}
	return a
}

func (a *trayApp) Settings() Settings {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	return a.settings
}

func (a *trayApp) SetSettings(s Settings) error {
	a.settingsMu.Lock()
	a.settings = s
	a.settingsMu.Unlock()
	if a.demo {
		return nil
	}
	return s.save()
}

// getClient returns a client built from Syncthing's config.xml (re-read when
// it was missing or the connection failed). Never in demo mode.
func (a *trayApp) getClient() *syncthing.Client {
	if a.demo {
		return nil
	}
	a.clientMu.Lock()
	defer a.clientMu.Unlock()
	if a.client == nil {
		c, err := syncthing.NewClient(a.Settings().syncthingHome())
		if err != nil {
			return nil
		}
		a.client = c
	}
	return a.client
}

func (a *trayApp) dropClient() {
	a.clientMu.Lock()
	a.client = nil
	a.clientMu.Unlock()
}

func (a *trayApp) run() {
	ready := make(chan error, 1)
	go runTray(a.tray, ready)
	if err := <-ready; err != nil {
		log.Println("tray:", err)
	}
	a.sup.Start()
	go a.trayUpdater()
	go a.conflictRefresher()
	go a.st.RunEvents(a.ctx, a.getClientOrReset, a.effects)
}

// getClientOrReset is used by the event loop: after a failure it re-reads
// config.xml (Syncthing may have been reconfigured).
func (a *trayApp) getClientOrReset() *syncthing.Client {
	c := a.getClient()
	if c != nil && !a.st.Snapshot().Running {
		a.dropClient()
		c = a.getClient()
	}
	return c
}

func (a *trayApp) stateChanged() {
	select {
	case a.trayDirty <- struct{}{}:
	default:
	}
	a.ui.Invalidate()
}

// trayUpdater redraws the icon only when what it shows changes.
func (a *trayApp) trayUpdater() {
	type key struct {
		o         Overall
		conflicts bool
	}
	var last key
	lastTip := ""
	first := true
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.trayDirty:
		}
		time.Sleep(150 * time.Millisecond) // coalesce bursts of events
		snap := a.st.Snapshot()
		k := key{snap.Overall, len(snap.Conflicts) > 0}
		tip := "Syncthing - " + snap.Detail
		if n := len(snap.Conflicts); n > 0 {
			tip += fmt.Sprintf("\n%d conflict(s) to review", n)
		}
		if first || k != last || tip != lastTip {
			a.tray.Update(trayIcon(32, k.o, k.conflicts), tip)
			last, lastTip, first = k, tip, false
		}
	}
}

func (a *trayApp) effects(fx EventEffects) {
	for _, id := range fx.TogglesChanged {
		go a.applyToggles(id)
	}
	if fx.RefreshConflicts {
		a.RequestConflictRefresh()
	}
	if fx.PendingDevices {
		a.RequestPendingDevices() // state_devices.go
	}
	s := a.Settings()
	if s.NotifyErrors {
		for _, name := range fx.NewErrors {
			a.folderErrored(name) // notifies only if the error lasts (notify.go)
		}
	}
	if d := fx.Disconnected; d != nil && s.NotifyDevices {
		// Only tell about disconnects that last: brief reconnects are normal.
		a.discMu.Lock()
		a.discGen[d.ID]++
		gen := a.discGen[d.ID]
		a.discMu.Unlock()
		go func(id, name string) {
			time.Sleep(2 * time.Minute)
			a.discMu.Lock()
			still := a.discGen[id] == gen
			a.discMu.Unlock()
			if !still {
				return
			}
			for _, dv := range a.st.Snapshot().Devices {
				if dv.ID == id && !dv.Connected && !dv.Paused {
					a.notify("device", "Device disconnected",
						name+" has been disconnected for 2 minutes. Changes will sync when it is back.")
				}
			}
		}(d.ID, d.Name)
	}
}

func (a *trayApp) RequestConflictRefresh() {
	select {
	case a.refreshConflicts <- struct{}{}:
	default:
	}
}

// conflictRefresher re-reads the conflict list (one indexed query in the
// fork) at most every 2 s, and notifies about new conflicts.
func (a *trayApp) conflictRefresher() {
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.refreshConflicts:
		}
		time.Sleep(2 * time.Second)
		c := a.getClient()
		if c == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		cs, err := c.Conflicts(ctx)
		cancel()
		if err != nil {
			log.Println("conflicts:", err)
			continue
		}
		added := a.st.SetConflicts(cs)
		// Only conflicts never announced before: a copy that drops off the
		// list and comes back (e.g. during a scan) is not new.
		var fresh []syncthing.Conflict
		for _, c := range added {
			if !a.announced[ckey(c)] {
				fresh = append(fresh, c)
			}
		}
		for _, c := range cs {
			a.announced[ckey(c)] = true
		}
		if a.conflictsLoaded && len(fresh) > 0 && a.Settings().NotifyConflicts {
			title, msg := "New sync conflicts", fmt.Sprintf("%d new conflicts. Click to review.", len(fresh))
			if len(fresh) == 1 {
				c := fresh[0]
				title, msg = "New sync conflict",
					fmt.Sprintf("%s in %s - %s's version was kept as a copy. Click to review.", path.Base(c.Original), c.FolderLabel, c.DeviceName)
			}
			if a.notify("conflicts", title, msg) {
				a.ui.SetBalloonPage(pageConflicts)
			}
		}
		a.conflictsLoaded = true // the ones already there at start are not news
	}
}

// syncthingExited is called when the Syncthing we run stops unexpectedly.
func (a *trayApp) syncthingExited(unexpected bool, err error) {
	a.st.SetRunning(false)
	if unexpected && a.Settings().NotifyErrors {
		a.notify("stopped", "Syncthing stopped", "Syncthing stopped unexpectedly and is being restarted.")
	}
}

func (a *trayApp) menu() []MenuItem {
	snap := a.st.Snapshot()
	n := len(snap.Conflicts)
	conflicts := "Conflicts"
	if n > 0 {
		conflicts = fmt.Sprintf("Conflicts (%d)", n)
	}
	pause := "Pause all"
	if snap.Overall == OverallPaused {
		pause = "Resume all"
	}
	return []MenuItem{
		{ID: cmdOpen, Title: "Open Syncthing Tray", Default: true},
		{ID: cmdConflicts, Title: conflicts, Disabled: n == 0},
		{ID: cmdWeb, Title: "Syncthing settings (web page)", Disabled: !snap.Running},
		{},
		{ID: cmdPauseResume, Title: pause, Disabled: !snap.Running},
		{ID: cmdRescan, Title: "Rescan all", Disabled: !snap.Running},
		{ID: cmdRestart, Title: "Restart Syncthing"},
		{},
		{ID: cmdQuit, Title: "Quit"},
	}
}

func (a *trayApp) command(id int) {
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	c := a.getClient()
	switch id {
	case cmdOpen:
		a.ui.Open(pageOverview)
	case cmdConflicts:
		a.ui.Open(pageConflicts)
	case cmdWeb:
		if c != nil {
			_ = openPath(c.WebURL())
		}
	case cmdPauseResume:
		if c != nil {
			if a.st.Snapshot().Overall == OverallPaused {
				_ = c.ResumeAll(ctx)
			} else {
				_ = c.PauseAll(ctx)
			}
		}
	case cmdRescan:
		if c != nil {
			_ = c.Rescan(ctx, "")
		}
	case cmdRestart:
		a.RestartSyncthing()
	case cmdQuit:
		a.Quit()
	}
}

// dumpRequest is the page number a second "sttray.exe --dump" sends.
const dumpRequest = 99

func dumpGoroutines() {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	log.Printf("goroutine dump:\n%s", buf[:n])
}

func (a *trayApp) RestartSyncthing() {
	go func() {
		a.st.SetRunning(false)
		a.sup.Restart(a.Settings())
	}()
}

var quitOnce sync.Once

func (a *trayApp) Quit() {
	quitOnce.Do(func() {
		log.Println("sttray quitting")
		a.ui.Close()
		a.sup.Stop(30 * time.Second)
		a.tray.Quit()
		time.Sleep(300 * time.Millisecond)
		a.cancel()
		os.Exit(0)
	})
}

// EndSession runs when Windows shuts down or the user signs out. It must be
// quick: Windows only waits a few seconds. Without it Syncthing (which has no
// console to receive a signal) would be killed mid-write every shutdown.
func (a *trayApp) EndSession() {
	log.Println("Windows session ending: stopping Syncthing")
	a.sup.Stop(4 * time.Second)
}
