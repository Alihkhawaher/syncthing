package main

import (
	"context"
	"encoding/json"
	"github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

// TestFoldersLive runs the Folders page's calls against two throwaway
// Syncthings (never your own): STTRAY_LIVE_A and STTRAY_LIVE_B are their
// --home folders, STTRAY_LIVE_DATA a folder for the synced test folders.
// Each must listen on 127.0.0.1 (A on 22100, B on 22101) with discovery
// off. Skipped when the variables are not set.
func TestFoldersLive(t *testing.T) {
	homeA, homeB, data := os.Getenv("STTRAY_LIVE_A"), os.Getenv("STTRAY_LIVE_B"), os.Getenv("STTRAY_LIVE_DATA")
	if homeA == "" || homeB == "" || data == "" {
		t.Skip("set STTRAY_LIVE_A, STTRAY_LIVE_B and STTRAY_LIVE_DATA to run against throwaway Syncthings")
	}
	cA, err := syncthing.NewClient(homeA)
	if err != nil {
		t.Fatal(err)
	}
	cB, err := syncthing.NewClient(homeB)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	stA, err := cA.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stB, err := cB.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	apiA := liveFolders{&trayApp{client: cA}}
	apiB := liveFolders{&trayApp{client: cB}}
	run := time.Now().Format("150405")

	// Pair the two.
	must(t, cA.Post(ctx, "/rest/config/devices", map[string]any{"deviceID": stB.MyID, "name": "Test B", "addresses": []string{"tcp://127.0.0.1:22101"}}, nil))
	must(t, cB.Post(ctx, "/rest/config/devices", map[string]any{"deviceID": stA.MyID, "name": "Test A", "addresses": []string{"tcp://127.0.0.1:22100"}}, nil))

	// 1. Add a folder with an ignore list: it starts with the list in place.
	def, ign, home, err := apiA.Defaults(ctx)
	must(t, err)
	t.Logf("defaults: path %q, home %q, %d default ignore lines", def.Path, home, len(ign))
	f := withSensibleDefaults(def)
	f.ID, f.Label, f.Path = "t-docs-"+run, "Docs", filepath.Join(data, "A", "docs-"+run)
	ignores := []string{"// junk", "(?d)*.tmp", "", "/build"}
	_, err = apiA.Add(ctx, f, ignores)
	must(t, err)
	got, err := apiA.Settings(ctx, f.ID)
	must(t, err)
	if got.Paused || got.Versioning.Type != "trashcan" || got.Versioning.Params["cleanoutDays"] != "30" || got.Label != "Docs" {
		t.Fatalf("added folder: %+v", got)
	}
	ig, err := apiA.Ignores(ctx, f.ID)
	must(t, err)
	if !slices.Equal(normIgnore(ig.Lines), normIgnore(ignores)) || ig.Error != "" {
		t.Fatalf("ignores after add: %q (%s)", ig.Lines, ig.Error)
	}
	// Adding the same ID again is refused (Syncthing would overwrite).
	if _, err := apiA.Add(ctx, f, nil); err == nil {
		t.Fatal("a second folder with the same ID was accepted")
	}

	// 2. Edit through the form: untouched = no change; then label + device.
	var rawBefore map[string]any
	must(t, cA.Get(ctx, "/rest/config/folders/"+f.ID, &rawBefore))
	snap := Snapshot{MyID: stA.MyID, Devices: []DeviceView{{ID: stB.MyID, Name: "Test B"}}}
	e := &folderEditor{}
	e.fill(got, ig)
	b, probs := e.build(snap)
	if len(probs) > 0 || len(syncthing.FolderPatch(got, b)) != 0 {
		t.Fatalf("untouched form: %q %v", probs, syncthing.FolderPatch(got, b))
	}
	e.label.SetText("Docs renamed")
	e.sharingTab(&UI{}, snap, b) // creates the device boxes
	e.devs[stB.MyID].Value = true
	b, _ = e.build(snap)
	patch := syncthing.FolderPatch(got, b)
	if len(patch) != 2 {
		t.Fatalf("patch %v", patch)
	}
	must(t, apiA.Patch(ctx, f.ID, patch))
	var rawAfter map[string]any
	must(t, cA.Get(ctx, "/rest/config/folders/"+f.ID, &rawAfter))
	for k, v := range rawBefore {
		if k == "label" || k == "devices" {
			continue
		}
		if !reflect.DeepEqual(rawAfter[k], v) {
			t.Errorf("setting %q changed: %v -> %v", k, v, rawAfter[k])
		}
	}
	if rawAfter["label"] != "Docs renamed" {
		t.Errorf("label %v", rawAfter["label"])
	}

	// 3. Ignore list: save, then a change on disk is seen before saving over it.
	_, err = apiA.SetIgnores(ctx, f.ID, []string{"*.bak", "!keep.bak"})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(f.Path, ".stignore"), []byte("*.bak\r\n*.old\r\n"), 0o644))
	ig, err = apiA.Ignores(ctx, f.ID)
	must(t, err)
	if !slices.Equal(ig.Lines, []string{"*.bak", "*.old"}) {
		t.Fatalf("hand-edited list not seen: %q", ig.Lines)
	}
	// An unreadable list is reported as unreadable (never overwritten).
	must(t, os.WriteFile(filepath.Join(f.Path, ".stignore"), []byte("#escape=x\n#escape=y\n*.x\n"), 0o644))
	ig, err = apiA.Ignores(ctx, f.ID)
	must(t, err)
	if !ig.Unreadable() {
		t.Fatalf("broken list should be unreadable: %+v", ig)
	}
	must(t, os.WriteFile(filepath.Join(f.Path, ".stignore"), []byte("*.bak\n"), 0o644))

	// 4. Share requests: B offers two folders to A.
	for _, id := range []string{"t-share-" + run, "t-nope-" + run} {
		fb := withSensibleDefaults(def)
		fb.ID, fb.Label, fb.Path = id, "From B "+id, filepath.Join(data, "B", id)
		fb.Devices = []syncthing.FolderDevice{{DeviceID: stA.MyID}}
		_, err = apiB.Add(ctx, fb, nil)
		must(t, err)
	}
	var pend []syncthing.PendingFolder
	for i := 0; i < 60; i++ {
		pend, err = cA.PendingFolders(ctx)
		must(t, err)
		n := 0
		for _, p := range pend {
			if p.Device == stB.MyID && (p.ID == "t-share-"+run || p.ID == "t-nope-"+run) {
				n++
			}
		}
		if n == 2 {
			break
		}
		time.Sleep(time.Second)
	}
	var share, nope syncthing.PendingFolder
	for _, p := range pend {
		switch p.ID {
		case "t-share-" + run:
			share = p
		case "t-nope-" + run:
			nope = p
		}
	}
	if share.ID == "" || nope.ID == "" {
		t.Fatalf("share requests not seen: %+v", pend)
	}
	dst := filepath.Join(data, "A", "share-"+run)
	existing, err := apiA.Accept(ctx, share, dst, withSensibleDefaults(def))
	must(t, err)
	acc, err := apiA.Settings(ctx, share.ID)
	must(t, err)
	if existing || acc.Path != dst || !acc.SharedWith(stB.MyID) || acc.Label != share.Label {
		t.Fatalf("accepted: existing=%v %+v", existing, acc)
	}
	must(t, apiA.IgnorePending(ctx, nope))
	var dev struct {
		IgnoredFolders []struct{ ID string } `json:"ignoredFolders"`
	}
	must(t, cA.Get(ctx, "/rest/config/devices/"+stB.MyID, &dev))
	found := false
	for _, x := range dev.IgnoredFolders {
		found = found || x.ID == nope.ID
	}
	if !found {
		t.Fatalf("ignored folder not on the device: %+v", dev)
	}

	// 5. Stop syncing: the files stay.
	keep := filepath.Join(f.Path, "important.txt")
	must(t, os.WriteFile(keep, []byte("do not lose me"), 0o644))
	must(t, apiA.Remove(ctx, f.ID))
	if _, err := apiA.Settings(ctx, f.ID); err == nil {
		t.Fatal("folder still configured after Remove")
	}
	if bs, err := os.ReadFile(keep); err != nil || string(bs) != "do not lose me" {
		t.Fatalf("file gone after Remove: %v", err)
	}

	// 6. Adding the same folder again keeps the .stignore it still has,
	// adding the form's new lines at its end.
	f2 := f
	f2.ID = "t-again-" + run
	note, err := apiA.Add(ctx, f2, []string{"*.bak", "*.new"})
	must(t, err)
	ig, err = apiA.Ignores(ctx, f2.ID)
	must(t, err)
	if !slices.Equal(normIgnore(ig.Lines), []string{"*.bak", "*.new"}) || note == "" {
		t.Fatalf("re-added folder's list: %q (note %q)", ig.Lines, note)
	}
	if st, err := apiA.Settings(ctx, f2.ID); err != nil || st.Paused {
		t.Fatalf("re-added folder paused or missing: %v", err)
	}
	must(t, apiA.Remove(ctx, f2.ID))

	// 7. Accepting needs a path.
	if _, err := apiA.Accept(ctx, syncthing.PendingFolder{ID: "t-nopath-" + run, Device: stB.MyID}, " ", withSensibleDefaults(def)); err == nil {
		t.Fatal("accepted a folder with no path")
	}

	j, _ := json.Marshal(acc.Versioning)
	t.Logf("ok; accepted folder versioning %s", j)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
