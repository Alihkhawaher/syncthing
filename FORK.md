# This fork

Syncthing v2.2.0 with Windows changes and a native tray app, on `main`. Everything else is upstream.

## Layout

```
engine/      Syncthing itself: upstream's repository exactly as upstream lays it out (its own go.mod,
             build tool, README, licence, CI files), with the fork's engine changes listed below
tray/        Technlov Sync (the tray app), the setup program and the release script (its own Go module)
README.md    the fork's front page          CHANGELOG.md   what changed in each release
FORK.md      this file                      LICENSE        MPL-2.0, as upstream (engine/LICENSE)
```

Each PC's installed programs (`bin\`), settings and logs (`local\`) sit next to these, git-ignored.

## Taking a later Syncthing release

`main` follows the v2.2.0 release, not from upstream's development branch. Upstream's tree lives in
`engine/`, so a release is merged with git's subtree option, which maps upstream's paths into it:

```
git fetch upstream --tags
git merge -Xsubtree=engine v2.1.x
```

Then rebuild (`cd engine` and `go run build.go -no-upgrade build syncthing`) and re-run the tests.

1. NTFS change journal: no full folder walk at start-up, no watcher overflows.
2. Low I/O and memory priority, not just low CPU priority.
3. A conflicts API: list, compare and resolve conflict copies straight from the index.
4. **Technlov Sync** (`tray/`; "Syncthing Tray" up to v2.1.7-win.5): a light native tray app replacing SyncTrayzor. See
   [tray/README.md](tray/README.md).
5. Remote device completion kept as running totals, instead of recounting the whole folder after every
   change.

## 1. NTFS change journal (opt in: `STUSNJOURNAL=1`)

Upstream walks the whole folder at every start, and watches with ReadDirectoryChangesW (whose buffer
overflows into full rescans). With `STUSNJOURNAL=1`:

- **Live changes** come from the volume's NTFS change journal (USN journal), read every second. No
  buffer to overflow.
- **Start-up**: each folder stores how far into the journal it has seen, plus its ignore-pattern hash
  (key `usnjournal/<folder id>` in the database). At the next start it scans only the paths the journal
  says changed since then, instead of the whole folder.
- **Falls back to the normal full scan** when the journal can't answer: first run, journal recreated or
  overwritten past the stored position, ignore patterns changed, the folder path changed, an empty local
  index, a change at the folder root, more than 50,000 changed paths, a failed catch-up, or a non-NTFS
  volume. The periodic rescan (`rescanIntervalS`) still runs as a safety net.
- **No admin rights.** Uses `FSCTL_READ_UNPRIVILEGED_USN_JOURNAL` on a handle to the folder (Windows 10
  1709+). Those records carry no file names, so a record's file ID is turned into its path with
  `OpenFileById`. A deleted file whose path wasn't seen earlier is covered by rescanning its directory.
- Paths are matched against the folder's **real** location (`GetFinalPathNameByHandle` on the folder
  handle), so folders reached through a junction, `subst` drive or mount point work; a prefix must end at a
  path separator (`D:\Sync2` is not inside `D:\Sync`).
- **The stored position never runs ahead of what was scanned** (value: `<journal>:<usn>|<ignore hash>|<folder
  path>`). It is written only (a) after a clean full scan, as the position taken before it began, or (b)
  once a minute from the folder's own loop when the folder is idle and the watcher has handed on nothing for
  2 min + 10 x `fsWatcherDelayS`. A "dirty" flag (scan errors, a failed catch-up, a watcher restart or
  error) blocks both until a clean full scan. Only a full scan may record a new ignore hash. (Fable review,
  2026-11-30.)

The journal size matters: Windows' default (32 MB) can cover only hours on a busy drive. Enlarge it
(admin): `fsutil usn createjournal m=1073741824 a=134217728 D:`.

Code: `engine/lib/fs/usn_windows.go`, `engine/lib/fs/basicfs_watch_usn_windows.go`, `engine/lib/model/folder_usn.go`;
tests in `engine/lib/fs/usn_windows_test.go`.

## 2. Low I/O and memory priority (default with `setLowPriority`)

Upstream's `setLowPriority` only lowers the CPU priority class on Windows; disk and memory priority stay
normal, so scans and syncs can still make a PC stutter. This fork also sets I/O priority **low** and memory
(page) priority low. `STIOPRIORITY=verylow|low|normal` changes the I/O level.

Not `PROCESS_MODE_BACKGROUND_BEGIN`: its very-low I/O priority is throttled even on an idle disk (a
150k-file scan ran at 0.15 cores and 140 reads/s with the disk 98% idle).
Code: `engine/lib/osutil/lowprio_windows.go`.

## 3. Conflicts API

Conflict copies (`<name>.sync-conflict-<date>-<time>-<device>.<ext>`) are listed from the index with one
query, instead of walking the folder on disk the way SyncTrayzor's conflict resolver does:

