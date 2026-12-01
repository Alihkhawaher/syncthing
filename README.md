# Syncthing for Windows: all in one, performance first

This fork of [Syncthing](https://github.com/syncthing/syncthing) (based on v2.1.7) is Syncthing for
Windows in one package: the sync engine, a native app to run and manage it, and an installer. It is
built to stay out of your way on large folders. Everything else is upstream Syncthing, fully compatible
with devices running the normal version.

![Syncthing Tray: overview](tray/docs/screenshots/overview.png)

## 1. All in one: engine, app and installer

One download, `SyncthingTray-Setup-<version>.exe`: run it, choose the folder and the icons, Install. No
admin rights, no separate tray program, no web browser needed for everyday use, uninstall from Settings >
Apps. The app covers what you need without opening Syncthing's web page:

- **Folders**: add, share and remove folders, versioning and options in plain words, folders other
  devices offer.
- **Ignore lists** you can read: every pattern explained, ready-made lists, a path tester.
- **Devices**: connect a PC or phone in three steps (this PC's ID with a QR code, paste or pick the other
  device, accept its request).
- **Conflicts**: both versions side by side, a line-by-line comparison, one-click fixes. Nothing is ever
  deleted: replaced files are set aside in the folder's `.stversions`.
- **Activity**, the tray icon, **light and dark** themes, and **at most one notification a day**.

## 2. Performance first

Every change was measured on a real PC syncing a 300,000-file folder between two Windows PCs.

| | Upstream Syncthing + SyncTrayzor | This fork |
|---|---|---|
| Start-up | Walks every file of every folder: **28 minutes** | Reads the NTFS change journal, scans only what changed while off: **14 seconds** |
| Watching for changes | Windows file watcher; a burst of changes overflows into a full rescan | The change journal: nothing to overflow |
| "How far is the other device" (shown after every change) | Recounts the whole folder each time: **4.0 s** of CPU (3.2 s on a 150k-file folder), so Syncthing sat at **10-12% of the PC** while syncing | Running totals, updated with each change: **under 1 ms**, the same answer (checked on the real index) |
| Listing the files to download (before every pull) | Reads every entry of the folder: **8-13 s** to find 2 files | A small index of only the needed files: **under 1 ms** |
| Listing conflicts | Walks the folder on disk (2-6 s from the index) | Kept current from the index: **70-120 ms** for 82 conflicts |
| Tray app | Chromium-based SyncTrayzor: up to **a whole CPU core** while Syncthing is busy | Native Go app: **16 ms of CPU per idle minute** (0.003%), 21 MB |
| Disk priority | Low CPU priority only; scans can still make the PC stutter | Low CPU, **disk and memory** priority |
| Notifications | Several sync-error pop-ups a minute while a file retries | At most one a day (a setting) |

How each one works, and the tests behind it: [FORK.md](FORK.md).

## The app

Syncthing Tray, a small native app in Go with no embedded browser. It runs Syncthing, shows its state in
the notification area, and has a window with:

| | |
|---|---|
| ![Devices](tray/docs/screenshots/devices.png) | **Devices**: connect a PC or phone in three plain steps (this PC's ID with a QR code, paste or pick the other device, accept its request), see how each device is connected, and edit, pause or remove it; nothing is deleted. |
| ![Folders](tray/docs/screenshots/folders.png) | **Folders**: every folder with its state, size, devices and last scan; add one by picking it in Explorer, share it, set versioning and options in plain words, stop syncing (files stay), accept folders other devices offer. |
| ![Ignore list](tray/docs/screenshots/ignores.png) | **Ignore list**: each pattern explained in plain words, flags as switches, add by typing or by picking a file, ready-made lists (Windows junk, developer folders), a path tester, and a text mode. |
| ![Conflicts](tray/docs/screenshots/conflicts.png) | **Conflicts**: every conflict copy with both versions side by side, a line-by-line comparison, and one-click fixes for one file or a selection. |
| ![Activity](tray/docs/screenshots/activity.png) | **Activity**: what changed recently, on this PC and on your other devices, as a table with filters; problems are marked with their reason. |
| ![Settings](tray/docs/screenshots/settings.png) | **Settings**: start with Windows, run or attach to Syncthing, notification limits (at most one a day by default), and the engine's options. |

Screenshots show made-up data (`sttray.exe --demo`).

**Download:** `SyncthingTray-Setup-<version>.exe` from [Releases](https://github.com/Alihkhawaher/syncthing/releases)
(Windows 10 1709 or later, 64-bit): run it, choose the folder and the icons, Install. No admin rights;
uninstall from Settings > Apps. What changed in each version: [CHANGELOG.md](CHANGELOG.md).

**Read more:** [FORK.md](FORK.md) (what changed and why, building) ·
[tray/README.md](tray/README.md) (the tray app, install, settings).

## Built on Syncthing

This fork follows upstream [Syncthing](https://syncthing.net/) releases (currently v2.1.7) and works with
every device running normal Syncthing. For Syncthing itself, see its
[documentation](https://docs.syncthing.net/) and [forum](https://forum.syncthing.net/). Please don't
report this fork's own features (the change journal, the app, the installer) to the Syncthing project.
This fork's releases are not signed by the Syncthing team, never upgrade themselves to upstream
releases, and come without Docker images.

Syncthing's own README, as upstream has it: [engine/README.md](engine/README.md).
