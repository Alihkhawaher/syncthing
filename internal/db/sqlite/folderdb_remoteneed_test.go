// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package sqlite

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/syncthing/syncthing/internal/itererr"
	"github.com/syncthing/syncthing/lib/protocol"
)

// Fork (FORK.md section 5): the running remote need must equal the original
// full queries after every step of long random sequences of changes.

func remoteNeedTestDevice(n byte) protocol.DeviceID {
	var id protocol.DeviceID
	id[0], id[31] = n, n
	return id
}

// checkRemoteNeed compares the running totals and list with the full
// queries, for every device given.
func checkRemoteNeed(t *testing.T, fdb *folderDB, devices []protocol.DeviceID, step string) {
	t.Helper()
	for _, d := range devices {
		fast, err := fdb.needSizeRemote(d)
		if err != nil {
			t.Fatalf("%s: needSizeRemote: %v", step, err)
		}
		full, err := fdb.needSizeRemoteFull(d)
		if err != nil {
			t.Fatalf("%s: needSizeRemoteFull: %v", step, err)
		}
		if fast != full {
			t.Fatalf("%s: device %s counts differ:\nrunning %+v\nfull    %+v", step, d.Short(), fast, full)
		}
		list := func(fn func(protocol.DeviceID, string, int, int) (func(func(protocol.FileInfo) bool), func() error)) []string {
			fis, err := itererr.Collect(fn(d, " LIMIT ? OFFSET ?", -1, 0))
			if err != nil {
				t.Fatalf("%s: list: %v", step, err)
			}
			var out []string
			for _, f := range fis {
				out = append(out, fmt.Sprintf("%s %v %v %d", f.Name, f.Version, f.IsDeleted(), f.Size))
			}
			slices.Sort(out)
			return out
		}
		fastList := list(func(d protocol.DeviceID, o string, l, off int) (func(func(protocol.FileInfo) bool), func() error) {
			it, e := fdb.neededGlobalFilesRemote(d, o, l, off)
			return it, e
		})
		fullList := list(func(d protocol.DeviceID, o string, l, off int) (func(func(protocol.FileInfo) bool), func() error) {
			it, e := fdb.neededGlobalFilesRemoteFull(d, o, l, off)
			return it, e
		})
		if !slices.Equal(fastList, fullList) {
			t.Fatalf("%s: device %s lists differ:\nrunning %v\nfull    %v", step, d.Short(), fastList, fullList)
		}

		// Ordered pages, as the GUI asks for them: same files in the same
		// order on every page.
		for off := 0; off < len(fullList)+4; off += 4 {
			page := func(fn func(protocol.DeviceID, string, int, int) (func(func(protocol.FileInfo) bool), func() error)) []string {
				fis, err := itererr.Collect(fn(d, " ORDER BY n.name ASC LIMIT ? OFFSET ?", 4, off))
				if err != nil {
					t.Fatalf("%s: page: %v", step, err)
				}
				var out []string
				for _, f := range fis {
					out = append(out, f.Name)
				}
				return out
			}
			a := page(func(d protocol.DeviceID, o string, l, off int) (func(func(protocol.FileInfo) bool), func() error) {
				it, e := fdb.neededGlobalFilesRemote(d, o, l, off)
				return it, e
			})
			b := page(func(d protocol.DeviceID, o string, l, off int) (func(func(protocol.FileInfo) bool), func() error) {
				it, e := fdb.neededGlobalFilesRemoteFull(d, o, l, off)
				return it, e
			})
			if !slices.Equal(a, b) {
				t.Fatalf("%s: device %s page at %d differs:\nrunning %v\nfull    %v", step, d.Short(), off, a, b)
			}
		}
	}

	// This device's need list (rewritten to use the files_needed index)
	// against the original query.
	got, err := itererr.Collect(fdb.neededGlobalFilesLocal(" ORDER BY n.name ASC LIMIT ? OFFSET ?", -1, 0))
	if err != nil {
		t.Fatalf("%s: local need: %v", step, err)
	}
	var gotNames, wantNames []string
	for _, f := range got {
		gotNames = append(gotNames, filepath.ToSlash(f.Name)) // stored with /, returned native
	}
	if err := fdb.sql.Select(&wantNames, fdb.expandTemplateVars(`
		SELECT n.name FROM fileinfos fi
		INNER JOIN files g on fi.sequence = g.sequence
		LEFT JOIN blocklists bl ON bl.blocklist_hash = g.blocklist_hash
		INNER JOIN file_names n ON g.name_idx = n.idx
		WHERE g.local_flags & {{.FlagLocalIgnored}} = 0 AND g.local_flags & {{.FlagLocalNeeded}} != 0
		ORDER BY n.name ASC
	`)); err != nil {
		t.Fatalf("%s: original local need: %v", step, err)
	}
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("%s: local need list differs:\nnew      %v\noriginal %v", step, gotNames, wantNames)
	}
}

