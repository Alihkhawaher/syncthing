# Technlov Sync

A light, native Windows tray app for Syncthing, built into this fork (called Syncthing Tray up to
v2.1.7-win.5). It replaces
[SyncTrayzor](https://github.com/canton7/SyncTrayzor): it runs Syncthing, shows its state in the
notification area, tells you about conflicts and errors, and lets you compare and resolve conflicts in
one place.

Written in Go like Syncthing (one language for the whole fork), drawn with [Gio](https://gioui.org) on
Direct3D. There is no embedded browser.

![Overview](docs/screenshots/overview.png)

In a light theme too: it follows Windows' app mode, or set it in Settings or with the sun/moon at the
bottom of the sidebar.

![Overview in the light theme](docs/screenshots/overview-light.png)

## Why not SyncTrayzor

On a 300,000-file folder, SyncTrayzor used about one CPU core by itself:

| | SyncTrayzor | Technlov Sync |
|---|---|---|
| UI | Chromium (CefSharp) hosting the web page | Native window, drawn only while open and only when something changes |
| Syncthing's output | Reads and parses every log line | Syncthing writes and rotates its own log file; the tray never reads it |
| Conflicts | Watches the folders itself, then walks the whole folder on disk when you open the resolver | The fork's conflict list: built once, then kept current from the index's change sequence (70-120 ms for 82 conflicts among 300k files) |
| Updates | Polls | One blocked long-poll on Syncthing's event stream, filtered to the events it needs |
| Cost | Up to about 1 core while Syncthing is busy (measured during a 300k-file scan) | 16 ms of CPU per idle minute (0.003% of the PC); 21 MB at start, about 80 MB with the window open, about 50 MB after closing it (the graphics driver stays loaded) |

## What it does

**Tray icon.** The colour shows the state at a glance, with an amber dot when conflicts are waiting:

![Tray icon states: up to date, syncing, scanning, paused, error, not running, with conflicts](docs/screenshots/icons.png)

Up to date · syncing · scanning · paused · error · not running · with conflicts

The tooltip says what is happening ("Syncing D:\Projects 42% · 1 of 1 devices connected"). The
right-click menu has Open, Conflicts, Syncthing's web settings, Pause/Resume all, Rescan all, Restart
Syncthing and Quit.

**Notifications, rarely.** At most **one notification a day**, shared by every kind (Settings: "At
most one notification every N hours"; 0 = no limit). The kinds: new conflicts (click it to go straight
to them), sync errors that are still there a minute later (Syncthing's error count drops and returns on
every retry), Syncthing stopping unexpectedly, a device disconnected for 2 minutes, and a device asking to connect (once per device). Each kind can
also be turned off. Whatever is held back stays visible on the tray icon (red, amber dot) and in the
window, and is logged in `sttray.log`.

**Overview.** Overall state, files and size, devices connected, conflicts, and the engine's own CPU,
memory and disk priority. Then each folder with its state, progress, files still to sync and errors
(Open, Rescan, Pause), and each device with its address, version, transfer rates and how far it is in
sync.

**Folders.** Every folder with its state, type (send only, receive only), size, the devices it is
shared with (a green dot when connected), when it was last scanned and any problems; Open, Rescan,
Pause/Resume, Ignore list and Edit on each.

![Folders](docs/screenshots/folders.png)

- **Add folder**: pick the folder with the Windows folder dialog, tick the devices to share it with,
  Add. The name follows the folder's name, the folder ID is generated, and new folders keep the last
  version of files changed or deleted by other devices for 30 days (the trash can), unless Syncthing's
  own folder defaults say otherwise. With an ignore list, the folder starts only after its list is in
  place, so the first scan already skips what it ignores. A `.stignore` already in the folder (synced
  before, or copied from another PC) is kept, and new lines are added at its end.
- **Edit**: the same page with tabs. *General*: name and how this PC takes part (Send & receive, Send
  only, Receive only, Receive encrypted), each explained. *Sharing*: a box per device. *File
  versioning*: none, trash can (days to keep), simple (copies to keep) or staggered, explained.
  *Ignore list* (below). *Options*: watch for changes, full rescan interval, minimum free disk space,
  ignore permissions, download order; more options (watcher delay, conflict copies to keep) folded
  away. Saving sends only the settings that changed, applied to the folder as it is at that
  moment, so anything the tray doesn't show stays as it was, a device added elsewhere while the page
  was open stays shared, and a shared device keeps its encryption password.
- **Stop syncing**: asks first and says plainly that nothing is deleted: the files stay on this PC and
  the other devices keep theirs.
- **Share requests**: "Office PC wants to share Design assets" with Accept (choose where it goes;
  suggested: your home folder plus its name, never a folder already synced), Later (asked again when the
  device next connects) and Ignore (it doesn't ask again). The count shows on the Folders item in the
  sidebar. A folder you already sync is simply shared with the device too.

**Ignore list, as switches.** Per folder (the Ignore list button, or Edit > Ignore list). A switch for each
kind of thing people don't want synced: Git's temporary files (branches, commits and staged changes keep
syncing), downloaded packages and caches, Windows and Office junk, Claude Code's worktrees and build output.
Each shows how many files and how much it skips, counted by Syncthing from the folder's index, and
*Details* has a tick per pattern. Files stay where they are; nothing is deleted.

![Ignore list toggles](docs/screenshots/toggles.png)

- What is on is kept in `.stignore-shared` in the folder, pulled in by one `#include` line at the end of
  `.stignore`. That file syncs (`.stignore` never does), so another device shows the same choice and uses it
  after a click on *Use them here too*. Your own lines are never changed, and come first.
- A switch whose patterns your own lines already cover is shown on and locked, and says so.
- **Live databases**: SQLite databases that a program has open are listed, the recently changed ones first,
  each with a tick. A ticked database has no copy on the other devices any more: back it up another way.
- When another device changes the switches, this one rescans the folder with the new choice by itself.
- With an ordinary Syncthing instead of this fork's, the switches work without the counts and the databases.

**Ignore list, line by line** (the List view). Each line of `.stignore`
is a row with what it does in plain words ("Anything ending in “.tmp”, anywhere", "Everything under
“/build”") and the pattern itself, with its flags as switches: *Exception* (`!`: keep syncing it; you are
told that exceptions make Syncthing look inside ignored folders), *Any case* (`(?i)`) and *May delete*
(`(?d)`: may be deleted when it is all that stops a folder from being removed). Comments (`//`) are
shown as such; `#include` lines are kept exactly as they are; a line starting with `#` is flagged as a
pattern, not a comment.

![Ignore list](docs/screenshots/ignores.png)

- **Add** by typing (the description and any mistake show as you type), or **pick a file or folder**
  inside the folder and choose *only this one*, *anything with this name* or *any file with this
  extension*.
- **Ready-made lists**, one click each: Windows and Office junk (`desktop.ini`, `Thumbs.db`, `~$*`,
  `*.tmp`), developer folders (`node_modules`, `.venv`, `venv`, `__pycache__`), build output (`build`,
  `target`, `obj`; `bin` unticked) and sync-unfriendly files (`*.db-shm`, `*.db-wal`; `*.lock` unticked,
  as it matches `yarn.lock` and `Cargo.lock`). Lines already in the list are skipped.
- **Order matters**: the first line that matches decides, so rows move up and down; **Test a path**
  says which line decides a path ("Ignored by line 7", "Synced: kept by the exception on line 6").
- **Text** mode shows the whole file for experts, exactly as it will be saved.
- Saving never loses lines: blank lines and comments stay where they were, a line you didn't touch is
  written back unchanged, and if `.stignore` was changed elsewhere since you opened it you are asked
  before it is overwritten. A list Syncthing can't read is not shown as empty: you are sent to Notepad
  instead. After saving, Syncthing rescans the folder.

**Conflicts.** Every conflict copy, grouped by folder, with search and select-all. For the one in view:
which device last changed the current file and which device's change was saved as the copy, size and
date of both (the newer one marked), buttons to open either or show it in Explorer, and a line-by-line
comparison with line numbers on both sides (unchanged stretches folded).

![Conflicts](docs/screenshots/conflicts.png)

Three fixes, for the ticked files or the one in view:

- **Keep current**: the copy is set aside.
- **Use other version**: the current file is set aside and the copy takes its name.
- **Keep both**: the copy is renamed `<name> (from <device> <date>)<ext>`.

Nothing is ever deleted. "Set aside" moves the file to the folder's
`.stversions\.stconflicts\<date-time>\`, which Syncthing never syncs, so you can always get it back. A
move never replaces an existing file, "use other version" undoes itself if it can't finish, and if a
file changed after you looked at it, nothing happens to it and you're told to look again.

**Activity.** What changed recently, as a table (time, status icon, file, location) grouped into the
last 5 minutes, the last hour and earlier. The icon: ↓ from another device, ↑ changed on this PC, ×
deleted, ! couldn't sync. Location starts at the synced folder with its drive (`D:\Projects › clients\acme`).
Hover a row for the full path and the status in words; click it to show the file in Explorer (or its
folder, if the file is gone). Filters: all, from other devices, changed on this PC, problems (with
counts). Repeated events for one file within two minutes are one row (×2). A file that couldn't sync is
highlighted with its reason.

![Activity](docs/screenshots/activity.png)

**Devices.** Every device with how it is connected (LAN, internet or through a relay), its address,
Syncthing version, speeds, how far it is in sync, when it was last seen and the folders it shares, with
Edit, Pause/Resume and Remove. Devices that ask to connect are shown on top (and counted on the
sidebar) with Accept, Ignore (it can't ask again; ignored devices are listed at the bottom with
Un-ignore) and Dismiss (until it asks again). Removing a device never deletes files: its folders stay
where they are and just stop syncing with it.

![Devices](docs/screenshots/devices.png)

**Settings.** Start with Windows (your user's start-up list, no admin rights), run Syncthing or only
attach to one already running, the theme, the three notification switches, and the engine: which
`syncthing.exe`, its configuration folder, and its environment.

**Theme.** System (the default: follows Windows' app mode, Settings › Personalization › Colors, and
changes with it while the window is open), Light or Dark. It applies at once and is saved straight away,
without Save. The sun/moon at the bottom of the sidebar switches to the other one (saved as Light or
Dark). The title bar follows the theme; the tray icons don't change.

![Settings](docs/screenshots/settings.png)

## Connecting devices

The Devices page shows this PC's **device ID** (eight groups of seven letters and digits) with Copy, a
QR code for the Syncthing app on a phone, and Show large for reading it out to someone. With no other
device yet, it opens on the three steps:

1. **Add the other device here.** Add device, then paste the other device's ID (on that device: the
   tray's Devices page, or Actions › Show ID in Syncthing's web page). The ID is checked as you type
   with Syncthing's check letters: a typo says which group is wrong, and 0, 1 and 8 count as O, I and
   B. A device on the same network is listed under "Found on your network": click it instead.
2. **Accept on the other device.** Within a minute it shows "<this PC> wants to connect"; Accept opens
   the same form filled in. Both then show Connected.
3. **Share folders.** Tick folders in the form (or later with Edit). The other device is asked to
   accept each one and where to keep it.

Advanced, folded: addresses (`dynamic` finds the device by itself; or fixed ones such as
`tcp://192.0.2.10:22000`), introducer, accept its folders automatically, compression, upload and
download limits, and untrusted (encrypted). Nothing is added or shared until you click Add device or
Save, and the form only changes the fields it shows. A request to connect is notified once, within the
shared notification budget, under the Devices notification switch.

![Add device](docs/screenshots/add-device.png)

## Install and uninstall

**The easy way:** download `TechnlovSync-Setup-<version>.exe` from the
[releases](https://github.com/Alihkhawaher/syncthing/releases) and run it. One page, in Arabic where Windows
is, else in English: what this PC has (free space, a Syncthing that is set up already), the folder (default
`%LOCALAPPDATA%\Programs\Technlov Sync`) and the shortcuts, then Install. No admin rights needed. The setup
file carries both programs, so it is the only download.

- **Update:** the same file finds the install, says which version is there and updates it in place. Your
  folders, devices, settings, shortcuts and start-up stay. An older setup never replaces a newer version.
- **A folder of its own:** a folder with other files in it isn't used.
- **Uninstall** from **Settings > Apps > Technlov Sync**: a page shows what goes and what stays, and
  nothing is removed before you click Uninstall. The app's settings and logs stay unless you tick them.

![Setup](docs/screenshots/setup.png)

| Option | Default |
|---|---|
| Icon in the Start menu | on |
| Icon on the desktop | on |
| Start with Windows | on |

Without a window: `TechnlovSync-Setup-<version>.exe --silent [--to <folder>] [--desktop-icon]
[--no-desktop-icon] [--no-start-menu] [--no-autostart] [--no-start]`; an update keeps the choices the
install has. Exit codes: 0 done; 1 failed (the details are in `<folder>\local\<PC>\logs\setup.log`);
2 an unknown option; 4 a newer version is installed; 5 the folder can't be used or its drive is full.

**By hand, or from this repository:** everything lives in the project folder:

```
<project folder>\
  bin\                 sttray.exe, syncthing.exe          (each PC its own; not synced, git-ignored)
  local\<this PC>\     this PC's settings.json, install-state.json
  local\<other PC>\    the other PC's                      (synced, so both are visible; git-ignored)
  local\<PC>\logs\     sttray.log, syncthing.log, setup.log (not synced: they change constantly)
```

Settings are kept per PC name because the project folder itself is synced between the PCs: each PC
writes only its own folder, so there is nothing to conflict. The Syncthing ignore lines are
`/syncthing/bin` and `/syncthing/local/*/logs` (in the synced folder's `.stignore`, on both PCs).

From a [release](https://github.com/Alihkhawaher/syncthing/releases): extract the zip into the folder
that should hold everything and run `sttray.exe install` there; to update, extract the new zip over it
and install again. The window's sidebar shows the version (`v2.2.0-win.2`; `dev` for a local build).

```
bin\sttray.exe install     # first time, or to update after a build
bin\sttray.exe uninstall   # opens the uninstall page; --silent does it at once,
                           # --purge also removes this PC's local\<PC> folder
```

`install` takes the same icon and start options as the setup's `--silent` (`--desktop-icon`,
`--no-desktop-icon`, `--no-start-menu`, `--no-autostart`, `--no-start`).

**install** (the setup does exactly this) quits a running Technlov Sync, closes SyncTrayzor and stops
it starting at sign-in (remembered, so uninstall can put it back), copies `sttray.exe` and the fork's
`syncthing.exe` into `bin\` (a running copy is renamed out of the way), writes default settings if there
are none, writes `bin\technlov-sync.ico` and the chosen icons (Start menu, desktop), lists it in Settings > Apps
(per user, with Uninstall), adds Technlov Sync to your start-up list (the per-user Run key, no admin
rights) and starts it. A window lists what it did; the details go to `local\<PC>\logs\setup.log`.

**uninstall** (Settings > Apps runs it) quits the tray (which stops its Syncthing cleanly), removes it
from start-up, removes the icons install made and its Settings > Apps entry, puts SyncTrayzor's
start-up back if install removed it and SyncTrayzor is still installed, and removes the programs from
`bin\`. Syncthing's own configuration and database (`%LOCALAPPDATA%\Syncthing`) are never touched by
either.

If a Syncthing is already running, the tray attaches to it instead of starting a second one.

## Settings file

`local\<PC name>\settings.json`; the logs go to `local\<PC name>\logs\` (`sttray.log`, `setup.log`,
and `syncthing.log` rotated at 10 MB with three old files kept). Run outside a `bin` folder, sttray
uses `local\<PC name>\` next to itself.

| Key | Default | Meaning |
|---|---|---|
| `syncthingPath` | `syncthing.exe` next to `sttray.exe` | The Syncthing to run |
| `syncthingHome` | `%LOCALAPPDATA%\Syncthing` | Syncthing's configuration folder |
| `env` | `STUSNJOURNAL=1`, `GOMAXPROCS=2` | Added to Syncthing's environment |
| `startSyncthing` | `true` | Run Syncthing; `false` only shows one that is already running |
| `notifyConflicts`, `notifyErrors`, `notifyDevices` | `true` | Notification switches |
| `notifyEveryHours` | `24` | At most one notification of any kind per this many hours; `0` = no limit |
| `theme` | `system` | The window's look: `system` (follow Windows' app mode), `light` or `dark` |

Useful `env` entries for this fork: `STUSNJOURNAL=1` (NTFS change journal: no full scan at start-up),
`GOMAXPROCS=2` (never more than two cores), `STIOPRIORITY=verylow|low|normal` (disk priority, default
low).

## Command line

```
sttray.exe                   start, or show the running one's window
sttray.exe --show=conflicts  open on a page: overview, folders, devices, conflicts, activity, settings
sttray.exe --dump            the running one writes all goroutine stacks to logs\sttray.log
sttray.exe install           install into <project>\bin (see above)
sttray.exe uninstall         the page that removes it (--silent: no page; --purge: also this PC's
                             settings and logs)
sttray.exe --demo            the window with made-up data: no Syncthing, no tray icon, nothing saved
                             (add --show=<page>, --theme=light|dark); used for the screenshots, safe
                             next to the real tray
                             --demo-dialog=add-device|accept|edit|show-id|remove opens a Devices dialog
                             --show=folders --edit-folder=projects:ignores opens a folder's editor on a
                             tab (general, sharing, versions, ignores, options); --add-folder the Add page
```

## Building

```
tray\
  cmd\sttray\          sttray.exe: just calls the app
  cmd\setup\           TechnlovSync-Setup-<version>.exe: the app's setup, with both programs embedded
  internal\app\        the app: window, pages, state, settings, install, Windows integration
  internal\syncthing\  talking to Syncthing: REST client, device IDs, ignore patterns, diff
  docs\screenshots\    the README's pictures (made-up data only)
  tools\               release-fork.ps1 (makes a release: see FORK.md), screenshot.ps1
```

In `tray\` (no C compiler needed):

```
go build -trimpath -ldflags "-H windowsgui -s -w" -o sttray.exe ./cmd/sttray
go test ./...
```

`cmd\setup\setup_payload.zip` is an empty placeholder, so the setup program builds anywhere; a setup built
from it says its programs are missing. `tools\release-fork.ps1` swaps in the release's two programs for
its build and puts the placeholder back.

The commands below run tests in `internal\app`, so give output paths in full (`%CD%` is `tray\`). The
setup window's screenshot: `set STTRAY_SHOTS_OUT=%CD%\docs\screenshots` then
`go test -run SetupScreenshot ./internal/app`.

**Screenshots** always use made-up data, because this repository is public: copy the build to
`sttray-demo.exe` (so its window can be told apart from a running tray), run
`sttray-demo.exe --demo --show=<page> --theme=dark`, then
`tools\screenshot.ps1 -Out docs\screenshots\<page>.png -Class sttray-demo.exe`. The page shots are in
the dark theme; `overview-light.png` is `--show=overview --theme=light`. Wait until the window has its
full size (a few seconds) before capturing. The window is found by its exe name, so when another
demo copy may be open (several builds at once), give yours a name of its own (`sttray-shot-<task>.exe`
and `-Class` to match), or the capture can be of the other window. The icon sheet:
`set STTRAY_ICONS_OUT=%CD%\docs\screenshots\icons.png` then `go test -run IconSheet ./internal/app`.

When no window can be captured (the PC is locked, or over a remote session), pages can be drawn
off-screen with Gio's headless renderer (no title bar): `set STTRAY_SHOTS_OUT=%CD%\docs\screenshots`, then
`go test -run FolderScreenshots ./internal/app` (Folders, Ignore list) and
`go test -tags shots -run Shots ./internal/app` (every other page).

**Live pairing test** (two throwaway Syncthings on free loopback ports, no discovery or relays; each
checked to be the instance of its own folder before anything is changed, never the PC's own Syncthing):
`set PAIRTEST_SYNCTHING=<this fork's syncthing.exe>` then
`go test -tags pairtest -run LivePairing -v ./internal/app`. It pairs them through the Devices page's calls
(add on one, accept the request on the other), syncs a file, edits, pauses, removes (files stay), ignores
and un-ignores. Instances go to the repository root's `.pairtest\<date-time>\` (git-ignored).

## How it stays light

- The window exists only while it is open. Closed, nothing is drawn and the 2-second sampler (engine
  CPU, transfer rates) is stopped.
- State comes from Syncthing's event stream: one request that blocks until something happens.
- The tray icon is redrawn only when its state or tooltip changes, at most every 150 ms.
- The conflict list is refreshed only when an event mentions a conflict copy or a scan finishes, at most
  every 2 s.
- Device completion (expensive for Syncthing during a scan) is fetched in the background after
  everything else is shown.

## Code

`internal\syncthing\`:

| File | What |
|---|---|
| `client.go` | Syncthing REST API and event stream (API key read from Syncthing's `config.xml`) |
| `client_devices.go`, `client_folders.go` | Device, folder, share-request and ignore-list calls (edits are a PATCH of what changed) |
| `deviceid.go` | Device ID check and formatting (Syncthing's check letters) |
| `ignores.go` | Ignore patterns: parsing, plain-language descriptions, matching and presets (Syncthing's own rules and glob library) |
| `diff.go` | Line diff (Myers) for the conflict comparison |

`internal\app\`:

| File | What |
|---|---|
| `main.go`, `app.go` | Start-up, single instance, tray menu, notifications, wiring |
| `install_windows.go` | `install` / `uninstall`, the Settings > Apps entry |
| `setup_main.go`, `setup_ui.go` | The setup program: its command line, its window, installing from the embedded programs |
| `shortcut_windows.go` | Start menu and desktop icons (.lnk through the shell's COM objects), the .ico |
| `settings.go` | `settings.json`, the per-PC data folder |
| `supervisor.go` | Runs `syncthing.exe` hidden, restarts it, stops it cleanly |
| `state.go`, `state_devices.go` | Folders, devices, conflicts, activity and requests to connect, kept current from events |
| `notify.go` | The shared notification budget and the "still there after a minute" check for errors |
| `tray_windows.go`, `icons.go` | Win32 notification-area icon, menu, notifications; icons drawn in code |
| `window_windows.go` | Title bar in the window's theme, and the window icon |
| `theme_windows.go` | The `theme` setting, Windows' app mode (watched in the registry), applying a theme |
| `shell_windows.go`, `picker_windows.go` | Open files, reveal in Explorer, start with Windows; the folder/file dialog (COM, no cgo) |
| `procstats_windows.go` | Engine CPU, memory, priority class and disk priority |
| `ui*.go` | The window: design kit (`ui_kit.go`, dark and light palettes), Overview, Folders (+ add/edit form, ignore list), Devices (+ form), Conflicts, Activity, Settings |
| `folder_api.go`, `qr.go` | Folder actions behind the pages; the device ID's QR code |
| `demo*.go` | `--demo`: the made-up data for screenshots |