| Endpoint | What it does |
|---|---|
| `GET /rest/db/conflicts[?folder=ID]` | Every conflict copy: original path, conflict time, which device's version lost (ID and name), size and modification time of both versions. |
| `GET /rest/db/conflicts/content?folder=ID&file=F` | The bytes of a conflict copy or its original (first 4 MiB), for comparing. Any other file is refused. |
| `POST /rest/db/conflicts/resolve` | `{"folder":ID,"items":[{"conflict":F,"action":A, "originalSize":…, "originalModified":…, "conflictSize":…}]}` with `keep-original` (the conflict copy is set aside), `keep-conflict` (the original is set aside and the copy takes its name) or `keep-both` (copy renamed `<name> (from <device> <date>)<ext>`). The optional sizes/time are what the caller showed: if the files changed since, the item fails. The touched paths are rescanned in the background. |

**Nothing is ever deleted.** "Set aside" moves the file into the folder's own
`.stversions\.stconflicts\<date-time>\<path>`: a rename on the same volume (atomic, no size limit), into a
folder Syncthing never syncs. Every move refuses to replace an existing file (`MoveFileEx` without
`MOVEFILE_REPLACE_EXISTING`). `keep-conflict` is a swap that puts the original back if its second step
fails. Only regular files are listed and touched. (Until 2026-11-30 this used the Recycle Bin, which
silently deletes files it can't hold, e.g. ones larger than the bin; Fable review.)
Code: `engine/lib/api/api_conflicts.go`, `engine/lib/osutil/movenoreplace_windows.go`, `engine/lib/model/model_conflicts.go`,
`engine/internal/db/sqlite/folderdb_local.go` (`AllLocalConflictFiles`).

## 4. Technlov Sync, the tray app

A native Windows tray app in Go (Gio, no embedded browser), in `tray/` with its own module. It runs
Syncthing, shows its state in the notification area, notifies about conflicts and errors, and resolves
conflicts with a side-by-side comparison. Details, settings and screenshots: [tray/README.md](tray/README.md).

## 5. Remote device completion as running totals (spec)

**Problem.** Syncthing shows how far each other device is ("OFFICE-PC 99.98%"), and recalculates it after
every index change (the folder summary). For this device that is cheap: the `counts` table is kept current
by triggers. For a remote device upstream v2 recounts from scratch: one SQL query over every global file,
checking that device's copy of each (`needSizeRemote`). On a 300,000-file folder that is 4 s of CPU, run
again after every batch of changes as often as the summary loop's 30% budget allows. A folder with steady
small changes (logs, databases, settings files) keeps Syncthing at about 10% of the PC while syncing, and
the GUI's remote "out of sync items" list (`neededGlobalFilesRemote`) runs the same scan. Measured
2026-12-01: CPU profile 70% `CountNeed` → `needSizeRemote`, 22% the puller.

The disk is not involved: the NTFS change journal already finds changed files, and devices already send
each other only changed index entries. The waste is the recount inside the local database.

**Fix.** Keep, per remote device, the set of files it needs, updated in the same transaction as the
change that alters it, and per-device totals of that set updated by triggers, the same way `counts` works
for this device. Completion and the remote need list then read the totals and the set instead of
scanning. No protocol change: devices running stock Syncthing are unaffected.

**Definition (unchanged from upstream).** Remote device D needs file N when N's global version G is
valid (no invalid local flags) and either
- G is not deleted and D has no entry for N with G's exact version (`version_idx`), or
- G is deleted and D has a valid, not-deleted entry for N.

It depends only on the entries of N itself, so it can be decided per file.

**Data** (`engine/internal/db/sqlite/sql/schema/folder/45-remote-need.sql`):
- `remote_need(device_idx, name_idx, type, size, deleted)`: one row per (remote device, file it needs),
  type/size/deleted of G. Primary key (device_idx, name_idx); deleted with the device (cascade).
- `remote_need_counts(device_idx, type, deleted, count, size)`: totals, kept by triggers on `remote_need`
  (insert, delete, update), shaped like `counts` so `summarizeCounts` reads it unchanged.
- Two triggers on `files`, for deletes made without a recalculation (garbage collection of old deletes,
  an index reset): a deleted global entry takes its file's rows with it; a deleted entry of a remote
  device re-decides that one (device, file) pair from the global entry. They and the `files_needed`
  index are created in Go after migrations (in `openRemoteNeed`), because they use
  `files.name_idx`, which older schemas only get from a migration.

**Every write path, and how it stays exact:**
- `Update` (local or remote index entries): each entry already goes through `recalcGlobalForFile(N)`,
  which now also sets N's `remote_need` row for every remote device from the entries it has just read.
- `DropFilesNamed`: same, per name; a name with no entries left loses its rows.
- `DropAllFiles(D)` (index reset): the delete triggers re-decide D's pairs; names whose global was D's
  are recalculated by `recalcGlobalForFolder` as before.
- `DropDevice(D)`: D's rows go with the device (cascade; the trigger skips a device being removed);
  recalculated names as above.
- New device (first time its index is seen): its rows are built with one full query, in the same
  transaction that adds it. A device the folder database has never seen has no entries, so it needs
  every valid, not-deleted global file: read from the existing `counts` totals, no scan.
- Garbage collection: the delete triggers, in one transaction with the fingerprint.

**Crash and stock-Syncthing safety.** The rows are written in the same transaction as the change, so a
crash or power cut cannot leave them behind. Every write transaction also stores a fingerprint of the
files and devices tables (highest sequence, number of entries from `counts`, highest device index,
number of devices: all cheap to read). At open the rows are rebuilt from scratch (one full query per
remote device: 12 s for 300,000 files) only if the fingerprint no longer matches: the first start with
this version, or after something that does not keep the rows (stock Syncthing) changed the database.

**Proof.** `TestRemoteNeedMatchesFullQueries` compares the totals, the need list (whole and in ordered
pages) and this device's own need list with the original full queries (kept as `needSizeRemoteFull`
and `neededGlobalFilesRemoteFull`) after every one of 2,400 random steps: updates, conflicts, invalid
entries, drops, index resets, device removal, garbage collection, reopening, a database changed by
another program, and a device never seen. `TestRemoteNeedRealDB` does the same on a copy of a real
300,000-file index (identical; under 1 ms against 7 s). Reviewed by Fable; its findings (an upgrade path
from old schemas, the never-seen device, rebuilds after unclean shutdowns, redundant work on index
resets, a fingerprint blind spot) are fixed.

