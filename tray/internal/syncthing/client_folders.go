package syncthing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"time"
)

// Folder configuration through Syncthing's REST config API.
//
// Data safety: an edit sends only the settings that changed (PATCH), so any
// setting the tray doesn't know about stays exactly as it was. A shared
// device is always sent with all its fields (its encryption password
// included), because Syncthing decodes the list over the existing one.

func init() {
	// Folder share requests from other devices.
	trayEvents += ",PendingFoldersChanged"
}

// FolderDevice is one device a folder is shared with.
type FolderDevice struct {
	DeviceID           string `json:"deviceID"`
	IntroducedBy       string `json:"introducedBy"`
	EncryptionPassword string `json:"encryptionPassword"`
}

type Versioning struct {
	Type             string            `json:"type"`
	Params           map[string]string `json:"params"`
	CleanupIntervalS int               `json:"cleanupIntervalS"`
	FSPath           string            `json:"fsPath"`
	FSType           string            `json:"fsType"`
}

func (v Versioning) Param(k string) string { return v.Params[k] }

// DiskSize is Syncthing's {value, unit}: unit "%" or "kB", "MB", "GB", "TB".
type DiskSize struct {
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
}

// FolderSettings are the folder settings the tray shows and edits.
type FolderSettings struct {
	ID               string         `json:"id"`
	Label            string         `json:"label"`
	Path             string         `json:"path"`
	Type             string         `json:"type"`
	Devices          []FolderDevice `json:"devices"`
	RescanIntervalS  int            `json:"rescanIntervalS"`
	FSWatcherEnabled bool           `json:"fsWatcherEnabled"`
	FSWatcherDelayS  float64        `json:"fsWatcherDelayS"`
	IgnorePerms      bool           `json:"ignorePerms"`
	MinDiskFree      DiskSize       `json:"minDiskFree"`
	Versioning       Versioning     `json:"versioning"`
	Order            string         `json:"order"`
	MaxConflicts     int            `json:"maxConflicts"`
	Paused           bool           `json:"paused"`
}

// Clone returns a deep copy.
func (f FolderSettings) Clone() FolderSettings {
	c := f
	c.Devices = append([]FolderDevice(nil), f.Devices...)
	c.Versioning.Params = make(map[string]string, len(f.Versioning.Params))
	for k, v := range f.Versioning.Params {
		c.Versioning.Params[k] = v
	}
	return c
}

func (f FolderSettings) SharedWith(id string) bool {
	for _, d := range f.Devices {
		if d.DeviceID == id {
			return true
		}
	}
	return false
}

// FolderPatch returns the settings that differ between orig and edited, as
// the body of a PATCH. ID and path never change on an existing folder.
func FolderPatch(orig, edited FolderSettings) map[string]any {
	p := map[string]any{}
	set := func(key string, a, b any) {
		if !reflect.DeepEqual(a, b) {
			p[key] = b
		}
	}
	set("label", orig.Label, edited.Label)
	set("type", orig.Type, edited.Type)
	set("rescanIntervalS", orig.RescanIntervalS, edited.RescanIntervalS)
	set("fsWatcherEnabled", orig.FSWatcherEnabled, edited.FSWatcherEnabled)
	set("fsWatcherDelayS", orig.FSWatcherDelayS, edited.FSWatcherDelayS)
	set("ignorePerms", orig.IgnorePerms, edited.IgnorePerms)
	set("minDiskFree", orig.MinDiskFree, edited.MinDiskFree)
	set("order", orig.Order, edited.Order)
	set("maxConflicts", orig.MaxConflicts, edited.MaxConflicts)
	set("paused", orig.Paused, edited.Paused)
	if !sameDevices(orig.Devices, edited.Devices) {
		p["devices"] = edited.Devices
	}
	if !sameVersioning(orig.Versioning, edited.Versioning) {
		p["versioning"] = edited.Versioning
	}
	return p
}

