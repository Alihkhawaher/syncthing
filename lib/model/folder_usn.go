// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at http://mozilla.org/MPL/2.0/.

package model

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/syncthing/syncthing/internal/slogutil"
	"github.com/syncthing/syncthing/lib/fs"
)

// NTFS change journal support (STUSNJOURNAL=1, Windows only).
//
// After each successful scan the folder stores how far into the volume's
// change journal it has seen ("<journal id>:<usn>|<ignore hash>"). At the
// next start, instead of walking the whole folder, it asks the journal which
// paths changed since then and scans only those. It walks everything as
// before when the journal cannot answer: first start, journal recreated or
// overwritten past our position, ignore patterns changed, a change at the
// folder root, or very many changes.

func (f *folder) usnKVKey() string { return "usnjournal/" + f.folderID }

// scanTimerFiredUSN is scanTimerFired's scan when the journal is enabled.
func (f *folder) scanTimerFiredUSN(ctx context.Context) error {
	// Taken before scanning: changes made during the scan come after it and
	// are replayed next time.
	cursor, curErr := fs.USNCursor(f.mtimefs.URI())

	initial := false
	select {
	case <-f.initialScanFinished:
	default:
		initial = true
	}

	var err error
	used := false
	if initial && curErr == nil {
		used, err = f.usnCatchUp(ctx)
	}
	if !used {
		err = f.scanSubdirs(ctx, nil)
	}
	if err == nil && curErr == nil {
		f.saveUSNCursor(cursor)
	}
	return err
}

// usnCatchUp scans only what the journal says changed since the stored
// position. used=false means the caller must scan everything.
func (f *folder) usnCatchUp(ctx context.Context) (used bool, err error) {
	saved, err := f.db.GetKV(f.usnKVKey())
	if err != nil || len(saved) == 0 {
		return false, nil
	}
	cursor, savedHash, _ := strings.Cut(string(saved), "|")

	hashBefore := f.ignores.Hash()
	if err := f.getHealthErrorAndLoadIgnores(); err != nil {
		return false, nil // the full scan reports it
	}
	if f.ignores.Hash() != savedHash {
		f.sl.InfoContext(ctx, "Ignore patterns changed since the last run; scanning the whole folder")
		return false, nil
	}

	t0 := time.Now()
	paths, ok, err := fs.USNChangedSince(f.mtimefs.URI(), cursor, f.ignores)
	if err != nil {
		f.sl.InfoContext(ctx, "Change journal unreadable; scanning the whole folder", slogutil.Error(err))
		return false, nil
	}
	if !ok {
		f.sl.InfoContext(ctx, "Change journal cannot cover the time since the last run; scanning the whole folder")
		return false, nil
	}
	f.sl.InfoContext(ctx, "Initial scan from the change journal", slog.Int("changedPaths", len(paths)), slog.Duration("journalRead", time.Since(t0)))

	if len(paths) > 0 {
		err = f.scanSubdirs(ctx, paths)
	}
	if f.ignores.Hash() != hashBefore {
		f.ignoresUpdated()
		f.SchedulePull()
	}
	return true, err
}

func (f *folder) saveUSNCursor(cursor string) {
	if err := f.db.PutKV(f.usnKVKey(), []byte(cursor+"|"+f.ignores.Hash())); err != nil {
		f.sl.Debug("Failed to store change journal position", slogutil.Error(err))
	}
}

// saveUSNSafeCursor stores the live watcher's position from a little before
// scanStart. Every journal change the watcher read by then has passed the
// watch aggregator's delays and was part of this or an earlier scan.
func (f *folder) saveUSNSafeCursor(scanStart time.Time) {
	if !fs.USNEnabled() {
		return
	}
	margin := 2*time.Minute + time.Duration(6*f.FSWatcherDelayS*float64(time.Second))
	if cursor, ok := fs.USNSafeCursor(f.mtimefs.URI(), scanStart.Add(-margin)); ok {
		f.saveUSNCursor(cursor)
	}
}
