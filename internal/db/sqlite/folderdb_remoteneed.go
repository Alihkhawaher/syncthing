// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package sqlite

import (
	"database/sql"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/syncthing/syncthing/internal/db"
	"github.com/syncthing/syncthing/internal/itererr"
	"github.com/syncthing/syncthing/internal/slogutil"
	"github.com/syncthing/syncthing/lib/protocol"
)

// Fork (FORK.md section 5): what each remote device needs, kept current in
// remote_need (sql/schema/folder/45-remote-need.sql) so that CountNeed and
// the remote need list for another device read it instead of scanning every
// file of the folder.
//
// Remote device D needs file N when N's global version G is valid and
// either G is not deleted and D has no entry for N with G's exact version,
// or G is deleted and D has a valid, not-deleted entry for N. That depends
// only on N's own entries, so recalcGlobalForFile sets N's rows from the
// entries it has just read; triggers cover deletes made without a
// recalculation (garbage collection).
//
// The rows are written in the same transaction as the files they describe,
// so they survive a crash. Every write transaction also stores a fingerprint
// of the files and devices tables (remoteNeedStateKey); at open the rows are
// rebuilt only if the fingerprint no longer matches, i.e. something that
// does not maintain them (stock Syncthing) changed the database.

const remoteNeedStateKey = "fork/remoteNeedState"

// remoteNeedSchema is created after migrations, at every open: it uses
// files.name_idx, which older schemas only get from a migration.
var remoteNeedSchema = []string{
	// A global entry that goes away without a recalculation (garbage
	// collection of old deletes) takes its need rows with it; when the file
	// is recalculated afterwards, the rows are set again.
	`CREATE TRIGGER IF NOT EXISTS remote_need_global_delete AFTER DELETE ON files
	WHEN OLD.local_flags & {{.FlagLocalGlobal}} != 0
	BEGIN
		DELETE FROM remote_need WHERE name_idx = OLD.name_idx;
	END`,
	// A remote device's own entry that goes away without a recalculation
	// (garbage collection, an index reset) can change whether that device
	// needs the file: decide that one (device, file) pair again from the
	// global entry, with the same definition as rebuildRemoteNeedForDevice.
	// Skipped while the device itself is being removed (its rows go with it)
	// and for this device.
	`CREATE TRIGGER IF NOT EXISTS remote_need_device_entry_delete AFTER DELETE ON files
	WHEN OLD.local_flags & {{.FlagLocalGlobal}} = 0
		AND EXISTS (SELECT 1 FROM devices WHERE idx = OLD.device_idx AND device_id != '{{.LocalDeviceIDString}}')
	BEGIN
		DELETE FROM remote_need WHERE device_idx = OLD.device_idx AND name_idx = OLD.name_idx;
		INSERT INTO remote_need (device_idx, name_idx, type, size, deleted)
			SELECT OLD.device_idx, g.name_idx, g.type, g.size, g.deleted FROM files g
			WHERE g.name_idx = OLD.name_idx AND g.local_flags & {{.FlagLocalGlobal}} != 0
				AND g.local_flags & {{.LocalInvalidFlags}} = 0
				AND (
					(NOT g.deleted AND NOT EXISTS (
						SELECT 1 FROM files f
						WHERE f.name_idx = g.name_idx AND f.version_idx = g.version_idx AND f.device_idx = OLD.device_idx))
					OR
					(g.deleted AND EXISTS (
						SELECT 1 FROM files f
						WHERE f.name_idx = g.name_idx AND f.device_idx = OLD.device_idx AND NOT f.deleted
							AND f.local_flags & {{.LocalInvalidFlags}} = 0))
				);
	END`,
	// The files this device needs, found without reading every entry: the
	// puller lists them before every pull (neededGlobalFilesLocal). Only
	// entries with the Needed bit are in it, so it stays tiny in sync.
	`CREATE INDEX IF NOT EXISTS files_needed ON files (name_idx) WHERE local_flags & {{.FlagLocalNeeded}} != 0`,
}

type remoteNeedRow struct {
	DeviceIdx int64 `db:"device_idx"`
	Type      protocol.FileInfoType
	Size      int64
	Deleted   bool
}