func TestRemoteNeedMatchesFullQueries(t *testing.T) {
	for seed := int64(1); seed <= 6; seed++ {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) { remoteNeedRandomRun(t, seed, 400) })
	}
}

func remoteNeedRandomRun(t *testing.T, seed int64, steps int) {
	rnd := rand.New(rand.NewSource(seed))
	dir := t.TempDir()
	sdb, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { sdb.Close() }()
	const folder = "f"
	fdb, err := sdb.getFolderDB(folder, true)
	if err != nil {
		t.Fatal(err)
	}
	fdb.deleteRetention = time.Nanosecond // let garbage collection take any old delete

	remotes := []protocol.DeviceID{remoteNeedTestDevice(1), remoteNeedTestDevice(2), remoteNeedTestDevice(3)}
	unseen := remoteNeedTestDevice(9) // never announces anything: falls back to the full query
	all := append([]protocol.DeviceID{protocol.LocalDeviceID}, remotes...)
	checkDevs := append(slices.Clone(remotes), unseen)

	names := make([]string, 25)
	for i := range names {
		names[i] = fmt.Sprintf("dir%d/file%d", i%4, i)
	}
	seqs := map[protocol.DeviceID]int64{}
	// The latest version each device announced per name, to build on.
	vers := map[protocol.DeviceID]map[string]protocol.Vector{}
	for _, d := range all {
		vers[d] = map[string]protocol.Vector{}
	}
	// The newest version anyone announced per name, so devices can copy it
	// (equal versions are what makes a device "have" the global).
	latest := map[string]protocol.Vector{}

	for step := 0; step < steps; step++ {
		var desc string
		switch op := rnd.Intn(100); {
		case op < 70: // announce a batch of entries
			d := all[rnd.Intn(len(all))]
			var fs []protocol.FileInfo
			used := map[string]bool{}
			for range 1 + rnd.Intn(6) {
				name := names[rnd.Intn(len(names))]
				if used[name] {
					continue
				}
				used[name] = true
				f := genFile(name, rnd.Intn(3), 0)
				switch rnd.Intn(4) {
				case 0, 1: // a new change of its own
					f.Version = vers[d][name].Update(protocol.ShortID(1 + slices.Index(all, d)))
				case 2: // take the newest version anyone has (now in sync)
					f.Version = latest[name]
					if len(f.Version.Counters) == 0 {
						f.Version = f.Version.Update(7)
					}
				default: // a concurrent change (a conflict)
					f.Version = protocol.Vector{}.Update(protocol.ShortID(50 + rnd.Intn(5)))
				}
				if rnd.Intn(5) == 0 {
					f.Deleted, f.Blocks, f.Size = true, nil, 0
				}
				if rnd.Intn(6) == 0 {
					f.Type = protocol.FileInfoTypeDirectory
					f.Blocks, f.Size = nil, 128
				}
				if rnd.Intn(8) == 0 {
					if d == protocol.LocalDeviceID {
						f.LocalFlags = protocol.FlagLocalIgnored
					} else {
						f.LocalFlags = protocol.FlagLocalRemoteInvalid
					}
				}
				if d != protocol.LocalDeviceID {
					seqs[d]++
					f.Sequence = seqs[d]
				}
				vers[d][name] = f.Version
				if latest[name].Compare(f.Version) == protocol.Lesser || len(latest[name].Counters) == 0 {
					latest[name] = f.Version
				}
				fs = append(fs, f)
			}
			if len(fs) == 0 {
				continue
			}
			desc = fmt.Sprintf("update %s x%d", d.Short(), len(fs))
			if err := sdb.Update(folder, d, fs); err != nil {
				t.Fatalf("step %d %s: %v", step, desc, err)
			}
		case op < 78: // drop named entries
			d := all[rnd.Intn(len(all))]
			ns := []string{names[rnd.Intn(len(names))], names[rnd.Intn(len(names))]}
			desc = fmt.Sprintf("drop named %s %v", d.Short(), ns)
			if err := sdb.DropFilesNamed(folder, d, ns); err != nil {
				t.Fatalf("step %d %s: %v", step, desc, err)
			}
		case op < 83: // index reset for one device
			d := all[rnd.Intn(len(all))]
			desc = "drop all " + d.Short().String()
			if err := sdb.DropAllFiles(folder, d); err != nil {
				t.Fatalf("step %d %s: %v", step, desc, err)
			}
		case op < 86: // a device removed
			d := remotes[rnd.Intn(len(remotes))]
			desc = "drop device " + d.Short().String()
			if err := sdb.DropDevice(d); err != nil {
				t.Fatalf("step %d %s: %v", step, desc, err)
			}
			seqs[d] = 0
		case op < 91: // garbage collection of old deletes
			desc = "gc"
			fdb.updateLock.Lock()
			err := garbageCollectOldDeletedLocked(context.Background(), fdb)
			fdb.updateLock.Unlock()
			if err != nil {
				t.Fatalf("step %d %s: %v", step, desc, err)
			}
		case op < 96: // clean close and open: rows reused
			desc = "reopen"
			if err := sdb.Close(); err != nil {
				t.Fatal(err)
			}
			if sdb, err = Open(dir); err != nil {
				t.Fatal(err)
			}
			if fdb, err = sdb.getFolderDB(folder, true); err != nil {
				t.Fatal(err)
			}
			fdb.deleteRetention = time.Nanosecond
		default: // rows that cannot be trusted (crash, stock Syncthing): rebuilt at open
			// What stock Syncthing would leave: rows it did not keep, and a
			// fingerprint that no longer matches. The next open must rebuild.
			desc = "reopen after another program changed the database"
			if _, err := fdb.sql.Exec(`DELETE FROM remote_need WHERE name_idx IN (SELECT name_idx FROM remote_need LIMIT 3)`); err != nil {
				t.Fatal(err)
			}
			if _, err := fdb.sql.Exec(`UPDATE kv SET value = ? WHERE key = ?`, []byte("stock"), remoteNeedStateKey); err != nil {
				t.Fatal(err)
			}
			if err := sdb.Close(); err != nil {
				t.Fatal(err)
			}
			if sdb, err = Open(dir); err != nil {
				t.Fatal(err)
			}
			if fdb, err = sdb.getFolderDB(folder, true); err != nil {
				t.Fatal(err)
			}
			fdb.deleteRetention = time.Nanosecond
		}
		checkRemoteNeed(t, fdb, checkDevs, fmt.Sprintf("seed %d step %d (%s)", seed, step, desc))
	}
}

