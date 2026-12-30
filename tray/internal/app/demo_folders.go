package app

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"os"
	"strings"
	"sync"
	"time"
)

// Demo data for the Folders page (--demo): which devices share each
// made-up folder, a share request, settings and ignore lists kept in memory.
// The repository is public: only made-up names and paths.
//
//	sttray.exe --demo --show=folders --edit-folder=projects:ignores
//
// opens the editor of a folder on a tab (general, sharing, versions,
// ignores, options; ":toggles" after ignores shows the toggles, ":presets"
// the ready-made lists); --add-folder opens the "Add a folder" page.

// The demo devices are found by name, so this keeps working whatever IDs
// demo.go gives them.
const (
	demoOfficeName = "Office PC"
	demoNASName    = "Home server"
	demoLaptopName = "Travel laptop"
)

func demoDeviceID(devs map[string]*DeviceView, name string) string {
	for id, d := range devs {
		if d.Name == name {
			return id
		}
	}
	return name
}

// loadDemoFoldersLocked adds the Folders page's demo data; s.mu is held.
func (s *State) loadDemoFoldersLocked(now time.Time) {
	demoOffice, demoNAS, demoLaptop := demoDeviceID(s.devices, demoOfficeName), demoDeviceID(s.devices, demoNASName), demoDeviceID(s.devices, demoLaptopName)
	set := func(id, typ string, devs ...string) {
		if f := s.folders[id]; f != nil {
			f.Type = typ
			f.Devices = append([]string{s.myID}, devs...)
		}
	}
	set("documents", "sendreceive", demoLaptop, demoNAS)
	set("projects", "sendreceive", demoOffice, demoNAS)
	set("photos", "sendonly", demoNAS)
	s.pending = []syncthing.PendingFolder{
		{ID: "design-assets", Label: "Design assets", Device: demoOffice, Time: now.Add(-25 * time.Minute)},
	}
}

var demoIgnoreLines = map[string][]string{
	"projects": {
		"// Windows and Office junk",
		"(?d)(?i)desktop.ini",
		"(?d)(?i)Thumbs.db",
		"(?d)~$*",
		"// The shared invoice template is a .tmp file but must be synced",
		"!/templates/invoice.tmp",
		"(?d)(?i)*.tmp",
		"// Code: packages and build output",
		"(?d)node_modules",
		"/build",
		"video/raw/",
		"#include shared-ignores.txt",
	},
	"documents": {"(?d)(?i)desktop.ini", "(?d)~$*"},
}

type demoFolders struct {
	mu       sync.Mutex
	settings map[string]syncthing.FolderSettings
	ignores  map[string][]string
}

func newDemoFolders(snap Snapshot) *demoFolders {
	ids := map[string]*DeviceView{}
	for i := range snap.Devices {
		ids[snap.Devices[i].ID] = &snap.Devices[i]
	}
	demoOffice, demoNAS, demoLaptop := demoDeviceID(ids, demoOfficeName), demoDeviceID(ids, demoNASName), demoDeviceID(ids, demoLaptopName)
	d := &demoFolders{settings: map[string]syncthing.FolderSettings{}, ignores: map[string][]string{}}
	base := syncthing.FolderSettings{
		Type: "sendreceive", RescanIntervalS: 3600, FSWatcherEnabled: true, FSWatcherDelayS: 10,
		MinDiskFree: syncthing.DiskSize{Value: 1, Unit: "%"}, MaxConflicts: 10, Order: "random",
		Versioning: syncthing.Versioning{Type: "trashcan", Params: map[string]string{"cleanoutDays": "30"}, CleanupIntervalS: 3600, FSType: "basic"},
	}
	mk := func(id, label, path string, devs ...string) syncthing.FolderSettings {
		f := base.Clone()
		f.ID, f.Label, f.Path = id, label, path
		f.Devices = []syncthing.FolderDevice{{DeviceID: snap.MyID}}
		for _, x := range devs {
			f.Devices = append(f.Devices, syncthing.FolderDevice{DeviceID: x})
		}
		return f
	}
	d.settings["documents"] = mk("documents", "Documents", `C:\Users\Sam\Documents`, demoLaptop, demoNAS)
	d.settings["projects"] = mk("projects", "Projects", `D:\Projects`, demoOffice, demoNAS)
	ph := mk("photos", "Photos", `E:\Photos`, demoNAS)
	ph.Type = "sendonly"
	ph.Versioning = syncthing.Versioning{Type: "", Params: map[string]string{}}
	d.settings["photos"] = ph
	for k, v := range demoIgnoreLines {
		d.ignores[k] = append([]string(nil), v...)
	}
	return d
}

func (d *demoFolders) Settings(ctx context.Context, id string) (syncthing.FolderSettings, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, ok := d.settings[id]
	if !ok {
		return f, syncthing.ErrDemo
	}
	return f.Clone(), nil
}

