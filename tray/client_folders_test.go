package main

import (
	"encoding/json"
	"github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
	"reflect"
	"strings"
	"testing"
	"time"

	"gioui.org/widget"
)

// A folder as Syncthing's REST API returns it, with settings the tray
// doesn't know (they must survive an edit untouched).
const folderJSON = `{
  "id": "abcde-12345", "label": "Projects", "filesystemType": "basic", "path": "D:\\Projects",
  "type": "sendreceive",
  "devices": [
    {"deviceID": "MYID", "introducedBy": "", "encryptionPassword": ""},
    {"deviceID": "OFFICE", "introducedBy": "", "encryptionPassword": ""},
    {"deviceID": "NAS", "introducedBy": "OFFICE", "encryptionPassword": "s3cret"}
  ],
  "rescanIntervalS": 3600, "fsWatcherEnabled": true, "fsWatcherDelayS": 10, "fsWatcherTimeoutS": 0,
  "ignorePerms": false, "autoNormalize": true, "minDiskFree": {"value": 1, "unit": "%"},
  "versioning": {"type": "external", "params": {"command": "C:\\bin\\keep.cmd %FOLDER_PATH% %FILE_PATH%"},
                 "cleanupIntervalS": 3600, "fsPath": "", "fsType": "basic"},
  "copiers": 0, "pullerMaxPendingKiB": 0, "hashers": 0, "order": "random", "ignoreDelete": false,
  "maxConflicts": 10, "paused": false, "markerName": ".stfolder", "blockIndexing": true
}`

func TestFolderSettingsDecode(t *testing.T) {
	var f syncthing.FolderSettings
	if err := json.Unmarshal([]byte(folderJSON), &f); err != nil {
		t.Fatal(err)
	}
	if f.ID != "abcde-12345" || f.Path != `D:\Projects` || len(f.Devices) != 3 || f.Devices[2].EncryptionPassword != "s3cret" ||
		f.Versioning.Type != "external" || f.MinDiskFree.Unit != "%" || f.MaxConflicts != 10 {
		t.Fatalf("decoded %+v", f)
	}
}

// editorFor fills an editor the way the page does.
func editorFor(t *testing.T, f syncthing.FolderSettings, ignores []string) *folderEditor {
	t.Helper()
	e := &folderEditor{}
	e.fill(f, syncthing.IgnoreFile{Lines: ignores})
	return e
}

func testSnap() Snapshot {
	return Snapshot{MyID: "MYID", Devices: []DeviceView{{ID: "OFFICE", Name: "Office"}, {ID: "NAS", Name: "NAS"}, {ID: "LAPTOP", Name: "Laptop"}}}
}

// An untouched form must not change anything, whatever the folder has
// (external versioning, missing params, encrypted devices...).
func TestEditorUntouchedIsNoChange(t *testing.T) {
	var base syncthing.FolderSettings
	if err := json.Unmarshal([]byte(folderJSON), &base); err != nil {
		t.Fatal(err)
	}
	variants := []func(f *syncthing.FolderSettings){
		func(f *syncthing.FolderSettings) {},
		func(f *syncthing.FolderSettings) {
			f.Versioning = syncthing.Versioning{Type: "trashcan", Params: map[string]string{}}
		},
		func(f *syncthing.FolderSettings) {
			f.Versioning = syncthing.Versioning{Type: "simple", Params: map[string]string{"keep": "7", "cleanoutDays": "3"}}
		},
		func(f *syncthing.FolderSettings) {
			f.Versioning = syncthing.Versioning{Type: "staggered", Params: map[string]string{"maxAge": "1000"}}
		},
		func(f *syncthing.FolderSettings) { f.Versioning = syncthing.Versioning{} },
		func(f *syncthing.FolderSettings) { f.RescanIntervalS = 90; f.FSWatcherDelayS = 2.5; f.Order = "" },
		func(f *syncthing.FolderSettings) {
			f.MinDiskFree = syncthing.DiskSize{Value: 1.5, Unit: "GB"}
			f.Type = "receiveencrypted"
		},
	}
	for i, v := range variants {
		f := base.Clone()
		v(&f)
		e := editorFor(t, f, []string{"// x", "*.tmp", ""})
		got, probs := e.build(testSnap())
		if len(probs) > 0 {
			t.Errorf("variant %d: problems %q", i, probs)
		}
		if p := syncthing.FolderPatch(f, got); len(p) != 0 {
			t.Errorf("variant %d: untouched form changes %v", i, p)
		}
		if e.ign.dirty() {
			t.Errorf("variant %d: untouched ignore list counts as changed", i)
		}
	}
}