// On a copy of a real folder database (never the live one: opening it
// rebuilds the rows): STREMOTENEED_REALDB=<copy of folder.*.db> go test
// -run RemoteNeedRealDB -v . Compares the running totals with the full
// count for every remote device and reports the time of each.
func TestRemoteNeedRealDB(t *testing.T) {
	path := os.Getenv("STREMOTENEED_REALDB")
	if path == "" {
		t.Skip("STREMOTENEED_REALDB not set")
	}
	t0 := time.Now()
	fdb, err := openFolderDB("real", path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer fdb.Close()
	t.Logf("open, including the first build of the rows: %v", time.Since(t0))
	var ids []string
	if err := fdb.sql.Select(&ids, `SELECT device_id FROM devices WHERE idx != ?`, fdb.localDeviceIdx); err != nil {
		t.Fatal(err)
	}
	for _, s := range ids {
		d, err := protocol.DeviceIDFromString(s)
		if err != nil {
			t.Fatal(err)
		}
		t1 := time.Now()
		fast, err := fdb.needSizeRemote(d)
		if err != nil {
			t.Fatal(err)
		}
		tFast := time.Since(t1)
		t1 = time.Now()
		full, err := fdb.needSizeRemoteFull(d)
		if err != nil {
			t.Fatal(err)
		}
		tFull := time.Since(t1)
		t.Logf("device %s: running %v in %v; full recount %v in %v", d.Short(), fast, tFast, full, tFull)
		if fast != full {
			t.Errorf("device %s differs", d.Short())
		}
	}
}
