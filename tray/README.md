# Syncthing Tray

A light, native Windows tray app for Syncthing, built into this fork. It replaces
[SyncTrayzor](https://github.com/canton7/SyncTrayzor): it runs Syncthing, shows its state in the
notification area, tells you about conflicts and errors, and lets you compare and resolve conflicts in
one place.

Written in Go like Syncthing (one language for the whole fork), drawn with [Gio](https://gioui.org) on
Direct3D. There is no embedded browser.

![Overview](docs/screenshots/overview.png)

## Why not SyncTrayzor

On a 300,000-file folder, SyncTrayzor used about one CPU core by itself:

| | SyncTrayzor | Syncthing Tray |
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

The tooltip says what is happening ("Syncing D:\Developments 42% · 1 of 1 devices connected"). The
right-click menu has Open, Conflicts, Syncthing's web settings, Pause/Resume all, Rescan all, Restart
Syncthing and Quit.

**Notifications.** A Windows notification for new conflicts (click it to go straight to them), sync
errors, Syncthing stopping unexpectedly, and a device that has been disconnected for 2 minutes (brief
reconnects are normal, so they stay quiet). Each kind can be turned off.

**Overview.** Overall state, files and size, devices connected, conflicts, and the engine's own CPU,
memory and disk priority. Then each folder with its state, progress, files still to sync and errors
(Open, Rescan, Pause), and each device with its address, version, transfer rates and how far it is in
sync.

**Conflicts.** Every conflict copy, grouped by folder, with search and select-all. For the one in view:
which device last changed the current file and which device's change was saved as the copy, size and
date of both (the newer one marked), buttons to open either or show it in Explorer, and a line-by-line
comparison with line numbers on both sides (unchanged stretches folded).

![Conflicts](docs/screenshots/conflicts.png)

Three fixes, for the ticked files or the one in view:

- **Keep current**: the copy goes to the Recycle Bin.
- **Use other version**: the current file goes to the Recycle Bin and the copy takes its name.
- **Keep both**: the copy is renamed `<name> (from <device> <date>)<ext>`.

Nothing is deleted permanently: if a file can't go to the Recycle Bin, that item fails and nothing
changes.

**Activity.** A live list of files synced, changed here, changed on the other device, deleted, or failed.

![Activity](docs/screenshots/activity.png)

**Settings.** Start with Windows (a per-user sign-in task, no admin rights), run Syncthing or only
attach to one already running, the three notification switches, and the engine: which `syncthing.exe`,
its configuration folder, and its environment.

![Settings](docs/screenshots/settings.png)

## Install

1. Put `sttray.exe` and the fork's `syncthing.exe` in one folder.
2. Run `sttray.exe`. It starts Syncthing hidden, with its usual configuration
   (`%LOCALAPPDATA%\Syncthing`), so existing folders and devices carry on as they are.
3. In Settings, turn on **Start with Windows**.

If a Syncthing is already running (for example from SyncTrayzor), the tray attaches to it instead of
starting a second one. Quit SyncTrayzor and remove it from start-up when switching.

## Settings file

`settings.json` next to `sttray.exe`; the logs go to `logs\` beside it (`sttray.log`, and
`syncthing.log` rotated at 10 MB, three old files kept).

| Key | Default | Meaning |
|---|---|---|
| `syncthingPath` | `syncthing.exe` next to `sttray.exe` | The Syncthing to run |
| `syncthingHome` | `%LOCALAPPDATA%\Syncthing` | Syncthing's configuration folder |
| `env` | `STUSNJOURNAL=1`, `GOMAXPROCS=2` | Added to Syncthing's environment |
| `startSyncthing` | `true` | Run Syncthing; `false` only shows one that is already running |
| `notifyConflicts`, `notifyErrors`, `notifyDevices` | `true` | Notification switches |

Useful `env` entries for this fork: `STUSNJOURNAL=1` (NTFS change journal: no full scan at start-up),
`GOMAXPROCS=2` (never more than two cores), `STIOPRIORITY=verylow|low|normal` (disk priority, default
low).

## Command line

```
sttray.exe                   start, or show the running one's window
sttray.exe --show=conflicts  open on a page: overview, conflicts, activity, settings
sttray.exe --dump            the running one writes all goroutine stacks to logs\sttray.log
```

## Building

```
go build -trimpath -ldflags "-H windowsgui -s -w" -o sttray.exe .
go test .
```

No C compiler needed. Screenshots for this page: `tools\screenshot.ps1 -Out docs\screenshots\<page>.png`
(uses `--show=` to switch pages); the icon sheet: `STTRAY_ICONS_OUT=docs\screenshots\icons.png go test -run IconSheet .`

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

| File | What |
|---|---|
| `main.go`, `app.go` | Start-up, single instance, tray menu, notifications, wiring |
| `supervisor.go` | Runs `syncthing.exe` hidden, restarts it, stops it cleanly |
| `client.go` | Syncthing REST API and event stream (API key read from Syncthing's `config.xml`) |
| `state.go` | Folders, devices, conflicts and activity, kept current from events |
| `tray_windows.go`, `icons.go` | Win32 notification-area icon, menu, notifications; icons drawn in code |
| `window_windows.go` | Dark title bar and window icon |
| `procstats_windows.go` | Engine CPU, memory, priority class and disk priority |
| `ui*.go` | The window: design kit, Overview, Conflicts, Activity, Settings |
| `diff.go` | Line diff (Myers) for the conflict comparison |