// RebasePatch is the user's change (orig → edited) applied to the folder as
// it is now (cur), for a form that stayed open while something else (the
// web GUI, an introducer) changed the folder. Devices the user ticked or
// unticked are added to or removed from cur's list, so a device added or
// removed elsewhere stays as it was left; versioning keeps cur's values for
// whatever the user did not change. Other settings are sent only if the
// user changed them.
func RebasePatch(orig, edited, cur FolderSettings) map[string]any {
	p := FolderPatch(orig, edited)
	delete(p, "devices")
	delete(p, "versioning")
	if !sameDevices(orig.Devices, edited.Devices) {
		removed := map[string]bool{}
		for _, d := range orig.Devices {
			if !edited.SharedWith(d.DeviceID) {
				removed[d.DeviceID] = true
			}
		}
		var devs []FolderDevice
		for _, d := range cur.Devices {
			if !removed[d.DeviceID] {
				devs = append(devs, d)
			}
		}
		have := FolderSettings{Devices: devs}
		for _, d := range edited.Devices {
			if !orig.SharedWith(d.DeviceID) && !have.SharedWith(d.DeviceID) {
				devs = append(devs, d)
				have.Devices = devs
			}
		}
		if !sameDevices(cur.Devices, devs) {
			p["devices"] = devs
		}
	}
	if !sameVersioning(orig.Versioning, edited.Versioning) {
		v := cur.Clone().Versioning
		if edited.Versioning.Type != orig.Versioning.Type {
			v.Type = edited.Versioning.Type
			v.Params = map[string]string{}
			for k, x := range edited.Versioning.Params {
				v.Params[k] = x
			}
		} else {
			for k, x := range edited.Versioning.Params {
				if orig.Versioning.Params[k] != x {
					v.Params[k] = x
				}
			}
		}
		if edited.Versioning.FSPath != orig.Versioning.FSPath {
			v.FSPath = edited.Versioning.FSPath
		}
		if edited.Versioning.CleanupIntervalS != orig.Versioning.CleanupIntervalS {
			v.CleanupIntervalS = edited.Versioning.CleanupIntervalS
		}
		if !sameVersioning(cur.Versioning, v) {
			p["versioning"] = v
		}
	}
	return p
}

func sameDevices(a, b []FolderDevice) bool {
	if len(a) != len(b) {
		return false
	}
	am := map[string]FolderDevice{}
	for _, d := range a {
		am[d.DeviceID] = d
	}
	for _, d := range b {
		if x, ok := am[d.DeviceID]; !ok || x != d {
			return false
		}
	}
	return true
}

func sameVersioning(a, b Versioning) bool {
	if a.Type != b.Type || a.CleanupIntervalS != b.CleanupIntervalS || a.FSPath != b.FSPath || a.FSType != b.FSType {
		return false
	}
	if len(a.Params) != len(b.Params) {
		return false
	}
	for k, v := range a.Params {
		if b.Params[k] != v {
			return false
		}
	}
	return true
}

// NewFolderBody is the body of the POST that adds a folder: everything the
// form sets; the rest comes from Syncthing's folder defaults.
func NewFolderBody(f FolderSettings) map[string]any {
	return map[string]any{
		"id":               f.ID,
		"label":            f.Label,
		"path":             f.Path,
		"type":             f.Type,
		"devices":          f.Devices,
		"rescanIntervalS":  f.RescanIntervalS,
		"fsWatcherEnabled": f.FSWatcherEnabled,
		"fsWatcherDelayS":  f.FSWatcherDelayS,
		"ignorePerms":      f.IgnorePerms,
		"minDiskFree":      f.MinDiskFree,
		"versioning":       f.Versioning,
		"order":            f.Order,
		"maxConflicts":     f.MaxConflicts,
		"paused":           f.Paused,
	}
}

// FolderStats are Syncthing's per-folder statistics.
type FolderStats struct {
	LastScan time.Time `json:"lastScan"`
	LastFile struct {
		At       time.Time `json:"at"`
		Filename string    `json:"filename"`
		Deleted  bool      `json:"deleted"`
	} `json:"lastFile"`
}

// IgnoreFile is a folder's .stignore as Syncthing reads it. Lines is the
// whole file (comments and #include lines too). Error is set when Syncthing
// could not read or parse it; with an error and no lines the content is
// unknown and must not be overwritten.
type IgnoreFile struct {
	Lines []string `json:"ignore"`
	Error string   `json:"error"`
}

// Unreadable tells whether the file exists but its content is unknown.
func (f IgnoreFile) Unreadable() bool { return f.Error != "" && len(f.Lines) == 0 }

