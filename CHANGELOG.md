# Changelog

What changed in each release of this fork. Versions are `v<Syncthing release>-win.<n>`: the upstream
Syncthing release the fork is built on, then the fork's own release number on top of it (it starts again
at 1 when the fork moves to a newer Syncthing). Every release on GitHub carries its section from this
file; a release can't be made without one (`release-fork.ps1` refuses).

Upstream Syncthing's own changes are in its release notes: https://github.com/syncthing/syncthing/releases

## v2.2.0-win.2 (2026-12-30)

### Setup

- One page like Technlov's other installers, in **Arabic or English** as Windows is. It looks at this PC
  first (free space, a Syncthing that is set up already), and you can type the folder or choose it.
- **An update** says which version is there and asks nothing: folders, devices, settings, shortcuts and
  start-up stay. An older setup never replaces a newer version.
- **Uninstall asks first.** It shows what goes and what stays, with sizes; before, the program was removed
  the moment Uninstall was clicked in Settings > Apps. The app's own settings and logs go only if ticked.
- A folder with other files in it isn't used. A new install also makes a desktop icon, unless you untick it.
- Fixed: `uninstall --purge` could not delete the logs, because its own log was open.
- Uninstalling leaves no empty program folder behind.

## v2.2.0-win.1 (2026-12-30)

### A new name: Technlov Sync

- Syncthing Tray is now **Technlov Sync**, with its own icon and file details, and an About card in
  Settings that says what it is built on. Setup updates an existing Syncthing Tray in place: same folder,
  settings, folders and device ID; icons made under the old name are replaced.
- **Signed** with Technlov's certificate: the setup and both programs. Windows doesn't know that
  certificate, so SmartScreen may still ask once. How to check a file: https://technlov.com/verify

### Ignore list

- **Toggles.** Each folder's ignore list now opens on a page of switches: Git temporary files, packages
  and caches, Windows and Office junk, Claude worktrees, build output. Each shows how many files, and how
  much, it skips; Details has a tick per pattern. What your own lines already cover is shown as such, and
  your own lines are never changed.
- **Live databases** are listed with a tick each. A database a program keeps open changes while it is
  copied, so it fails and retries all day.
- **One choice for all devices.** What is on is kept in `.stignore-shared`, which syncs. On another device
  the page offers "Use them here too"; nothing is switched there before that.
- Fixed: "Test a path" treated upper and lower case as different, but Syncthing on Windows doesn't.

### Syncthing

- Built on Syncthing 2.2.0: https://github.com/syncthing/syncthing/releases/tag/v2.2.0
- New for the toggles: `POST /rest/db/ignores/impact` counts what patterns match in a folder's index.

## v2.1.7-win.5 (2026-12-01)

### Repository

- **A clear layout.** The root holds only the fork: `engine/` (Syncthing itself, laid out exactly as
  upstream has it, with the fork's engine changes), `tray/` (the app and the installer), and the README,
  changelog, FORK.md and licence. A later Syncthing release is merged into `engine/` with
  `git merge -Xsubtree=engine` (tested with upstream's 19 newer commits: clean).
- **The app tidied into packages:** `tray/cmd/` (the two programs), `tray/internal/app` (the app) and
  `tray/internal/syncthing` (talking to Syncthing), instead of 67 files in one folder. The setup program
  is now its own command. No change in behaviour; every test passes.

## v2.1.7-win.4 (2026-12-01)

### Syncthing

- **No more recounting the whole folder after every change.** How far each other device is (its
  completion, and its list of files still to send) is now kept as running totals, updated in the same
  database transaction as each change. Upstream recounted every file of the folder for it after every
  change: 4 s of CPU on a 300,000-file folder, which kept Syncthing at 10-12% of the PC while syncing.
  Reading the totals takes under a millisecond and gives exactly the same answer (checked on that real
  index, and after every step of thousands of random changes, drops, resets, device removals and
  clean-ups). The first start with this version builds the totals once (about 12 s for 300,000 files);
  they are rebuilt the same way after an unclean shutdown. No protocol change. FORK.md section 5.
- **The list of files to download no longer reads the whole folder.** Before every pull Syncthing lists
  the files this PC needs; on a 300,000-file folder that read every entry (8-13 s to find 2 files). A
  small index holds only the needed entries and the list is built from them: under 1 ms.

### Docs

- README: the fork's two points, all in one and performance first, with the measured numbers.

## v2.1.7-win.3 (2026-12-01)

### Syncthing Tray

- **Setup program**: `SyncthingTray-Setup-<version>.exe`, one file with both programs inside. Choose the
  folder (it finds an existing install and updates it in place, keeping its settings) and the options:
  icon in the Start menu, icon on the desktop, start with Windows, start when done. No admin rights.
  `--silent` installs without a window, for scripts.
- **Listed in Settings > Apps** with its version, size and icon; Uninstall there removes the program,
  its icons, its start-up entry and its Apps entry, and keeps your settings and Syncthing's data.
- `sttray.exe install` does the same as the setup (it gained the icon and start options:
  `--desktop-icon`, `--no-start-menu`, `--no-autostart`, `--no-start`). An update keeps the choices the
  install already has (icons, start with Windows).
- Uninstall now really removes `bin\sttray.exe`: its delayed self-delete never ran before (a quoting
  bug). It touches the icons, the start-up entry and the Apps entry only when they belong to that
  install, so a second install elsewhere is left alone.
- A failed update starts the tray that was there again, and a failed icon no longer stops the install.

## v2.1.7-win.2 (2026-12-01)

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
- **Folders page**: every folder with its state, type, size, the devices it is shared with and its
  last scan; Open, Rescan, Pause, Ignore list and Edit. **Add folder** with the Windows folder dialog,
  the devices to share with and sensible defaults (trash can versioning for 30 days). **Edit** in tabs
  (general, sharing, file versioning, ignore list, options), each choice explained in plain words; only
  the settings that changed are sent. **Stop syncing** says plainly that no files are deleted.
- **Share requests** from other devices on the Folders page, with a count in the sidebar: Accept
  (choose where it goes), Later or Ignore.
- **Ignore list editor**: each pattern described in plain words with its flags as switches, add by
  typing or by picking a file or folder, ready-made lists (Windows and Office junk, developer folders,
  build output, sync-unfriendly files), reordering, a path tester and a text mode. Never loses lines:
  comments, blank lines and `#include` are kept, an unreadable list is never overwritten, and a list
  changed elsewhere is not saved over without asking.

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
