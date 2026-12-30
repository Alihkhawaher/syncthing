package app

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

// Overall is what the tray icon shows.
type Overall int

const (
	OverallStopped Overall = iota // Syncthing not reachable
	OverallIdle                   // everything up to date
	OverallScanning
	OverallSyncing
	OverallPaused
	OverallError
)

func (o Overall) String() string {
	return [...]string{"Not running", "Up to date", "Scanning", "Syncing", "Paused", "Error"}[o]
}

type FolderView struct {
	ID, Label, Path string
	Paused          bool
	Type            string   // sendreceive, sendonly, receiveonly, receiveencrypted
	Devices         []string // device IDs it is shared with (this PC included)
	Status          syncthing.FolderStatus
	Completion      float64 // our own completion, 0..100
}

func (f FolderView) Name() string {
	if f.Label != "" {
		return f.Label
	}
	return f.ID
}

type DeviceView struct {
	ID, Name    string
	Paused      bool
	Connected   bool
	Address     string
	Type        string
	Version     string
	Completion  float64 // how far the device is with our folders
	InBytes     int64
	OutBytes    int64
	InRate      float64 // bytes/s, while the window is open
	OutRate     float64
	DisconnTime time.Time
}

type Activity struct {
	Time   time.Time
	Folder string
	Kind   string // "synced", "changed here", "changed remotely", "deleted"
	Path   string
	Error  string
}

// State is the tray's single source of truth. All fields are guarded by mu;
// readers take a Snapshot.
type State struct {
	mu sync.Mutex

	running    bool
	myID       string
	version    string
	startTime  time.Time
	folders    map[string]*FolderView
	folderList []string // config order
	devices    map[string]*DeviceView
	deviceList []string
	conflicts  []syncthing.Conflict
	activity   []Activity
	pending    []syncthing.PendingFolder // folders other devices offer to share
	lastErr    string
	proc       ProcStats
	dev        devicesState // state_devices.go: requests to connect

	changed func() // called (outside the lock) after any change
}

type Snapshot struct {
	Running   bool
	MyID      string
	Version   string
	StartTime time.Time
	Folders   []FolderView
	Devices   []DeviceView
	Conflicts []syncthing.Conflict
	Activity  []Activity
	Pending   []syncthing.PendingFolder // folder share requests from other devices
	Overall   Overall
	Detail    string // one line for the tooltip/header
	Proc      ProcStats

	PendingDevices []syncthing.PendingDevice // devices asking to connect (state_devices.go)
}

func newState(changed func()) *State {
	return &State{folders: map[string]*FolderView{}, devices: map[string]*DeviceView{}, changed: changed}
}

func (s *State) notify() {
	if s.changed != nil {
		s.changed()
	}
}

func (s *State) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := Snapshot{Running: s.running, MyID: s.myID, Version: s.version, StartTime: s.startTime, Proc: s.proc}
	for _, id := range s.folderList {
		if f := s.folders[id]; f != nil {
			snap.Folders = append(snap.Folders, *f)
		}
	}
	for _, id := range s.deviceList {
		if d := s.devices[id]; d != nil && id != s.myID {
			snap.Devices = append(snap.Devices, *d)
		}
	}
	snap.Conflicts = append(snap.Conflicts, s.conflicts...)
	snap.Activity = append(snap.Activity, s.activity...)
	snap.Pending = append(snap.Pending, s.pending...)
	snap.Overall, snap.Detail = s.overallLocked()
	snap.PendingDevices = append(snap.PendingDevices, s.dev.pending...)
	return snap
}

func (s *State) overallLocked() (Overall, string) {
	if !s.running {
		return OverallStopped, "Syncthing is not running"
	}
	var syncing, scanning, errs, paused, total int
	var syncNames []string
	for _, id := range s.folderList {
		f := s.folders[id]
		if f == nil {
			continue
		}
		total++
		switch {
		case f.Paused:
			paused++
		case f.Status.State == "error" || f.Status.Errors > 0 || f.Status.Error != "":
			errs++
		case strings.HasPrefix(f.Status.State, "sync"):
			syncing++
			syncNames = append(syncNames, fmt.Sprintf("%s %.0f%%", f.Name(), f.Completion))
		case strings.HasPrefix(f.Status.State, "scan"):
			scanning++
		}
	}
	connected := 0
	for id, d := range s.devices {
		if id != s.myID && d.Connected {
			connected++
		}
	}
	devs := fmt.Sprintf("%d of %d devices connected", connected, max(0, len(s.devices)-1))
	switch {
	case errs > 0:
		return OverallError, fmt.Sprintf("%d folder(s) with errors · %s", errs, devs)
	case syncing > 0:
		return OverallSyncing, "Syncing " + strings.Join(syncNames, ", ") + " · " + devs
	case scanning > 0:
		return OverallScanning, fmt.Sprintf("Scanning %d folder(s) · %s", scanning, devs)
	case total > 0 && paused == total:
		return OverallPaused, "All folders paused"
	}
	return OverallIdle, "Up to date · " + devs
}