// PendingFolder is one folder another device offers to share with us.
type PendingFolder struct {
	ID               string
	Label            string
	Device           string // device ID
	Time             time.Time
	ReceiveEncrypted bool // the other device shares it encrypted: we may only keep encrypted data
	RemoteEncrypted  bool
}

func (p PendingFolder) Name() string {
	if p.Label != "" {
		return p.Label
	}
	return p.ID
}

// FlattenPending turns Syncthing's {folder: {offeredBy: {device: offer}}}
// into one entry per folder and device, newest first.
func FlattenPending(m map[string]struct {
	OfferedBy map[string]struct {
		Time             time.Time `json:"time"`
		Label            string    `json:"label"`
		ReceiveEncrypted bool      `json:"receiveEncrypted"`
		RemoteEncrypted  bool      `json:"remoteEncrypted"`
	} `json:"offeredBy"`
}) []PendingFolder {
	var out []PendingFolder
	for id, f := range m {
		for dev, o := range f.OfferedBy {
			out = append(out, PendingFolder{ID: id, Label: o.Label, Device: dev, Time: o.Time,
				ReceiveEncrypted: o.ReceiveEncrypted, RemoteEncrypted: o.RemoteEncrypted})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Time.Equal(out[j].Time) {
			return out[i].Time.After(out[j].Time)
		}
		return out[i].ID+out[i].Device < out[j].ID+out[j].Device
	})
	return out
}

// --- calls ---

func (c *Client) FolderSettings(ctx context.Context, id string) (f FolderSettings, err error) {
	err = c.Get(ctx, "/rest/config/folders/"+url.PathEscape(id), &f)
	return
}

func (c *Client) AllFolderSettings(ctx context.Context) (fs []FolderSettings, err error) {
	err = c.Get(ctx, "/rest/config/folders", &fs)
	return
}

func (c *Client) DefaultFolderSettings(ctx context.Context) (f FolderSettings, err error) {
	err = c.Get(ctx, "/rest/config/defaults/folder", &f)
	return
}

func (c *Client) DefaultIgnores(ctx context.Context) ([]string, error) {
	var d struct {
		Lines []string `json:"lines"`
	}
	err := c.Get(ctx, "/rest/config/defaults/ignores", &d)
	return d.Lines, err
}

func (c *Client) DeviceList(ctx context.Context) (ds []DeviceConfig, err error) {
	err = c.Get(ctx, "/rest/config/devices", &ds)
	return
}

// HomeDir is the user's home folder as Syncthing sees it ("~").
func (c *Client) HomeDir(ctx context.Context) (string, error) {
	var s struct {
		Tilde string `json:"tilde"`
	}
	err := c.Get(ctx, "/rest/system/status", &s)
	return s.Tilde, err
}

// AddFolder adds a new folder. It refuses an ID that is already in use:
// Syncthing's POST would silently replace that folder's settings.
func (c *Client) AddFolder(ctx context.Context, f FolderSettings) error {
	all, err := c.AllFolderSettings(ctx)
	if err != nil {
		return err
	}
	for _, x := range all {
		if x.ID == f.ID {
			return fmt.Errorf("a folder with ID %q already exists", f.ID)
		}
	}
	return c.Post(ctx, "/rest/config/folders", NewFolderBody(f), nil)
}

// PatchFolder changes only the given settings of a folder.
func (c *Client) PatchFolder(ctx context.Context, id string, patch map[string]any) error {
	if len(patch) == 0 {
		return nil
	}
	return c.do(ctx, c.http, http.MethodPatch, "/rest/config/folders/"+url.PathEscape(id), patch, nil)
}

// RemoveFolder stops syncing a folder. Syncthing removes it from its
// configuration and database only; the files on disk are left alone.
func (c *Client) RemoveFolder(ctx context.Context, id string) error {
	return c.do(ctx, c.http, http.MethodDelete, "/rest/config/folders/"+url.PathEscape(id), nil, nil)
}

func (c *Client) FolderStatsAll(ctx context.Context) (m map[string]FolderStats, err error) {
	err = c.Get(ctx, "/rest/stats/folder", &m)
	return
}

func (c *Client) Ignores(ctx context.Context, folder string) (f IgnoreFile, err error) {
	err = c.Get(ctx, "/rest/db/ignores?folder="+url.QueryEscape(folder), &f)
	return
}

