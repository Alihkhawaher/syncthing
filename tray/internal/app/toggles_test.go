package app

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func toggleIndex(t *testing.T, id string) int {
	t.Helper()
	i := slices.IndexFunc(syncthing.IgnoreToggles, func(x syncthing.IgnoreToggle) bool { return x.ID == id })
	if i < 0 {
		t.Fatalf("no toggle %q", id)
	}
	return i
}

func ignoreEditorFor(t *testing.T, root string, lines ...string) *ignoreEditor {
	t.Helper()
	e := &ignoreEditor{}
	e.reset(root, syncthing.IgnoreFile{Lines: lines})
	e.refreshCover()
	return e
}

func TestTogglesLeaveOwnLinesAlone(t *testing.T) {
	own := []string{"// why this is here", "(?d)node_modules", "", "!/keep/build", "/data/live.db"}
	e := ignoreEditorFor(t, t.TempDir(), own...)
	if e.dirty() {
		t.Fatal("changed before anything was touched")
	}
	b := toggleIndex(t, "build")
	e.setToggle(b, true)
	if !e.dirty() || !e.toggleState(b).on {
		t.Fatal("not switched on")
	}
	cur := e.current()
	if !slices.Equal(cur[:len(own)], own) || len(cur) != len(own)+1 || cur[len(own)] != "#include .stignore-shared" {
		t.Fatalf("list is now %q", cur)
	}
	if e.tg.cur.Has("build", "bin") || !e.tg.cur.Has("build", "build") {
		t.Error("a line that is off by default was used, or a usual one wasn't")
	}
	e.setToggle(b, false)
	if e.toggleState(b).on || strings.Contains(e.tg.cur.Build(), "\nbuild\n") {
		t.Error("not switched off")
	}
	// Off again: the include line stays, as the other lines did.
	if !slices.Equal(e.current()[:len(own)], own) {
		t.Error("own lines changed")
	}
}

func TestTogglesSaveAndReload(t *testing.T) {
	root := t.TempDir()
	e := ignoreEditorFor(t, root)
	e.setToggle(toggleIndex(t, "junk"), true)
	e.tg.cur.SetDatabase("app/live.db", true)
	if err := writeSharedIgnores(root, e.tg.loaded, e.tg.cur.Build(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, syncthing.SharedIgnoreTemp)); !errors.Is(err, os.ErrNotExist) {
		t.Error("the temporary file was left behind")
	}
	r := ignoreEditorFor(t, root, e.current()...)
	if r.dirty() || !r.toggleState(toggleIndex(t, "junk")).on || !slices.Equal(r.tg.cur.Databases(), []string{"app/live.db"}) {
		t.Errorf("not the same after loading: %q", r.tg.cur.Build())
	}

	// All off leaves a file: Syncthing stops a folder whose #include is missing.
	r.setToggle(toggleIndex(t, "junk"), false)
	r.tg.cur.SetDatabase("app/live.db", false)
	if err := writeSharedIgnores(root, r.tg.loaded, r.tg.cur.Build(), false); err != nil {
		t.Fatal(err)
	}
	if s, err := readSharedIgnores(root); err != nil || !s.Exists || len(s.Names()) != 0 {
		t.Errorf("%+v %v", s, err)
	}
}

func TestTogglesChangedOnAnotherDevice(t *testing.T) {
	root := t.TempDir()
	e := ignoreEditorFor(t, root)
	e.setToggle(toggleIndex(t, "junk"), true)
	theirs := syncthing.SharedIgnores{}
	theirs.Set("build", "Build output", []string{"build"})
	if err := os.WriteFile(filepath.Join(root, syncthing.SharedIgnoreFile), []byte(theirs.Build()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeSharedIgnores(root, e.tg.loaded, e.tg.cur.Build(), false); !errors.Is(err, errTogglesChanged) {
		t.Fatalf("their choice was overwritten: %v", err)
	}
	if err := writeSharedIgnores(root, e.tg.loaded, e.tg.cur.Build(), true); err != nil {
		t.Fatal("save mine over it:", err)
	}

	// Chosen elsewhere, not used here yet: nothing counts as on.
	os.WriteFile(filepath.Join(root, syncthing.SharedIgnoreFile), []byte(theirs.Build()), 0o644)
	f := ignoreEditorFor(t, root, "*.log")
	if !f.foreign() || f.toggleState(toggleIndex(t, "build")).on || f.dirty() {
		t.Error("another device's toggles were used without asking")
	}
	f.lines = syncthing.WithShared(f.lines)
	if f.foreign() || !f.toggleState(toggleIndex(t, "build")).on || !f.dirty() {
		t.Error("not used after saying yes")
	}
}

// On and off again before the first save: the list names the shared file, so
// it must be there, or Syncthing stops the folder.
func TestTogglesOnAndOffStillWritesTheFile(t *testing.T) {
	root := t.TempDir()
	e := ignoreEditorFor(t, root, "*.log")
	if need, _ := togglesToSave(root, e.current(), e.tg.dirty()); need {
		t.Fatal("a list without toggles needs no shared file")
	}
	i := toggleIndex(t, "junk")
	e.setToggle(i, true)
	e.setToggle(i, false)
	if !e.dirty() || !syncthing.UsesShared(e.lines) {
		t.Fatalf("list is now %q", e.current())
	}
	need, over := togglesToSave(root, e.current(), e.tg.dirty())
	if !need {
		t.Fatal("the list names a file that would not be written")
	}
	if err := (liveFolders{}).SaveToggles(t.Context(), root, e.tg.loaded, e.tg.cur.Build(), over); err != nil {
		t.Fatal(err)
	}
	if s, err := readSharedIgnores(root); err != nil || !s.Exists {
		t.Fatalf("not written: %+v %v", s, err)
	}
	if need, _ := togglesToSave(root, e.current(), false); need {
		t.Error("written again though it is there")
	}
}

// TestTogglesOnARealList reports what the toggles make of a list on this PC
// (STTRAY_REAL_STIGNORE=<path of a .stignore>). It only reads.
func TestTogglesOnARealList(t *testing.T) {
	p := os.Getenv("STTRAY_REAL_STIGNORE")
	if p == "" {
		t.Skip("set STTRAY_REAL_STIGNORE to a .stignore")
	}
	bs, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	lines := syncthing.SplitIgnoreText(string(bs))
	e := ignoreEditorFor(t, filepath.Dir(p), lines...)
	for i, x := range syncthing.IgnoreToggles {
		st := e.toggleState(i)
		t.Logf("%-24s covered=%v own=%d/%d", x.Name, st.covered, st.own, st.usual)
		for j, l := range x.Lines {
			if !l.Off && !e.tg.covered[i][j] {
				t.Logf("      would add %s", l.Line)
			}
		}
		if !st.covered {
			e.setToggle(i, true)
		}
	}
	if got := e.current(); !slices.Equal(got[:len(e.loaded)], e.loaded) || len(got) != len(e.loaded)+1 {
		t.Error("the list's own lines changed")
	}
	if p := e.problems(); len(p) > 0 {
		t.Error(p)
	}
}