// remoteNeeds decides, from all entries of one file (es) and its global entry
// g, which remote devices need it. devices are the remote device indexes.
func remoteNeeds(es []fileRow, g fileRow, devices []int64) map[int64]bool {
	need := make(map[int64]bool, len(devices))
	if g.IsInvalid() {
		return need
	}
	for _, d := range devices {
		if !g.Deleted {
			has := false
			for _, e := range es {
				if e.DeviceIdx == d && e.VersionIdx == g.VersionIdx {
					has = true
					break
				}
			}
			need[d] = !has
		} else {
			for _, e := range es {
				if e.DeviceIdx == d && !e.Deleted && !e.IsInvalid() {
					need[d] = true
					break
				}
			}
		}
	}
	return need
}

// remoteDeviceIdxsLocked lists the folder's remote devices, once per
// transaction.
func (s *folderDB) remoteDeviceIdxsLocked(txp *txPreparedStmts) ([]int64, error) {
	if txp.remoteDevicesLoaded {
		return txp.remoteDevices, nil
	}
	var idxs []int64
	if err := txp.Select(&idxs, `SELECT idx FROM devices WHERE idx != ? ORDER BY idx`, s.localDeviceIdx); err != nil {
		return nil, wrap(err)
	}
	txp.remoteDevices, txp.remoteDevicesLoaded = idxs, true
	return idxs, nil
}

// setRemoteNeedLocked brings the remote_need rows of one file (nameIdx) in
// line with its entries es and global entry g.
func (s *folderDB) setRemoteNeedLocked(txp *txPreparedStmts, nameIdx int64, es []fileRow, g fileRow) error {
	//nolint:sqlclosecheck
	cur, err := txp.Preparex(`SELECT device_idx, type, size, deleted FROM remote_need WHERE name_idx = ?`)
	if err != nil {
		return wrap(err)
	}
	var rows []remoteNeedRow
	if err := cur.Select(&rows, nameIdx); err != nil {
		return wrap(err)
	}
	have := make(map[int64]remoteNeedRow, len(rows))
	for _, r := range rows {
		have[r.DeviceIdx] = r
	}

	devices, err := s.remoteDeviceIdxsLocked(txp)
	if err != nil {
		return err
	}
	want := remoteNeeds(es, g, devices)

	//nolint:sqlclosecheck
	ins, err := txp.Preparex(`
		INSERT INTO remote_need (device_idx, name_idx, type, size, deleted) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET type = excluded.type, size = excluded.size, deleted = excluded.deleted
	`)
	if err != nil {
		return wrap(err)
	}
	//nolint:sqlclosecheck
	del, err := txp.Preparex(`DELETE FROM remote_need WHERE device_idx = ? AND name_idx = ?`)
	if err != nil {
		return wrap(err)
	}
	for d, needs := range want {
		r, ok := have[d]
		switch {
		case needs && (!ok || r.Type != g.Type || r.Size != g.Size || r.Deleted != g.Deleted):
			if _, err := ins.Exec(d, nameIdx, g.Type, g.Size, g.Deleted); err != nil {
				return wrap(err)
			}
		case !needs && ok:
			if _, err := del.Exec(d, nameIdx); err != nil {
				return wrap(err)
			}
		}
		delete(have, d)
	}
	for d := range have { // a device that is gone
		if _, err := del.Exec(d, nameIdx); err != nil {
			return wrap(err)
		}
	}
	return nil
}

// dropRemoteNeedForNameLocked removes the rows of a file that has no
// entries any more.
func (s *folderDB) dropRemoteNeedForNameLocked(txp *txPreparedStmts, name string) error {
	//nolint:sqlclosecheck
	stmt, err := txp.Preparex(`DELETE FROM remote_need WHERE name_idx = (SELECT idx FROM file_names WHERE name = ?)`)
	if err != nil {
		return wrap(err)
	}
	_, err = stmt.Exec(name)
	return wrap(err)
}