// IgnoreImpact counts what groups of patterns match among the files synced
// now, and lists the live databases. Only this fork's Syncthing has it.
func (c *Client) IgnoreImpact(ctx context.Context, folder string, groups []ImpactGroup) (im IgnoreImpact, err error) {
	err = c.do(ctx, c.long, http.MethodPost, "/rest/db/ignores/impact?folder="+url.QueryEscape(folder), map[string]any{"groups": groups}, &im)
	return
}

// SetIgnores writes the folder's .stignore (Syncthing then rescans it) and
// returns the file as Syncthing now reads it.
func (c *Client) SetIgnores(ctx context.Context, folder string, lines []string) (f IgnoreFile, err error) {
	if lines == nil {
		lines = []string{}
	}
	err = c.Post(ctx, "/rest/db/ignores?folder="+url.QueryEscape(folder), map[string]any{"ignore": lines}, &f)
	return
}

func (c *Client) PendingFolders(ctx context.Context) ([]PendingFolder, error) {
	var m map[string]struct {
		OfferedBy map[string]struct {
			Time             time.Time `json:"time"`
			Label            string    `json:"label"`
			ReceiveEncrypted bool      `json:"receiveEncrypted"`
			RemoteEncrypted  bool      `json:"remoteEncrypted"`
		} `json:"offeredBy"`
	}
	if err := c.Get(ctx, "/rest/cluster/pending/folders", &m); err != nil {
		return nil, err
	}
	return FlattenPending(m), nil
}

// DismissPendingFolder forgets one share request until the device offers
// the folder again (usually when it next connects).
func (c *Client) DismissPendingFolder(ctx context.Context, folder, device string) error {
	return c.do(ctx, c.http, http.MethodDelete,
		"/rest/cluster/pending/folders?folder="+url.QueryEscape(folder)+"&device="+url.QueryEscape(device), nil, nil)
}

// IgnorePendingFolder stops a device asking to share a folder: the folder
// goes on the device's "ignored folders" list.
func (c *Client) IgnorePendingFolder(ctx context.Context, p PendingFolder) error {
	var dev struct {
		IgnoredFolders []json.RawMessage `json:"ignoredFolders"`
	}
	if err := c.Get(ctx, "/rest/config/devices/"+url.PathEscape(p.Device), &dev); err != nil {
		return err
	}
	for _, raw := range dev.IgnoredFolders {
		var o struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &o) == nil && o.ID == p.ID {
			return c.DismissPendingFolder(ctx, p.ID, p.Device)
		}
	}
	entry, _ := json.Marshal(map[string]any{"time": time.Now().UTC(), "id": p.ID, "label": p.Label})
	list := append(dev.IgnoredFolders, entry)
	if err := c.do(ctx, c.http, http.MethodPatch, "/rest/config/devices/"+url.PathEscape(p.Device),
		map[string]any{"ignoredFolders": list}, nil); err != nil {
		return err
	}
	return c.DismissPendingFolder(ctx, p.ID, p.Device)
}

// AcceptPendingFolder shares a folder another device offered. If a folder
// with that ID already exists here, the device is added to it (the path is
// not used); otherwise a new folder is made at path.
func (c *Client) AcceptPendingFolder(ctx context.Context, p PendingFolder, path string, base FolderSettings) (existing bool, err error) {
	cur, err := c.FolderSettings(ctx, p.ID)
	if err == nil {
		if cur.SharedWith(p.Device) {
			return true, nil
		}
		edited := cur.Clone()
		edited.Devices = append(edited.Devices, FolderDevice{DeviceID: p.Device})
		return true, c.PatchFolder(ctx, p.ID, FolderPatch(cur, edited))
	}
	if !isNotFound(err) {
		return false, err
	}
	if strings.TrimSpace(path) == "" {
		return false, errors.New("choose where the folder should go")
	}
	f := base.Clone()
	f.ID, f.Label, f.Path = p.ID, p.Label, path
	f.Devices = []FolderDevice{{DeviceID: p.Device}}
	if p.ReceiveEncrypted {
		f.Type = "receiveencrypted"
	}
	return false, c.AddFolder(ctx, f)
}

func isNotFound(err error) bool {
	// do() reports "<method> <path>: <status>: <body>".
	return err != nil && strings.Contains(err.Error(), ": 404 Not Found")
}

var ErrDemo = errors.New("demo: nothing is saved")
