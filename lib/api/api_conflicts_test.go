// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package api

import (
	"testing"
	"time"

	"github.com/syncthing/syncthing/lib/config"
)

func TestParseConflictName(t *testing.T) {
	cases := []struct {
		in, orig, dev string
		at          string
		ok          bool
	}{
		{"notes.sync-conflict-20261130-150405-ABCDEF1.txt", "notes.txt", "ABCDEF1", "2026-11-30 15:04:05", true},
		{"a/b/c.sync-conflict-20261130-150405-ABCDEF1.tar.gz", "a/b/c.tar.gz", "ABCDEF1", "2026-11-30 15:04:05", true},
		{"dir/Makefile.sync-conflict-20250101-000000-7QFVQGI", "dir/Makefile", "7QFVQGI", "2025-01-01 00:00:00", true},
		{".git/index.sync-conflict-20261125-162536-7QFVQGI", ".git/index", "7QFVQGI", "2026-11-25 16:25:36", true},
		// A conflict of a conflict: the outer one is split off.
		{"x.sync-conflict-20260101-000000-AAAAAAA.sync-conflict-20260102-000000-BBBBBBB.md", "x.sync-conflict-20260101-000000-AAAAAAA.md", "BBBBBBB", "2026-01-02 00:00:00", true},
		{"notes.txt", "", "", "", false},
		{"notes.sync-conflict-2026-ABCDEF1.txt", "", "", "", false},
		{"sync-conflict-dir/file.txt", "", "", "", false},
	}
	for _, c := range cases {
		orig, at, dev, ok := parseConflictName(c.in)
		if ok != c.ok || orig != c.orig || dev != c.dev {
			t.Errorf("%q: got (%q, %q, %v), want (%q, %q, %v)", c.in, orig, dev, ok, c.orig, c.dev, c.ok)
			continue
		}
		if ok && at.Format(time.DateTime) != c.at {
			t.Errorf("%q: time %s, want %s", c.in, at.Format(time.DateTime), c.at)
		}
	}
}

func TestFolderAbsRejectsEscapes(t *testing.T) {
	fcfg := config.FolderConfiguration{ID: "f", Path: t.TempDir(), FilesystemType: config.FilesystemTypeBasic}
	for _, bad := range []string{"", ".", "..", "../x", "a/../../x", "/abs", `C:\x`, "C:x"} {
		if _, err := folderAbs(fcfg, bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, good := range []string{"a.txt", "a/b.txt", "a/./b.txt", "a/b/../c.txt"} {
		if _, err := folderAbs(fcfg, good); err != nil {
			t.Errorf("%q rejected: %v", good, err)
		}
	}
}

func TestSafeNamePart(t *testing.T) {
	if got := safeNamePart(`OFFICE-PC: "home"/x`); got != "OFFICE-PC- -home--x" {
		t.Errorf("got %q", got)
	}
}