// rebuildRemoteNeedForDeviceLocked sets a device's rows from scratch with
// one query over the folder (the original definition, inserted instead of
// counted).
func (s *folderDB) rebuildRemoteNeedForDeviceLocked(txp *txPreparedStmts, deviceIdx int64) error {
	if _, err := txp.Exec(`DELETE FROM remote_need WHERE device_idx = ?`, deviceIdx); err != nil {
		return wrap(err)
	}
	_, err := txp.Exec(s.expandTemplateVars(`
		INSERT INTO remote_need (device_idx, name_idx, type, size, deleted)
		SELECT ?1, g.name_idx, g.type, g.size, g.deleted FROM files g
		WHERE g.local_flags & {{.FlagLocalGlobal}} != 0 AND NOT g.deleted AND g.local_flags & {{.LocalInvalidFlags}} = 0 AND NOT EXISTS (
			SELECT 1 FROM files f
			WHERE f.name_idx = g.name_idx AND f.version_idx = g.version_idx AND f.device_idx = ?1
		)
		UNION ALL
		SELECT ?1, g.name_idx, g.type, g.size, g.deleted FROM files g
		WHERE g.local_flags & {{.FlagLocalGlobal}} != 0 AND g.deleted AND g.local_flags & {{.LocalInvalidFlags}} = 0 AND EXISTS (
			SELECT 1 FROM files f
			WHERE f.name_idx = g.name_idx AND f.device_idx = ?1 AND NOT f.deleted AND f.local_flags & {{.LocalInvalidFlags}} = 0
		)
	`), deviceIdx)
	return wrap(err)
}

// rebuildRemoteNeedLocked sets every remote device's rows from scratch.
func (s *folderDB) rebuildRemoteNeedLocked(txp *txPreparedStmts) error {
	if _, err := txp.Exec(`DELETE FROM remote_need`); err != nil {
		return wrap(err)
	}
	if _, err := txp.Exec(`DELETE FROM remote_need_counts`); err != nil {
		return wrap(err)
	}
	devices, err := s.remoteDeviceIdxsLocked(txp)
	if err != nil {
		return err
	}
	for _, d := range devices {
		if err := s.rebuildRemoteNeedForDeviceLocked(txp, d); err != nil {
			return err
		}
	}
	return nil
}

type queryerExecer interface {
	sqlx.Queryer
	sqlx.Execer
}

// remoteNeedFingerprint identifies the state of the files and devices
// tables, cheaply: the highest sequence (every insert raises it), the
// number of entries (from the trigger-kept counts) and the devices.
func remoteNeedFingerprint(q sqlx.Queryer) (string, error) {
	var fp struct {
		MaxSeq    int64 `db:"max_seq"`
		Files     int64 `db:"files"`
		MaxDevice int64 `db:"max_device"`
		Devices   int64 `db:"devices"`
	}
	if err := sqlx.Get(q, &fp, `
		SELECT (SELECT coalesce(max(sequence), 0) FROM files) AS max_seq,
			(SELECT coalesce(sum(count), 0) FROM counts) AS files,
			(SELECT coalesce(max(idx), 0) FROM devices) AS max_device,
			(SELECT count(*) FROM devices) AS devices
	`); err != nil {
		return "", wrap(err)
	}
	return fmt.Sprintf("v1:%d:%d:%d:%d", fp.MaxSeq, fp.Files, fp.MaxDevice, fp.Devices), nil
}

// stampRemoteNeedLocked stores the fingerprint the rows now match, in the
// same transaction as the change (q is the transaction, or the database for
// a single statement change).
func stampRemoteNeedLocked(q queryerExecer) error {
	fp, err := remoteNeedFingerprint(q)
	if err != nil {
		return err
	}
	_, err = q.Exec(`INSERT OR REPLACE INTO kv (key, value) VALUES (?, ?)`, remoteNeedStateKey, []byte(fp))
	return wrap(err)
}

// openRemoteNeed is run when the folder database opens, after migrations:
// it creates the triggers and index, and rebuilds the rows only if the
// database was changed by something that does not keep them (the first
// start with this version, or stock Syncthing).
func (s *folderDB) openRemoteNeed() error {
	s.updateLock.Lock()
	defer s.updateLock.Unlock()

	for _, stmt := range remoteNeedSchema {
		if _, err := s.sql.Exec(s.expandTemplateVars(stmt)); err != nil {
			return wrap(err, strings.SplitN(stmt, "\n", 2)[0])
		}
	}

	var stored []byte
	_ = s.sql.Get(&stored, `SELECT value FROM kv WHERE key = ?`, remoteNeedStateKey)
	cur, err := remoteNeedFingerprint(s.sql)
	if err != nil {
		return err
	}
	if string(stored) == cur {
		return nil
	}

	t0 := time.Now()
	tx, err := s.sql.Beginx()
	if err != nil {
		return wrap(err)
	}
	defer tx.Rollback() //nolint:errcheck
	txp := &txPreparedStmts{Tx: tx}
	if err := s.rebuildRemoteNeedLocked(txp); err != nil {
		return err
	}
	if err := stampRemoteNeedLocked(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return wrap(err)
	}
	slog.Info("Built remote device need totals", slogutil.FilePath(s.baseName), slog.Duration("took", time.Since(t0)))
	return nil
}