func TestEditorChangesOnlyWhatChanged(t *testing.T) {
	var f syncthing.FolderSettings
	if err := json.Unmarshal([]byte(folderJSON), &f); err != nil {
		t.Fatal(err)
	}
	e := editorFor(t, f, nil)
	e.label.SetText("Projects 2026")
	e.devs["OFFICE"].Value = false // untick
	e.devs["LAPTOP"] = &widget.Bool{Value: true}
	e.rescanMin.ed.SetText("120")
	got, probs := e.build(testSnap())
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	p := syncthing.FolderPatch(f, got)
	keys := []string{}
	for k := range p {
		keys = append(keys, k)
	}
	if len(p) != 3 || p["label"] != "Projects 2026" || p["rescanIntervalS"] != 7200 || p["devices"] == nil {
		t.Fatalf("patch %v", p)
	}
	devs := p["devices"].([]syncthing.FolderDevice)
	want := []syncthing.FolderDevice{
		{DeviceID: "MYID"},
		{DeviceID: "NAS", IntroducedBy: "OFFICE", EncryptionPassword: "s3cret"}, // kept whole
		{DeviceID: "LAPTOP"},
	}
	if !reflect.DeepEqual(devs, want) {
		t.Fatalf("devices %+v", devs)
	}
	// The PATCH body carries every field of each device, so Syncthing can't
	// keep a stale password on a reused list entry.
	bs, _ := json.Marshal(p)
	if !strings.Contains(string(bs), `"encryptionPassword":""`) || !strings.Contains(string(bs), `"encryptionPassword":"s3cret"`) {
		t.Fatalf("body %s", bs)
	}

	// Switching versioning sends a whole new versioning with only its keys.
	e = editorFor(t, f, nil)
	e.vType = "trashcan"
	got, _ = e.build(testSnap())
	p = syncthing.FolderPatch(f, got)
	v, ok := p["versioning"].(syncthing.Versioning)
	if !ok || v.Type != "trashcan" || !reflect.DeepEqual(v.Params, map[string]string{"cleanoutDays": "30"}) || len(p) != 1 {
		t.Fatalf("versioning patch %+v", p)
	}

	// Bad numbers stop the save.
	e = editorFor(t, f, nil)
	e.maxConf.ed.SetText("many")
	if _, probs := e.build(testSnap()); len(probs) == 0 {
		t.Fatal("a bad number was accepted")
	}
}

func TestNewFolderDefaults(t *testing.T) {
	def := syncthing.FolderSettings{Path: "~", RescanIntervalS: 3600, FSWatcherEnabled: true, Versioning: syncthing.Versioning{Params: map[string]string{}}}
	f := withSensibleDefaults(def)
	if f.Type != "sendreceive" || f.Versioning.Type != "trashcan" || f.Versioning.Params["cleanoutDays"] != "30" {
		t.Fatalf("%+v", f)
	}
	// Syncthing's own default versioning is kept.
	def.Versioning = syncthing.Versioning{Type: "staggered", Params: map[string]string{"maxAge": "86400"}}
	if g := withSensibleDefaults(def); g.Versioning.Type != "staggered" {
		t.Fatal("default versioning replaced")
	}
	body := syncthing.NewFolderBody(f)
	for _, k := range []string{"id", "label", "path", "type", "devices", "versioning", "paused"} {
		if _, ok := body[k]; !ok {
			t.Errorf("new folder body has no %q", k)
		}
	}
	if id := newFolderID(); len(id) != 11 || id[5] != '-' {
		t.Errorf("folder id %q", id)
	}
}

