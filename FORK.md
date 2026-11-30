# This fork

Syncthing v2.1.7 with two Windows changes, on branch `usn-journal`. Everything else is upstream.

## 1. NTFS change journal (opt in: `STUSNJOURNAL=1`)

Upstream walks the whole folder at every start, and watches with ReadDirectoryChangesW (whose buffer
overflows into full rescans). With `STUSNJOURNAL=1`:

- **Live changes** come from the volume's NTFS change journal (USN journal), read every second. No
  buffer to overflow.
- **Start-up**: each folder stores how far into the journal it has seen, plus its ignore-pattern hash
  (key `usnjournal/<folder id>` in the database). At the next start it scans only the paths the journal
  says changed since then, instead of the whole folder.
- **Falls back to the normal full scan** when the journal can't answer: first run, journal recreated or
  overwritten past the stored position, ignore patterns changed, a change at the folder root, more than
  50,000 changed paths, or a non-NTFS volume. The periodic rescan (`rescanIntervalS`) still runs as a
  safety net.
- **No admin rights.** Uses `FSCTL_READ_UNPRIVILEGED_USN_JOURNAL` on a handle to the folder (Windows 10
  1709+). Those records carry no file names, so a record's file ID is turned into its path with
  `OpenFileById`. A deleted file whose path wasn't seen earlier is covered by rescanning its directory.
- The stored position only moves past changes after the scan that covers them succeeded (start-up and
  periodic scans store the position taken before they began; watcher scans store the watcher's position
  from 2 min + 6 x `fsWatcherDelayS` before they began).

The journal size matters: Windows' default (32 MB) can cover only hours on a busy drive. Enlarge it
(admin): `fsutil usn createjournal m=1073741824 a=134217728 D:`.

Code: `lib/fs/usn_windows.go`, `lib/fs/basicfs_watch_usn_windows.go`, `lib/model/folder_usn.go`;
tests in `lib/fs/usn_windows_test.go`.

## 2. Low I/O and memory priority (default with `setLowPriority`)

Upstream's `setLowPriority` only lowers the CPU priority class on Windows; disk and memory priority stay
normal, so scans and syncs can still make a PC stutter. This fork also sets I/O priority **low** and memory
(page) priority low. `STIOPRIORITY=verylow|low|normal` changes the I/O level.

Not `PROCESS_MODE_BACKGROUND_BEGIN`: its very-low I/O priority is throttled even on an idle disk (a
150k-file scan ran at 0.15 cores and 140 reads/s with the disk 98% idle).
Code: `lib/osutil/lowprio_windows.go`.

## Building (Windows)

Go 1.26+ and a MinGW gcc (CGO for SQLite):

```
set CGO_ENABLED=1
go run build.go -no-upgrade build syncthing
```

`-no-upgrade` stops the binary replacing itself with an upstream release. With SyncTrayzor, point
"Syncthing path" at the built `syncthing.exe`, turn off its Syncthing auto-upgrade, and add
`STUSNJOURNAL=1` to its Syncthing environment variables.

## Background

Upstream has discussed this for years without implementing it, mainly over portability and trust in
event sources: syncthing/syncthing#8507, #8795, #5353, #10938. A similar fork does it for macOS and
btrfs: https://github.com/jhf/syncthing.