// newRemoteDeviceIdxLocked adds a remote device and builds its rows, in one
// transaction.
func (s *folderDB) newRemoteDeviceIdxLocked(devStr string) (int64, error) {
	tx, err := s.sql.Beginx()
	if err != nil {
		return 0, wrap(err)
	}
	defer tx.Rollback() //nolint:errcheck
	txp := &txPreparedStmts{Tx: tx}
	var idx int64
	if err := tx.Get(&idx, `
		INSERT INTO devices(device_id) VALUES (?)
		ON CONFLICT(device_id) DO UPDATE SET device_id = excluded.device_id
		RETURNING idx
	`, devStr); err != nil {
		return 0, wrap(err)
	}
	if err := s.rebuildRemoteNeedForDeviceLocked(txp, idx); err != nil {
		return 0, err
	}
	if err := stampRemoteNeedLocked(tx); err != nil {
		return 0, err
	}
	return idx, wrap(tx.Commit())
}

// remoteDeviceIdx is the device's index in this folder database, or false
// if the folder has never seen it.
func (s *folderDB) remoteDeviceIdx(device protocol.DeviceID) (int64, bool, error) {
	var idx int64
	err := s.stmt(`SELECT idx FROM devices WHERE device_id = ?`).Get(&idx, device.String())
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, wrap(err)
	}
	return idx, true, nil
}

// needSizeRemote reads the device's totals. A device the folder has never
// seen has no entries, so it needs every valid, not-deleted global file:
// the global totals without the deleted ones.
func (s *folderDB) needSizeRemote(device protocol.DeviceID) (db.Counts, error) {
	idx, ok, err := s.remoteDeviceIdx(device)
	if err != nil {
		return db.Counts{}, err
	}
	if !ok {
		c, err := s.CountGlobal()
		c.Deleted = 0
		return c, err
	}
	var res []countsRow
	if err := s.stmt(`
		SELECT type, count, size, 0 AS local_flags, deleted FROM remote_need_counts
		WHERE device_idx = ? AND count != 0
	`).Select(&res, idx); err != nil {
		return db.Counts{}, wrap(err)
	}
	return summarizeCounts(res), nil
}

// neededGlobalFilesRemote lists the files the device needs, from its rows
// (a device never seen: the original query, which lists every global file).
func (s *folderDB) neededGlobalFilesRemote(device protocol.DeviceID, selectOpts string, limit, offset int) (iter.Seq[protocol.FileInfo], func() error) {
	idx, ok, err := s.remoteDeviceIdx(device)
	if err != nil {
		return func(func(protocol.FileInfo) bool) {}, func() error { return err }
	}
	if !ok {
		return s.neededGlobalFilesRemoteFull(device, selectOpts, limit, offset)
	}
	// The device's rows are found first, then joined and sorted (see
	// neededGlobalFilesLocal for why).
	it, errFn := iterStructs[indirectFI](s.stmt(`
		WITH g AS MATERIALIZED (
			SELECT f.sequence, f.name_idx, f.size, f.modified, f.blocklist_hash FROM remote_need r
			INNER JOIN files f ON f.name_idx = r.name_idx AND f.local_flags & {{.FlagLocalGlobal}} != 0
			WHERE r.device_idx = ?
		)
		SELECT fi.fiprotobuf, bl.blprotobuf, n.name, g.size, g.modified FROM g
		INNER JOIN fileinfos fi ON fi.sequence = g.sequence
		LEFT JOIN blocklists bl ON bl.blocklist_hash = g.blocklist_hash
		INNER JOIN file_names n ON g.name_idx = n.idx
	`+selectOpts).Queryx(idx, limit, offset))
	return itererr.Map(it, errFn, indirectFI.FileInfo)
}