Code: `engine/internal/db/sqlite/folderdb_remoteneed.go`, `engine/internal/db/sqlite/sql/schema/folder/45-remote-need.sql`,
`recalcGlobalForFile` in `folderdb_update.go`.

**The same scan in this device's own need list.** The puller lists the files this device needs before
every pull (`neededGlobalFilesLocal`). That query filters on the Needed bit, which had no index, and its
join let SQLite walk every name of the folder in name order: 8-13 s on the 300,000-file index to find 2
files (measured on a copy of it). Now a partial index holds only the entries with the Needed bit
(`files_needed`, created in `openRemoteNeed`), and the query finds those entries first (a `MATERIALIZED`
CTE) and joins and sorts only them: 0.05-0.55 ms for every pull order. The remote need list is written
the same way.

## Building (Windows)

The engine needs Go 1.26+ and a MinGW gcc (CGO for SQLite). In `engine\`:

```
set CGO_ENABLED=1
set CGO_CFLAGS=-O2 -g -D_WIN32_WINNT=0x0601
go run build.go -no-upgrade build syncthing
```

`CGO_CFLAGS` is for an older MinGW, which aims at Windows XP and then can't compile SQLite.
`-no-upgrade` stops the binary replacing itself with an upstream release. The result is
`engine\syncthing.exe`.

The tray needs no C compiler. In `tray\`:

```
go build -trimpath -ldflags "-H windowsgui -s -w" -o ..\bin\sttray.exe ./cmd/sttray
..\bin\sttray.exe install
```

`install` takes the fresh `engine\syncthing.exe` and puts both programs in `bin\` (this PC's settings and
logs go to `local\<PC name>\`). Tests: `go test ./...` in `tray\`.

It starts Syncthing with `STUSNJOURNAL=1` and a two-core cap by default. See
[tray/README.md](tray/README.md#install-and-uninstall).

## Releases

Versions are `v<Syncthing release>-win.<n>` (e.g. `v2.2.0-win.1`), published on
[GitHub Releases](https://github.com/Alihkhawaher/syncthing/releases) as the setup program
(`TechnlovSync-Setup-<version>.exe`, both programs inside) and a zip with `syncthing.exe`, `sttray.exe`
and the changelog. Each release's notes are its section of [CHANGELOG.md](CHANGELOG.md).

To make one: add `## <version> (<date>)` with what changed to `CHANGELOG.md`, commit and push to `main`,
then run `pwsh -File tray\tools\release-fork.ps1 -Version <version>` (`-DryRun` builds, signs and shows the notes without
publishing, from any branch). It signs both programs and the setup with Technlov's certificate
(`Tools\signing`). It refuses without a changelog section, with uncommitted changes, or if `main` differs from
GitHub; it builds both programs stamped with the version (into `bin\release\<version>\`), tags `main`
and publishes the release with checksums.

## Background

Upstream has discussed this for years without implementing it, mainly over portability and trust in
event sources: syncthing/syncthing#8507, #8795, #5353, #10938. A similar fork does it for macOS and
btrfs: https://github.com/jhf/syncthing.