func (d *demoFolders) Defaults(ctx context.Context) (syncthing.FolderSettings, []string, string, error) {
	return syncthing.FolderSettings{
		Path: "~", Type: "sendreceive", RescanIntervalS: 3600, FSWatcherEnabled: true, FSWatcherDelayS: 10,
		MinDiskFree: syncthing.DiskSize{Value: 1, Unit: "%"}, MaxConflicts: 10,
		Versioning: syncthing.Versioning{Params: map[string]string{}, CleanupIntervalS: 3600, FSType: "basic"},
	}, nil, `C:\Users\Sam`, nil
}

func (d *demoFolders) Add(ctx context.Context, f syncthing.FolderSettings, ignores []string) (string, error) {
	return "", syncthing.ErrDemo
}

func (d *demoFolders) Patch(ctx context.Context, id string, patch map[string]any) error {
	return syncthing.ErrDemo
}

func (d *demoFolders) Remove(ctx context.Context, id string) error { return syncthing.ErrDemo }

func (d *demoFolders) Stats(ctx context.Context) (map[string]syncthing.FolderStats, error) {
	now := time.Now()
	m := map[string]syncthing.FolderStats{}
	for id, ago := range map[string]time.Duration{"documents": 12 * time.Minute, "projects": 3 * time.Minute, "photos": 41 * time.Minute} {
		var st syncthing.FolderStats
		st.LastScan = now.Add(-ago)
		m[id] = st
	}
	return m, nil
}

func (d *demoFolders) Ignores(ctx context.Context, id string) (syncthing.IgnoreFile, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return syncthing.IgnoreFile{Lines: append([]string(nil), d.ignores[id]...)}, nil
}

func (d *demoFolders) SaveToggles(ctx context.Context, root string, loaded syncthing.SharedIgnores, text string, force bool) error {
	return syncthing.ErrDemo
}

func (d *demoFolders) IgnoreImpact(ctx context.Context, id string) (syncthing.IgnoreImpact, error) {
	im := syncthing.IgnoreImpact{ImpactCount: syncthing.ImpactCount{Files: 148230, Bytes: 96 << 30}}
	for i, g := range syncthing.ToggleGroups() {
		c := syncthing.ImpactGroupCount{ID: g.ID, Lines: make([]syncthing.ImpactCount, len(g.Lines))}
		c.ImpactCount = []syncthing.ImpactCount{{Files: 412, Bytes: 3 << 20}, {Files: 38116, Bytes: 1200 << 20}, {Files: 96, Bytes: 21 << 20}, {Files: 21540, Bytes: 2900 << 20}, {Files: 8204, Bytes: 6400 << 20}}[i]
		c.Lines[0] = c.ImpactCount
		im.Groups = append(im.Groups, c)
	}
	now := time.Now()
	for _, x := range []struct {
		path string
		size int64
		ago  time.Duration
	}{{"clients/acme/orders.db", 84 << 20, 2 * time.Minute}, {"tools/time-tracker/data.sqlite", 6 << 20, 3 * time.Hour}} {
		im.Databases = append(im.Databases, syncthing.ImpactDatabase{Path: x.path, Bytes: x.size, Modified: now.Add(-x.ago).Format(time.RFC3339)})
	}
	return im, nil
}

func (d *demoFolders) SetIgnores(ctx context.Context, id string, lines []string) (syncthing.IgnoreFile, error) {
	return syncthing.IgnoreFile{}, syncthing.ErrDemo
}

func (d *demoFolders) Accept(ctx context.Context, p syncthing.PendingFolder, path string, base syncthing.FolderSettings) (bool, error) {
	return false, syncthing.ErrDemo
}

func (d *demoFolders) Dismiss(ctx context.Context, p syncthing.PendingFolder) error {
	return syncthing.ErrDemo
}
func (d *demoFolders) IgnorePending(ctx context.Context, p syncthing.PendingFolder) error {
	return syncthing.ErrDemo
}
func (d *demoFolders) Rescan(ctx context.Context, id string) error { return syncthing.ErrDemo }
func (d *demoFolders) SetPaused(ctx context.Context, id string, paused bool) error {
	return syncthing.ErrDemo
}

// demoOpen opens the page --edit-folder or --add-folder asks for.
func (p *foldersPage) demoOpen(u *UI) {
	tabs := map[string]int{"general": tabGeneral, "sharing": tabSharing, "versions": tabVersions, "ignores": tabIgnores, "options": tabOptions}
	for _, arg := range os.Args[1:] {
		if arg == "--add-folder" {
			p.openNew(u)
			return
		}
		if v, ok := strings.CutPrefix(arg, "--edit-folder="); ok {
			parts := strings.Split(v, ":")
			tab := ""
			if len(parts) > 1 {
				tab = parts[1]
			}
			presets := len(parts) > 2 && parts[2] == "presets"
			toggles := len(parts) > 2 && parts[2] == "toggles"
			p.demoHook = func(e *folderEditor) {
				if toggles {
					e.ign.setToggle(3, true)
					e.ign.tg.cur.SetDatabase("clients/acme/orders.db", true)
					return
				}
				e.ign.tg.show = false
				if presets {
					e.ign.openPresets()
					return
				}
				// Show the live description and the path tester at work.
				e.ign.addEd.SetText("*.psd")
				e.ign.testEd.SetText(`templates\invoice.tmp`)
			}
			p.openEditor(u, parts[0], tabs[tab])
			return
		}
	}
}
