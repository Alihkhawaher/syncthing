// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package model

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/syncthing/syncthing/internal/slogutil"
	"github.com/syncthing/syncthing/lib/fs"
	"github.com/syncthing/syncthing/lib/protocol"
)

// NTFS change journal support (STUSNJOURNAL=1, Windows only).
//
// The folder stores how far into the volume's change journal its index is
// known to be complete: "<journal id>:<usn>|<ignore hash>|<folder path>".
// At the next start, instead of walking the whole folder, it asks the
// journal which paths changed since then and scans only those. It walks
// everything as before whenever that is not certain: first start, journal
// recreated or overwritten past the position, ignore patterns changed,
// folder path changed, empty local index, a change at the folder root, very
// many changes, or a failed catch-up.
//
// The position is only ever written when everything before it is known to
// be scanned (review 2026-11-30):
//   - after a clean full scan (timer, or the start-up scan): the position
//     taken before it started, with the current ignore hash;
//   - when the watcher has been quiet: no journal change delivered for
//     usnQuietFor, the folder idle (this runs in the folder's own loop, so
//     never during a scan or pull) and not dirty. Every delivered change has
//     then passed the aggregator and been scanned. The stored ignore hash is
//     kept: only a full scan may record a new one, so stopping during the
//     full scan an ignore change triggers still means a full scan next time.
// usnDirty (scan errors, failed catch-up, watcher restart or error) blocks
// all saves until a clean full scan.

func (f *folder) usnKVKey() string { return "usnjournal/" + f.folderID }

func (f *folder) usnQuietFor() time.Duration {
	return 2*time.Minute + time.Duration(10*f.FSWatcherDelayS*float64(time.Second))
}

func (f *folder) hasScanErrors() bool {
	f.errorsMut.Lock()
	defer f.errorsMut.Unlock()
	return len(f.scanErrors) > 0
}

type usnStored struct{ cursor, hash, path string }

func parseUSNStored(v string) usnStored {
	parts := strings.SplitN(v, "|", 3)
	for len(parts) < 3 {
		parts = append(parts, "")
	}
	return usnStored{parts[0], parts[1], parts[2]}
}

func (f *folder) loadUSNStored() (usnStored, bool) {
	v, err := f.db.GetKV(f.usnKVKey())
	if err != nil || len(v) == 0 {
		return usnStored{}, false
	}
	return parseUSNStored(string(v)), true
}

func (f *folder) saveUSN(cursor, hash string) {
	v := cursor + "|" + hash + "|" + f.Path
	if err := f.db.PutKV(f.usnKVKey(), []byte(v)); err != nil {
		f.sl.Debug("Failed to store change journal position", slogutil.Error(err))
	}
}

// scanTimerFiredUSN is scanTimerFired's scan when the journal is enabled.
func (f *folder) scanTimerFiredUSN(ctx context.Context) error {
	// Taken before scanning: changes made during the scan come after it.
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
		if used && (err != nil || f.hasScanErrors()) {
			f.usnDirty.Store(true)
		}
	}
	if !used {
		err = f.scanSubdirs(ctx, nil)
		if err == nil && !f.hasScanErrors() {
			f.usnDirty.Store(false) // a clean full scan covers everything before it
		} else {
			f.usnDirty.Store(true)
		}
	}
	if err == nil && curErr == nil && !f.usnDirty.Load() {
		f.saveUSN(cursor, f.ignores.Hash())
	}
	return err
}

// usnCatchUp scans only what the journal says changed since the stored
// position. used=false means the caller must scan everything.
func (f *folder) usnCatchUp(ctx context.Context) (used bool, err error) {
	st, ok := f.loadUSNStored()
	if !ok {
		return false, nil
	}
	if !strings.EqualFold(st.path, f.Path) {
		f.sl.InfoContext(ctx, "Folder path changed since the stored journal position; scanning the whole folder")
		return false, nil
	}
	if seq, err := f.db.GetDeviceSequence(f.folderID, protocol.LocalDeviceID); err != nil || seq == 0 {
		return false, nil // empty index: nothing to catch up from
	}

	hashBefore := f.ignores.Hash()
	if err := f.getHealthErrorAndLoadIgnores(); err != nil {
		return false, nil // the full scan reports it
	}
	if f.ignores.Hash() != st.hash {
		f.sl.InfoContext(ctx, "Ignore patterns changed since the last run; scanning the whole folder")
		return false, nil
	}

	t0 := time.Now()
	paths, ok, err := fs.USNChangedSince(f.mtimefs.URI(), st.cursor, f.ignores)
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

// saveUSNQuietCursor stores the watcher's position when the watcher has been
// quiet long enough for every change it read to have been scanned.
func (f *folder) saveUSNQuietCursor() {
	if !fs.USNEnabled() || f.usnDirty.Load() {
		return
	}
	select {
	case <-f.initialScanFinished:
	default:
		return // not before this process has completed its first scan
	}
	if state, _, err := f.getState(); err != nil || state != FolderIdle {
		return
	}
	st, ok := f.loadUSNStored()
	if !ok || st.hash != f.ignores.Hash() {
		return // only a full scan may record new ignore patterns
	}
	if cursor, ok := fs.USNQuietCursor(f.mtimefs.URI(), f.usnQuietFor()); ok && cursor != st.cursor {
		f.saveUSN(cursor, st.hash)
	}
}