// --- loading ---

// Reload fetches everything from scratch (start, reconnect, ConfigSaved).
func (s *State) Reload(ctx context.Context, c *syncthing.Client) error {
	st, err := c.Status(ctx)
	if err != nil {
		return err
	}
	ver, _ := c.Version(ctx)
	cfg, err := c.Config(ctx)
	if err != nil {
		return err
	}
	folders := map[string]*FolderView{}
	var folderList []string
	for _, fc := range cfg.Folders {
		fv := &FolderView{ID: fc.ID, Label: fc.Label, Path: fc.Path, Paused: fc.Paused, Type: fc.Type, Completion: 100}
		for _, d := range fc.Devices {
			fv.Devices = append(fv.Devices, d.DeviceID)
		}
		if !fc.Paused {
			if fs, err := c.FolderStatus(ctx, fc.ID); err == nil {
				fv.Status = fs
				fv.Completion = completionOf(fs)
			}
		}
		folders[fc.ID] = fv
		folderList = append(folderList, fc.ID)
	}
	sort.SliceStable(folderList, func(i, j int) bool {
		return strings.ToLower(folders[folderList[i]].Name()) < strings.ToLower(folders[folderList[j]].Name())
	})

	devices := map[string]*DeviceView{}
	var deviceList []string
	conns, _ := c.Connections(ctx)
	pending, _ := c.PendingFolders(ctx)
	for _, dc := range cfg.Devices {
		dv := &DeviceView{ID: dc.DeviceID, Name: dc.Name, Paused: dc.Paused}
		if dv.Name == "" {
			dv.Name = dc.DeviceID[:7]
		}
		if cn, ok := conns.Connections[dc.DeviceID]; ok {
			dv.Connected, dv.Address, dv.Type, dv.Version = cn.Connected, cn.Address, cn.Type, cn.ClientVersion
			dv.InBytes, dv.OutBytes = cn.InBytesTotal, cn.OutBytesTotal
		}
		devices[dc.DeviceID] = dv
		deviceList = append(deviceList, dc.DeviceID)
	}

	s.mu.Lock()
	s.running = true
	s.myID, s.version, s.startTime = st.MyID, ver.Version, st.StartTime
	s.folders, s.folderList = folders, folderList
	s.devices, s.deviceList = devices, deviceList
	s.pending = pending
	s.mu.Unlock()
	s.notify()

	// Completion is computed over every file and can take minutes during a
	// scan; show everything else first.
	go func() {
		for _, id := range deviceList {
			if id == st.MyID {
				continue
			}
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			comp, err := c.Completion(cctx, id)
			cancel()
			if err != nil {
				continue
			}
			s.mu.Lock()
			if d := s.devices[id]; d != nil {
				d.Completion = comp.Completion
			}
			s.mu.Unlock()
			s.notify()
		}
	}()
	return nil
}

func completionOf(fs syncthing.FolderStatus) float64 {
	if fs.GlobalBytes <= 0 {
		return 100
	}
	pct := 100 * float64(fs.InSyncBytes) / float64(fs.GlobalBytes)
	if fs.NeedFiles == 0 && fs.NeedDeletes == 0 {
		pct = 100
	}
	return min(100, max(0, pct))
}

func (s *State) SetRunning(r bool) {
	s.mu.Lock()
	ch := s.running != r
	s.running = r
	s.mu.Unlock()
	if ch {
		s.notify()
	}
}

