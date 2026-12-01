-- Copyright (C) 2026 The Syncthing Authors.
--
-- This Source Code Form is subject to the terms of the Mozilla Public
-- License, v. 2.0. If a copy of the MPL was not distributed with this file,
-- You can obtain one at https://mozilla.org/MPL/2.0/.

-- Fork (FORK.md section 5): what each remote device needs, kept current so
-- that remote completion and the remote need list do not rescan the folder.
--
-- remote_need has one row per (remote device, file it needs), with the type,
-- size and deleted state of the file's global version. It is maintained by
-- recalcGlobalForFile (folderdb_remoteneed.go), which is run for every
-- changed file, and rebuilt in full when it cannot be trusted.
CREATE TABLE IF NOT EXISTS remote_need (
    device_idx INTEGER NOT NULL,
    name_idx INTEGER NOT NULL,
    type INTEGER NOT NULL,
    size INTEGER NOT NULL,
    deleted INTEGER NOT NULL, -- boolean
    PRIMARY KEY(device_idx, name_idx),
    FOREIGN KEY(device_idx) REFERENCES devices(idx) ON DELETE CASCADE
) STRICT, WITHOUT ROWID
;
CREATE INDEX IF NOT EXISTS remote_need_name_idx ON remote_need (name_idx)
;
-- Totals per device, shaped like counts so the same summary code reads them.
CREATE TABLE IF NOT EXISTS remote_need_counts (
    device_idx INTEGER NOT NULL,
    type INTEGER NOT NULL,
    deleted INTEGER NOT NULL, -- boolean
    count INTEGER NOT NULL,
    size INTEGER NOT NULL,
    PRIMARY KEY(device_idx, type, deleted),
    FOREIGN KEY(device_idx) REFERENCES devices(idx) ON DELETE CASCADE
) STRICT, WITHOUT ROWID
;
CREATE TRIGGER IF NOT EXISTS remote_need_counts_insert AFTER INSERT ON remote_need
BEGIN
    INSERT INTO remote_need_counts (device_idx, type, deleted, count, size)
        VALUES (NEW.device_idx, NEW.type, NEW.deleted, 1, NEW.size)
        ON CONFLICT DO UPDATE SET count = count + 1, size = size + NEW.size;
END
;
CREATE TRIGGER IF NOT EXISTS remote_need_counts_delete AFTER DELETE ON remote_need
BEGIN
    UPDATE remote_need_counts SET count = count - 1, size = size - OLD.size
        WHERE device_idx = OLD.device_idx AND type = OLD.type AND deleted = OLD.deleted;
END
;
CREATE TRIGGER IF NOT EXISTS remote_need_counts_update AFTER UPDATE ON remote_need
BEGIN
    INSERT INTO remote_need_counts (device_idx, type, deleted, count, size)
        VALUES (NEW.device_idx, NEW.type, NEW.deleted, 1, NEW.size)
        ON CONFLICT DO UPDATE SET count = count + 1, size = size + NEW.size;
    UPDATE remote_need_counts SET count = count - 1, size = size - OLD.size
        WHERE device_idx = OLD.device_idx AND type = OLD.type AND deleted = OLD.deleted;
END
;
-- The triggers on files and the files_needed index are created in Go after
-- migrations (folderdb_remoteneed.go, ensureRemoteNeedSchema): they use
-- files.name_idx, which older schemas only get from a migration.