func TestSuggestPath(t *testing.T) {
	def := syncthing.FolderSettings{Path: "~"}
	got := suggestPath(def, `C:\Users\Sam`, `Design: "final"`, []string{`C:\Users\Sam\Design_ _final_`})
	if got != `C:\Users\Sam\Design_ _final_ (2)` {
		t.Errorf("got %q", got)
	}
	if got := suggestPath(syncthing.FolderSettings{Path: `D:\Sync`}, `C:\Users\Sam`, "Photos", nil); got != `D:\Sync\Photos` {
		t.Errorf("got %q", got)
	}
	if !pathInside(`D:\Sync\a`, `d:\sync\`) || pathInside(`D:\Sync2`, `D:\Sync`) {
		t.Error("pathInside")
	}
}

func TestFlattenPending(t *testing.T) {
	var m map[string]struct {
		OfferedBy map[string]struct {
			Time             time.Time `json:"time"`
			Label            string    `json:"label"`
			ReceiveEncrypted bool      `json:"receiveEncrypted"`
			RemoteEncrypted  bool      `json:"remoteEncrypted"`
		} `json:"offeredBy"`
	}
	js := `{"f1":{"offeredBy":{"DEV1":{"time":"2026-11-30T10:00:00Z","label":"One","receiveEncrypted":false,"remoteEncrypted":false},
	                         "DEV2":{"time":"2026-11-30T12:00:00Z","label":"Uno","receiveEncrypted":true,"remoteEncrypted":false}}},
	        "f2":{"offeredBy":{"DEV1":{"time":"2026-11-30T11:00:00Z","label":"","receiveEncrypted":false,"remoteEncrypted":false}}}}`
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		t.Fatal(err)
	}
	ps := syncthing.FlattenPending(m)
	if len(ps) != 3 || ps[0].Device != "DEV2" || !ps[0].ReceiveEncrypted || ps[1].ID != "f2" || ps[1].Name() != "f2" || ps[2].Label != "One" {
		t.Fatalf("%+v", ps)
	}
}

func TestIgnoreFileUnreadable(t *testing.T) {
	if !(syncthing.IgnoreFile{Error: "bad"}).Unreadable() {
		t.Error("error without lines must be unreadable")
	}
	if (syncthing.IgnoreFile{Error: "bad", Lines: []string{"x["}}).Unreadable() {
		t.Error("a parse error with lines is readable")
	}
	e := &ignoreEditor{}
	e.reset(`D:\x`, syncthing.IgnoreFile{Error: "multiple #escape"})
	if e.dirty() {
		t.Error("an unreadable list must never count as changed (it would be saved)")
	}
}

// A form that stayed open must not undo what changed elsewhere meanwhile.
func TestRebasePatch(t *testing.T) {
	orig := syncthing.FolderSettings{Label: "A", Devices: []syncthing.FolderDevice{{DeviceID: "ME"}, {DeviceID: "B"}},
		Versioning: syncthing.Versioning{Type: "trashcan", Params: map[string]string{"cleanoutDays": "30"}, CleanupIntervalS: 3600}}
	// Meanwhile: device C added (with a password), versioning cleanup changed.
	cur := orig.Clone()
	cur.Devices = append(cur.Devices, syncthing.FolderDevice{DeviceID: "C", EncryptionPassword: "pw"})
	cur.Versioning.CleanupIntervalS = 7200
	// The user ticks D, unticks B and keeps 60 days.
	edited := orig.Clone()
	edited.Devices = []syncthing.FolderDevice{{DeviceID: "ME"}, {DeviceID: "D"}}
	edited.Versioning.Params["cleanoutDays"] = "60"
	p := syncthing.RebasePatch(orig, edited, cur)
	devs := p["devices"].([]syncthing.FolderDevice)
	want := []syncthing.FolderDevice{{DeviceID: "ME"}, {DeviceID: "C", EncryptionPassword: "pw"}, {DeviceID: "D"}}
	if !reflect.DeepEqual(devs, want) {
		t.Fatalf("devices %+v", devs)
	}
	v := p["versioning"].(syncthing.Versioning)
	if v.Params["cleanoutDays"] != "60" || v.CleanupIntervalS != 7200 {
		t.Fatalf("versioning %+v", v)
	}
	if _, ok := p["label"]; ok {
		t.Fatal("label sent though not changed")
	}
	// Nothing changed by the user: nothing sent, whatever changed elsewhere.
	if p := syncthing.RebasePatch(orig, orig.Clone(), cur); len(p) != 0 {
		t.Fatalf("untouched form sends %v", p)
	}
	// The user's change was already made elsewhere: nothing to send.
	if p := syncthing.RebasePatch(orig, edited, func() syncthing.FolderSettings { c := edited.Clone(); return c }()); len(p) != 0 {
		t.Fatalf("already applied: %v", p)
	}
}

func TestShadowedException(t *testing.T) {
	ls := syncthing.ParseIgnoreLines([]string{"/docs", "!/docs/keep.txt", "!/other.txt", "*.txt"})
	if j := syncthing.ShadowedBy(ls, 1); j != 0 {
		t.Errorf("exception under /docs: shadowed by %d, want 0", j)
	}
	if j := syncthing.ShadowedBy(ls, 2); j != -1 {
		t.Errorf("exception above *.txt should be fine, got %d", j)
	}
}