func (s *State) SetConflicts(cs []syncthing.Conflict) (added []syncthing.Conflict) {
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].FolderLabel != cs[j].FolderLabel {
			return cs[i].FolderLabel < cs[j].FolderLabel
		}
		return strings.ToLower(cs[i].Conflict) < strings.ToLower(cs[j].Conflict)
	})
	s.mu.Lock()
	old := map[string]bool{}
	for _, c := range s.conflicts {
		old[c.Folder+"\x00"+c.Conflict] = true
	}
	for _, c := range cs {
		if !old[c.Folder+"\x00"+c.Conflict] {
			added = append(added, c)
		}
	}
	s.conflicts = cs
	s.mu.Unlock()
	s.notify()
	return added
}

func (s *State) SetProc(p ProcStats) {
	s.mu.Lock()
	s.proc = p
	s.mu.Unlock()
	s.notify()
}

// SetRates updates per-device transfer rates from two connection samples.
func (s *State) SetConnections(conns syncthing.Connections, dt time.Duration) {
	s.mu.Lock()
	for id, cn := range conns.Connections {
		d := s.devices[id]
		if d == nil {
			continue
		}
		if dt > 0 && d.Connected && cn.Connected {
			d.InRate = max(0, float64(cn.InBytesTotal-d.InBytes)/dt.Seconds())
			d.OutRate = max(0, float64(cn.OutBytesTotal-d.OutBytes)/dt.Seconds())
		}
		d.InBytes, d.OutBytes = cn.InBytesTotal, cn.OutBytesTotal
		d.Connected, d.Address, d.Type = cn.Connected, cn.Address, cn.Type
	}
	s.mu.Unlock()
	s.notify()
}

// --- events ---

// EventEffects tells the app what else to do after an event.
type EventEffects struct {
	// TogglesChanged: folders whose shared ignore toggles another device changed.
	TogglesChanged   []string
	Reload           bool // config changed: reload everything
	RefreshConflicts bool
	Disconnected     *DeviceView
	NewErrors        []string // folder names that just got errors
	PendingDevices   bool     // the list of devices asking to connect changed
}

func (s *State) Apply(ev syncthing.Event) (fx EventEffects) {
	s.mu.Lock()
	defer func() {
		s.mu.Unlock()
		s.notify()
	}()
	switch ev.Type {
	case "ConfigSaved", "StartupComplete", "PendingFoldersChanged":
		fx.Reload = true

	case "PendingDevicesChanged":
		fx.PendingDevices = true

	case "StateChanged":
		var d struct{ Folder, From, To string }
		if json.Unmarshal(ev.Data, &d) == nil {
			if f := s.folders[d.Folder]; f != nil {
				f.Status.State = d.To
				if d.From == "scanning" || d.To == "idle" {
					fx.RefreshConflicts = true
				}
			}
		}

	case "FolderSummary":
		var d struct {
			Folder  string
			Summary syncthing.FolderStatus
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			if f := s.folders[d.Folder]; f != nil {
				hadErr := f.Status.Errors > 0
				f.Status = d.Summary
				f.Completion = completionOf(d.Summary)
				if !hadErr && d.Summary.Errors > 0 {
					fx.NewErrors = append(fx.NewErrors, f.Name())
				}
			}
		}

	case "FolderErrors":
		var d struct {
			Folder string
			Errors []struct{ Path, Error string }
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			if f := s.folders[d.Folder]; f != nil {
				if f.Status.Errors == 0 && len(d.Errors) > 0 {
					fx.NewErrors = append(fx.NewErrors, f.Name())
				}
				f.Status.Errors = len(d.Errors)
			}
		}

	case "FolderCompletion":
		var d struct {
			Device     string
			Folder     string
			Completion float64
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			if dv := s.devices[d.Device]; dv != nil {
				dv.Completion = d.Completion // last folder reported; good enough for a glance
			}
		}

	case "FolderPaused", "FolderResumed":
		var d struct{ ID string }
		if json.Unmarshal(ev.Data, &d) == nil {
			if f := s.folders[d.ID]; f != nil {
				f.Paused = ev.Type == "FolderPaused"
			}
		}

	case "DeviceConnected":
		var d struct {
			ID   string
			Addr string
			Type string
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			if dv := s.devices[d.ID]; dv != nil {
				dv.Connected, dv.Address, dv.Type = true, d.Addr, d.Type
				dv.DisconnTime = time.Time{}
			}
		}

	case "DeviceDisconnected":
		var d struct{ ID, Error string }
		if json.Unmarshal(ev.Data, &d) == nil {
			if dv := s.devices[d.ID]; dv != nil && dv.Connected {
				dv.Connected = false
				dv.DisconnTime = ev.Time
				cp := *dv
				fx.Disconnected = &cp
			}
		}

	case "DevicePaused", "DeviceResumed":
		var d struct{ Device string }
		if json.Unmarshal(ev.Data, &d) == nil {
			if dv := s.devices[d.Device]; dv != nil {
				dv.Paused = ev.Type == "DevicePaused"
			}
		}

	case "ItemFinished":
		var d struct{ Folder, Item, Error, Action, Type string }
		if json.Unmarshal(ev.Data, &d) == nil {
			kind := "synced"
			if d.Action == "delete" {
				kind = "deleted"
			}
			s.addActivityLocked(Activity{Time: ev.Time, Folder: s.folderNameLocked(d.Folder), Kind: kind, Path: d.Item, Error: d.Error})
			if strings.Contains(d.Item, ".sync-conflict-") {
				fx.RefreshConflicts = true
			}
			if d.Item == syncthing.SharedIgnoreFile && d.Error == "" && d.Action != "delete" {
				fx.TogglesChanged = append(fx.TogglesChanged, d.Folder)
			}
		}

	case "LocalChangeDetected", "RemoteChangeDetected":
		var d struct {
			Folder string `json:"folder"`
			Path   string `json:"path"`
			Action string `json:"action"`
		}
		if json.Unmarshal(ev.Data, &d) == nil {
			kind := "changed here"
			if ev.Type == "RemoteChangeDetected" {
				kind = "changed remotely"
			}
			if d.Action == "deleted" {
				kind += " (deleted)"
			}
			s.addActivityLocked(Activity{Time: ev.Time, Folder: s.folderNameLocked(d.Folder), Kind: kind, Path: d.Path})
			if strings.Contains(d.Path, ".sync-conflict-") {
				fx.RefreshConflicts = true
			}
		}
	}
	return fx
}

