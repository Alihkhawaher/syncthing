# Changelog

What changed in each release of this fork. Versions are `v<Syncthing release>-win.<n>`: the upstream
Syncthing release the fork is built on, then the fork's own release number on top of it (it starts again
at 1 when the fork moves to a newer Syncthing). Every release on GitHub carries its section from this
file; a release can't be made without one (`release-fork.ps1` refuses).

Upstream Syncthing's own changes are in its release notes: https://github.com/syncthing/syncthing/releases

## Unreleased

### Syncthing Tray

- **Light and dark themes.** Settings › Appearance: System (follows Windows' app mode, and changes with
  it), Light or Dark, applied and saved at once; a sun/moon at the bottom of the sidebar switches between
  them. The title bar follows the theme. Every colour in the window is now a named palette colour with a
  light and a dark value.
- **Devices page**: this PC's device ID with Copy, a QR code for the phone app and a large view for
  reading it out; "How to connect a device" in three steps; Add device with the ID checked as you type
  (Syncthing's check letters: says which group is wrong), devices found on this network to pick from,
  folders to share and advanced options (addresses, introducer, auto-accept, compression, speed limits,
  untrusted); requests from devices that want to connect, with Accept, Ignore and Dismiss, counted on the
  sidebar and notified once (within the daily notification budget); each device's connection (LAN,
  internet or relay), address, version, last seen, speeds, progress and shared folders, with Edit,
  Pause/Resume and Remove (which explains that no files are deleted); ignored devices with Un-ignore.

## v2.1.7-win.1 (2026-11-30)

The first release of the fork, on Syncthing v2.1.7.

### Syncthing

- **NTFS change journal** (opt in: `STUSNJOURNAL=1`). Start-up scans only what changed while Syncthing
  was off, instead of walking every file (300,000 files: 28 minutes down to 14 seconds). Live changes come
  from the journal too, so a burst of changes no longer overflows into a full rescan. No admin rights.
  Falls back to a full scan whenever the journal can't answer.
- The stored journal position never runs ahead of what was scanned, and folders reached through a
  junction, `subst` drive or mount point see their changes.
- **Low disk and memory priority** with `setLowPriority`, not just low CPU priority.
  `STIOPRIORITY=verylow|low|normal` changes the disk level.
- **Conflicts API**: `GET /rest/db/conflicts` lists every conflict copy from the index (kept current
  from the index's change sequence: about 100 ms for 300,000 files), `GET /rest/db/conflicts/content`
  serves either version for comparing, `POST /rest/db/conflicts/resolve` keeps the current file, uses
  the other version or keeps both.
- Resolving never deletes: the replaced file is set aside in the folder's
  `.stversions\.stconflicts\<date-time>\`, a move never overwrites, "use other version" undoes itself if
  it can't finish, and a file that changed after you looked at it is left alone. Copies already gone
  from disk are not listed.

### Syncthing Tray (new)

- A native Windows tray app in Go, replacing SyncTrayzor: about 0% CPU idle, no embedded browser.
- Tray icon coloured by state, with a dot when conflicts are waiting; menu with Open, Conflicts, web
  settings, Pause/Resume all, Rescan all, Restart Syncthing, Quit.
- **Overview**: state, files, devices, conflicts, and the engine's CPU, memory and disk priority; each
  folder and device.
- **Conflicts**: every conflict copy with both versions side by side, a line-by-line comparison, and
  the three fixes for one file or a selection.
- **Activity**: recent changes as a table with filters; status as an icon; Location starts at the
  folder with its drive; hover a row for the full path, click it to show the file in Explorer.
- **Notifications, rarely**: at most one a day, shared by every kind (a setting; 0 = no limit). Sync
  errors count only if still there a minute later.
- **Install and uninstall** (`sttray.exe install` / `uninstall`): one folder holds the programs (`bin\`)
  and each PC's settings and logs (`local\<PC name>\`), so the folder itself can be synced between PCs.
  Starts with Windows without admin rights; puts SyncTrayzor's start-up back on uninstall.
- Stops Syncthing cleanly when Windows shuts down.
