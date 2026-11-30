// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package api

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/syncthing/syncthing/lib/config"
	"golang.org/x/sys/windows"
)

func resolveFixture(t *testing.T) (config.FolderConfiguration, string, conflictEntry) {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "d"), 0o755)
	os.WriteFile(filepath.Join(root, "d", "a.txt"), []byte("current"), 0o644)
	os.WriteFile(filepath.Join(root, "d", "a.sync-conflict-20261130-150405-AAAAAAA.txt"), []byte("other"), 0o644)
	fcfg := config.FolderConfiguration{ID: "f", Path: root, FilesystemType: config.FilesystemTypeBasic}
	e := conflictEntry{
		Conflict: "d/a.sync-conflict-20261130-150405-AAAAAAA.txt", Original: "d/a.txt",
		DeviceName: "PC2", Time: time.Date(2026, 11, 30, 15, 4, 5, 0, time.Local), OriginalExists: true,
	}
	return fcfg, root, e
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

const stamp = "20261130-170000"

func TestResolveKeepOriginalSetsCopyAside(t *testing.T) {
	fcfg, root, e := resolveFixture(t)
	if _, err := (&service{}).resolveConflict(fcfg, e, "keep-original", stamp); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(root, "d", "a.txt")); got != "current" {
		t.Errorf("original: %q", got)
	}
	aside := filepath.Join(root, ".stversions", ".stconflicts", stamp, "d", "a.sync-conflict-20261130-150405-AAAAAAA.txt")
	if got := read(t, aside); got != "other" {
		t.Errorf("set-aside copy: %q", got)
	}
}

func TestResolveKeepConflictSwaps(t *testing.T) {
	fcfg, root, e := resolveFixture(t)
	if _, err := (&service{}).resolveConflict(fcfg, e, "keep-conflict", stamp); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(root, "d", "a.txt")); got != "other" {
		t.Errorf("now current: %q", got)
	}
	if got := read(t, filepath.Join(root, ".stversions", ".stconflicts", stamp, "d", "a.txt")); got != "current" {
		t.Errorf("previous current set aside: %q", got)
	}
}

// The copy is locked by another program: the swap must undo its first step.
func TestResolveKeepConflictRollsBack(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("share-mode locking is Windows behaviour")
	}
	fcfg, root, e := resolveFixture(t)
	p, _ := windows.UTF16PtrFromString(filepath.Join(root, "d", "a.sync-conflict-20261130-150405-AAAAAAA.txt"))
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0) // no FILE_SHARE_DELETE: can't be moved
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if _, err := (&service{}).resolveConflict(fcfg, e, "keep-conflict", stamp); err == nil {
		t.Fatal("swap reported success with the copy locked")
	}
	if got := read(t, filepath.Join(root, "d", "a.txt")); got != "current" {
		t.Errorf("original not restored: %q", got)
	}
}

func TestResolveKeepBothNeverOverwrites(t *testing.T) {
	fcfg, root, e := resolveFixture(t)
	taken := filepath.Join(root, "d", "a (from PC2 2026-11-30 1504).txt")
	os.WriteFile(taken, []byte("someone else's"), 0o644)
	name, err := (&service{}).resolveConflict(fcfg, e, "keep-both", stamp)
	if err != nil {
		t.Fatal(err)
	}
	if name != "d/a (from PC2 2026-11-30 1504) 2.txt" {
		t.Errorf("kept as %q", name)
	}
	if got := read(t, taken); got != "someone else's" {
		t.Errorf("existing file overwritten: %q", got)
	}
}

func TestPreconditionsRefuseChangedFile(t *testing.T) {
	fcfg, root, e := resolveFixture(t)
	st, _ := os.Stat(filepath.Join(root, "d", "a.txt"))
	size, mod := st.Size(), st.ModTime()
	ok := conflictResolveItem{Conflict: e.Conflict, Action: "keep-conflict", OriginalSize: &size, OriginalModified: &mod}
	if err := checkPreconditions(fcfg, e, ok); err != nil {
		t.Fatalf("unchanged file refused: %v", err)
	}
	os.WriteFile(filepath.Join(root, "d", "a.txt"), []byte("pulled meanwhile"), 0o644)
	if err := checkPreconditions(fcfg, e, ok); err == nil {
		t.Fatal("changed file accepted")
	}
}