func (s *State) folderNameLocked(id string) string {
	if f := s.folders[id]; f != nil {
		return f.Name()
	}
	return id
}

const maxActivity = 300

func (s *State) addActivityLocked(a Activity) {
	s.activity = append(s.activity, a)
	if len(s.activity) > maxActivity {
		s.activity = append([]Activity(nil), s.activity[len(s.activity)-maxActivity:]...)
	}
}

// RunEvents follows Syncthing's event stream until ctx ends, reconnecting
// (and reloading) whenever Syncthing restarts.
func (s *State) RunEvents(ctx context.Context, client func() *syncthing.Client, onEffects func(EventEffects)) {
	var since int64
	connected := false
	for ctx.Err() == nil {
		c := client()
		if c == nil {
			s.SetRunning(false)
			sleepCtx(ctx, 2*time.Second)
			continue
		}
		if !connected {
			if err := s.Reload(ctx, c); err != nil {
				log.Println("reload:", err)
				s.SetRunning(false)
				sleepCtx(ctx, 2*time.Second)
				continue
			}
			connected, since = true, 0
			onEffects(EventEffects{RefreshConflicts: true, PendingDevices: true})
		}
		evs, err := c.Events(ctx, since)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Println("events:", err)
			connected = false
			s.SetRunning(false)
			sleepCtx(ctx, 2*time.Second)
			continue
		}
		// A restarted Syncthing restarts its event IDs.
		if len(evs) > 0 && evs[0].ID < since {
			since = 0
			connected = false
			continue
		}
		var all EventEffects
		for _, ev := range evs {
			since = max(since, ev.ID)
			fx := s.Apply(ev)
			all.Reload = all.Reload || fx.Reload
			all.RefreshConflicts = all.RefreshConflicts || fx.RefreshConflicts
			all.PendingDevices = all.PendingDevices || fx.PendingDevices || fx.Reload
			if fx.Disconnected != nil {
				all.Disconnected = fx.Disconnected
			}
			all.NewErrors = append(all.NewErrors, fx.NewErrors...)
			all.TogglesChanged = append(all.TogglesChanged, fx.TogglesChanged...)
		}
		if all.Reload {
			if err := s.Reload(ctx, c); err != nil {
				connected = false
			}
		}
		onEffects(all)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
