// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package model

import (
	"slices"
	"testing"

	"github.com/syncthing/syncthing/lib/protocol"
)

func TestConflictFilesFollowsChanges(t *testing.T) {
	w, fcfg := newDefaultCfgWrapper(t)
	m := setupModel(t, w)
	defer cleanupModel(m)
	folder := fcfg.ID

	file := func(name string) protocol.FileInfo {
		return protocol.FileInfo{Name: name, Size: 10, Version: protocol.Vector{}.Update(myID.Short())}
	}
	names := func() []string {
		t.Helper()
		fms, err := m.ConflictFiles(folder)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, fm := range fms {
			out = append(out, fm.Name)
		}
		return out
	}
	const c1 = "a.sync-conflict-20261130-150405-AAAAAAA.txt"
	const c2 = "dir/b.sync-conflict-20261130-150406-BBBBBBB.md"

	must(t, m.sdb.Update(folder, protocol.LocalDeviceID, []protocol.FileInfo{file("a.txt"), file(c1)}))
	if got := names(); !slices.Equal(got, []string{c1}) {
		t.Fatalf("first read: %v", got)
	}

	// Added after the first read: found by the incremental catch-up.
	must(t, m.sdb.Update(folder, protocol.LocalDeviceID, []protocol.FileInfo{file("c.txt"), file(c2)}))
	if got := names(); !slices.Equal(got, []string{c1, c2}) {
		t.Fatalf("after adding: %v", got)
	}

	// Deleted: dropped.
	gone := file(c1)
	gone.Version = gone.Version.Update(myID.Short())
	gone.SetDeleted(myID.Short())
	must(t, m.sdb.Update(folder, protocol.LocalDeviceID, []protocol.FileInfo{gone}))
	if got := names(); !slices.Equal(got, []string{c2}) {
		t.Fatalf("after deleting: %v", got)
	}

	// Nothing changed: same answer.
	if got := names(); !slices.Equal(got, []string{c2}) {
		t.Fatalf("unchanged: %v", got)
	}
}
