package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	gioapp "gioui.org/app"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Install and uninstall, built into sttray.exe:
//
//	sttray.exe install [--to <project dir>] [--syncthing <syncthing.exe>]
//	sttray.exe uninstall [--purge]
//
// Layout: <project>\bin holds sttray.exe and syncthing.exe (not synced);
// <project>\local\<COMPUTERNAME> this PC's settings.json, install-state.json
// and logs\ (logs not synced). The default project
// is the folder above the one sttray.exe runs from when that is "bin" (as
// built in this repo), else the folder sttray.exe is in.
//
// install: quits a running sttray, stops SyncTrayzor and turns off its
// start at sign-in (remembered in install-state.json), copies the two
// programs into bin, writes default settings if there are none, registers
// it to start with Windows and starts it.
//
// uninstall: quits the tray (which stops its Syncthing cleanly), stops it
// starting with Windows, turns SyncTrayzor's start at sign-in back on if install
// turned it off, and removes the two programs from bin. local\ (settings,
// logs) is kept unless --purge. Syncthing's own configuration and database
// (%LOCALAPPDATA%\Syncthing) are never touched.

const (
	runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	// uninstallKey is the entry in Settings > Apps (per user, no admin).
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\SyncthingTray`
)

type installState struct {
	InstalledAt          time.Time `json:"installedAt"`
	SyncTrayzorRunValue  string    `json:"syncTrayzorRunValue,omitempty"` // what install removed, to restore
	SyncTrayzorWasActive bool      `json:"syncTrayzorWasActive"`
	// Shortcuts install created (by kind: desktop, startmenu), removed by
	// uninstall or when a later install is told not to keep them.
	Shortcuts map[string]string `json:"shortcuts,omitempty"`
	// IconsChosen: an install since icons existed recorded the choice, so
	// "no Start menu icon" is remembered too (older installs default to one).
	IconsChosen bool `json:"iconsChosen,omitempty"`
}

// installOptions are the choices of the setup window or the command line.
type installOptions struct {
	TraySrc       string // the sttray.exe to install; "" = this program
	DesktopIcon   bool
	StartMenuIcon bool
	Autostart     bool // start with Windows
	StartNow      bool
	Stage         func(installStage) // told how far it is; may be nil
}

// installStage is what install is doing, for the setup page.
type installStage int

const (
	stageUnpack installStage = iota
	stageClose
	stageCopy
	stageIcons
	stageStart
)

func (o installOptions) at(s installStage) {
	if o.Stage != nil {
		o.Stage(s)
	}
}

func isInstallFlag(a string) bool {
	switch a {
	case "--desktop-icon", "--no-desktop-icon", "--no-start-menu", "--no-autostart", "--no-start":
		return true
	}
	return false
}

// setupLogFile is the open setup.log. An uninstall that deletes the settings
// and logs closes it first: Windows doesn't delete an open file.
var setupLogFile *os.File

func openSetupLog(project string) (closeLog func()) {
	logDir := filepath.Join(dataDirFor(project), "logs")
	_ = os.MkdirAll(logDir, 0o755)
	if f, err := os.OpenFile(filepath.Join(logDir, "setup.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		setupLogFile = f
		log.SetOutput(f)
	}
	return closeSetupLog
}

func closeSetupLog() {
	if setupLogFile != nil {
		log.SetOutput(io.Discard)
		setupLogFile.Close()
		setupLogFile = nil
	}
}

func logSetup(format string, args ...any) { log.Printf(format, args...) }

// loggedUninstall is uninstall with its report in setup.log.
func loggedUninstall(project string, purge bool) ([]string, error) {
	closeLog := openSetupLog(project)
	defer closeLog()
	logSetup("uninstall: project %s", project)
	lines, err := uninstall(project, purge)
	logSetup("uninstall: %s (err=%v)", strings.Join(lines, " | "), err)
	return lines, err
}

// applyInstallFlags applies the command line's icon and start choices
// (shared by "sttray.exe install" and "setup.exe --silent").
func applyInstallFlags(opt *installOptions, args []string) {
	for _, a := range args {
		switch a {
		case "--desktop-icon":
			opt.DesktopIcon = true
		case "--no-desktop-icon":
			opt.DesktopIcon = false
		case "--no-start-menu":
			opt.StartMenuIcon = false
		case "--no-autostart":
			opt.Autostart = false
		case "--no-start":
			opt.StartNow = false
		}
	}
}

// defaultInstallOptions: for a new install both icons, start with Windows
// and start now; for an update of an existing install, the choices
// it has now (its icons, whether it starts with Windows), so an update never
// turns back on what the user turned off.
func defaultInstallOptions(project string) installOptions {
	opt := installOptions{StartMenuIcon: true, DesktopIcon: true, Autostart: true, StartNow: true}
	if !isInstallDir(project) {
		return opt
	}
	st := loadInstallState(project)
	_, opt.DesktopIcon = st.Shortcuts[shortcutKindDesktop]
	if st.IconsChosen {
		_, opt.StartMenuIcon = st.Shortcuts[shortcutKindStartMenu]
	}
	opt.Autostart = autostartIs(filepath.Join(project, "bin", "sttray.exe"))
	return opt
}

var (
	pMessageBoxW = user32.NewProc("MessageBoxW")
)

func messageBox(title, text string, isErr bool) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	flags := uintptr(0x40) // MB_ICONINFORMATION
	if isErr {
		flags = 0x10 // MB_ICONERROR
	}
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags)
}

func defaultProject() string {
	dir := installDir()
	if strings.EqualFold(filepath.Base(dir), "bin") {
		return filepath.Dir(dir)
	}
	return dir
}

// runSetup handles "install" and "uninstall"; it reports whether args were
// one of them.
func runSetup(args []string) bool {
	if len(args) == 0 || (args[0] != "install" && args[0] != "uninstall") {
		return false
	}
	project, syncthingSrc, purge, quiet := defaultProject(), "", false, false
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--to":
			if i+1 < len(args) {
				project = args[i+1]
				i++
			}
		case "--syncthing":
			if i+1 < len(args) {
				syncthingSrc = args[i+1]
				i++
			}
		case "--purge":
			purge = true
		case "--silent", "--quiet":
			quiet = true
		}
	}
	if args[0] == "uninstall" {
		runUninstall(project, purge, quiet) // doesn't return
	}
	opt := defaultInstallOptions(project)
	applyInstallFlags(&opt, args[1:])
	closeLog := openSetupLog(project)
	defer closeLog()
	logSetup("install: project %s", project)
	lines, err := install(project, syncthingSrc, opt)
	logSetup("install: %s (err=%v)", strings.Join(lines, " | "), err)
	if err != nil {
		lines = append(lines, "", "Failed: "+err.Error())
		if !quiet {
			messageBox(appName+" install", strings.Join(lines, "\n"), true)
		}
		os.Exit(1)
	}
	if !quiet {
		messageBox(appName+" install", strings.Join(lines, "\n"), false)
	}
	return true
}

// runUninstall shows the uninstall page, or with quiet uninstalls at once
// (exit code 1 on failure).
func runUninstall(project string, purge, quiet bool) {
	end := func(code int) {
		if pendingSelfDelete != "" {
			// Only now, after the window is closed: this process exits right
			// after, so the short delay lets the file be deleted.
			_ = selfDeleteCmd(pendingSelfDelete).Start()
		}
		os.Exit(code)
	}
	if quiet {
		if _, err := loggedUninstall(project, purge); err != nil {
			end(1)
		}
		end(0)
	}
	u := newRemoveUI(windowsLang(), project, purge)
	go func() {
		u.run()
		end(0)
	}()
	gioapp.Main()
}

// pendingSelfDelete is set by uninstall when the running program is the
// bin\sttray.exe being removed.
var pendingSelfDelete string

// selfDeleteCmd deletes exe, then its folder and the one above (the program's
// folder), each only if empty (rmdir without /s), two seconds after
// it starts (once this process has exited). The command line is given to
// cmd.exe as is: Go would escape the quotes around the paths as \", which
// cmd.exe does not understand.
func selfDeleteCmd(exe string) *exec.Cmd {
	cmd := hiddenCmd("cmd.exe")
	cmd.SysProcAttr.CmdLine = fmt.Sprintf(`cmd.exe /D /C "ping -n 3 127.0.0.1 >nul & del /f /q "%s" & rmdir "%s" & rmdir "%s""`, exe, filepath.Dir(exe), filepath.Dir(filepath.Dir(exe)))
	cmd.Dir = os.TempDir() // a folder that is somebody's current one stays
	return cmd
}

// exeFromCommandLine returns the program path of a Run-key style command
// line: `"C:\Program Files\X\x.exe" -flag` or `C:\x.exe -flag`.
func exeFromCommandLine(cl string) string {
	cl = strings.TrimSpace(cl)
	if strings.HasPrefix(cl, `"`) {
		if end := strings.Index(cl[1:], `"`); end >= 0 {
			return cl[1 : 1+end]
		}
		return strings.Trim(cl, `"`)
	}
	if i := strings.IndexByte(cl, ' '); i >= 0 {
		return cl[:i]
	}
	return cl
}

func statePath(project string) string {
	return filepath.Join(dataDirFor(project), "install-state.json")
}

func loadInstallState(project string) installState {
	var st installState
	if bs, err := os.ReadFile(statePath(project)); err == nil {
		_ = json.Unmarshal(bs, &st)
	}
	return st
}

func saveInstallState(project string, st installState) error {
	bs, _ := json.MarshalIndent(st, "", "  ")
	return os.WriteFile(statePath(project), bs, 0o644)
}

// quitRunningTray asks a running sttray.exe to quit and waits for it.
// found: there was one; err: it is still running after the wait.
func quitRunningTray() (found bool, err error) {
	// Its window goes a moment before the process does, which still has its
	// log and its exe open: hold on to the process and wait for that.
	proc := runningTrayProcess()
	if proc != 0 {
		defer windows.CloseHandle(proc)
	}
	if !askRunningToQuit() {
		return false, nil
	}
	for i := 0; i < 90; i++ { // stopping Syncthing can take up to 30 s
		time.Sleep(500 * time.Millisecond)
		if !askRunningToQuitProbe() {
			if proc != 0 {
				_, _ = windows.WaitForSingleObject(proc, 15000)
			}
			return true, nil
		}
	}
	return true, errors.New("the running " + appName + " did not quit within 45 s; quit it from its menu and run this again")
}

func trayWindow() windows.HWND {
	cls, _ := windows.UTF16PtrFromString(trayClassName)
	w, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	return windows.HWND(w)
}

func askRunningToQuitProbe() bool { return trayWindow() != 0 }

// runningTrayProcess is the running app's process, to wait for; 0 if none.
func runningTrayProcess() windows.Handle {
	w := trayWindow()
	if w == 0 {
		return 0
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(w, &pid); err != nil {
		return 0
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return 0
	}
	return h
}

// removeAllPatiently is os.RemoveAll that tries again for a few seconds: a
// virus scanner may have just opened a file.
func removeAllPatiently(dir string) error {
	err := os.RemoveAll(dir)
	for i := 0; i < 10 && err != nil; i++ {
		time.Sleep(500 * time.Millisecond)
		err = os.RemoveAll(dir)
	}
	return err
}

func copyFile(src, dst string) error {
	if same, _ := sameFile(src, dst); same {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	// A running exe can't be replaced but can be renamed out of the way.
	if _, err := os.Stat(dst); err == nil {
		old := dst + ".old"
		_ = os.Remove(old)
		if err := os.Rename(dst, old); err != nil {
			return fmt.Errorf("%s is in use: %w", filepath.Base(dst), err)
		}
	}
	return os.Rename(tmp, dst)
}

func sameFile(a, b string) (bool, error) {
	sa, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	sb, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(sa, sb), nil
}

func install(project, syncthingSrc string, opt installOptions) (out []string, err error) {
	if project, err = filepath.Abs(project); err != nil {
		return out, err
	}
	bin, local := filepath.Join(project, "bin"), dataDirFor(project)
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return out, err
	}
	if err := os.MkdirAll(filepath.Join(local, "logs"), 0o755); err != nil {
		return out, err
	}
	opt.at(stageClose)
	if found, err := quitRunningTray(); err != nil {
		return out, err
	} else if found {
		out = append(out, "Stopped the running "+appName+".")
		// If anything below fails, start the tray that is there again: a
		// failed update must not leave the PC without sync.
		defer func() {
			if err == nil {
				return
			}
			if exe := filepath.Join(bin, "sttray.exe"); fileExists(exe) && launchDetached(exe) == nil {
				out = append(out, "Started the existing "+appName+" again.")
			}
		}()
	}

	st := loadInstallState(project)
	st.InstalledAt = time.Now()

	// SyncTrayzor: stop it and its start at sign-in.
	stz := `C:\Program Files\SyncTrayzor\SyncTrayzor.exe`
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE); err == nil {
		if v, _, err := k.GetStringValue("SyncTrayzor"); err == nil {
			st.SyncTrayzorRunValue = v
			if p := exeFromCommandLine(v); p != "" {
				stz = p // wherever it is installed
			}
			if err := k.DeleteValue("SyncTrayzor"); err == nil {
				out = append(out, "SyncTrayzor no longer starts at sign-in (restored by uninstall).")
			}
		}
		k.Close()
	}
	if processRunning("SyncTrayzor.exe") {
		st.SyncTrayzorWasActive = true
		_ = hiddenCmd(stz, "--shutdown").Run()
		for i := 0; i < 60 && (processRunning("SyncTrayzor.exe") || processRunning("syncthing.exe") || processRunning("syncthing-fork.exe")); i++ {
			time.Sleep(time.Second)
		}
		if processRunning("SyncTrayzor.exe") {
			return out, errors.New("SyncTrayzor is still running; quit it from its tray menu and run this again")
		}
		out = append(out, "Closed SyncTrayzor and its Syncthing.")
	}
	if err := saveInstallState(project, st); err != nil {
		return out, err
	}

	// Programs.
	opt.at(stageCopy)
	self, err := os.Executable()
	if err != nil {
		return out, err
	}
	traySrc := opt.TraySrc
	if traySrc == "" {
		traySrc = self
	}
	trayDst := filepath.Join(bin, "sttray.exe")
	if err := copyFile(traySrc, trayDst); err != nil {
		return out, err
	}
	if syncthingSrc == "" {
		// The fork's build output (engine\, where its build tool writes it)
		// first: on an update it is newer than the copy already in bin.
		for _, c := range []string{filepath.Join(project, "engine", "syncthing.exe"), filepath.Join(project, "syncthing.exe"), filepath.Join(filepath.Dir(self), "syncthing.exe")} {
			if _, err := os.Stat(c); err == nil {
				syncthingSrc = c
				break
			}
		}
	}
	stDst := filepath.Join(bin, "syncthing.exe")
	if syncthingSrc != "" {
		if err := copyFile(syncthingSrc, stDst); err != nil {
			return out, err
		}
	}
	if _, err := os.Stat(stDst); err != nil {
		return out, errors.New("no syncthing.exe: build the fork or pass --syncthing <path>")
	}
	out = append(out, "Programs in "+bin)

	// Settings.
	opt.at(stageIcons)
	sp := filepath.Join(local, "settings.json")
	if _, err := os.Stat(sp); errors.Is(err, os.ErrNotExist) {
		bs, _ := json.MarshalIndent(defaultSettings(), "", "  ")
		if err := os.WriteFile(sp, bs, 0o644); err != nil {
			return out, err
		}
		out = append(out, "Default settings written to "+sp)
	} else {
		out = append(out, "Kept the existing settings in "+local)
	}

	// Icons and the Settings > Apps entry. A failure here (e.g. a desktop
	// that Controlled Folder Access protects) is only a warning: the programs
	// are in place, so start-up and starting must still happen.
	icon, ierr := writeAppIcon(bin)
	if ierr != nil {
		out = append(out, "Warning: could not write the icon file: "+ierr.Error())
		icon = trayDst
	}
	st = loadInstallState(project)
	if st.Shortcuts == nil {
		st.Shortcuts = map[string]string{}
	}
	st.IconsChosen = true
	for _, sc := range []struct {
		kind, name string
		want       bool
	}{{shortcutKindStartMenu, "Start menu", opt.StartMenuIcon}, {shortcutKindDesktop, "desktop", opt.DesktopIcon}} {
		p, perr := shortcutPath(sc.kind)
		if perr != nil {
			out = append(out, "Warning: no "+sc.name+" folder: "+perr.Error())
			continue
		}
		if sc.want {
			if serr := createShortcut(p, trayDst, "", shortcutDescription, icon); serr != nil {
				out = append(out, "Warning: could not make the "+sc.name+" icon: "+serr.Error())
				continue
			}
			removeOldShortcut(st.Shortcuts[sc.kind], p)
			st.Shortcuts[sc.kind] = p
			out = append(out, "Icon on the "+sc.name+".")
		} else if _, ok := st.Shortcuts[sc.kind]; ok {
			removeOldShortcut(st.Shortcuts[sc.kind], p)
			_ = os.Remove(p) // made by an earlier install, no longer wanted
			delete(st.Shortcuts, sc.kind)
		}
	}
	if err := saveInstallState(project, st); err != nil {
		return out, err
	}
	if rerr := registerUninstall(project, bin, trayDst, icon); rerr != nil {
		out = append(out, "Warning: not listed in Settings > Apps: "+rerr.Error())
	} else {
		out = append(out, "Listed in Settings > Apps (uninstall it from there).")
		if ierr == nil { // nothing names the old icon file any more
			_ = os.Remove(filepath.Join(bin, oldAppIconFile))
		}
	}

	// Start with Windows, and start now (outside whatever launched the
	// installer).
	if opt.Autostart || autostartIs(trayDst) { // never remove another install's start-up
		if err := setAutostart(opt.Autostart, trayDst); err != nil {
			return out, err
		}
	}
	if opt.Autostart {
		out = append(out, "Starts with Windows (Run key \""+autostartName+"\").")
	}
	opt.at(stageStart)
	if opt.StartNow {
		if err := launchDetached(trayDst); err != nil {
			return out, fmt.Errorf("start: %w", err)
		}
		out = append(out, "Started. Look for the round green icon in the notification area.")
	}
	log.Println("install:", strings.Join(out, " | "))
	return out, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// appsEntryProject is the InstallLocation of the Settings > Apps entry
// ("" if there is none), and whether the entry is this program's at all,
// under its present name or the old one.
func appsEntryProject() (loc string, ours bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return "", true // none: free to write
	}
	defer k.Close()
	name, _, _ := k.GetStringValue("DisplayName")
	loc, _, _ = k.GetStringValue("InstallLocation")
	return loc, name == appName || name == oldAppName
}

// registerUninstall writes the Settings > Apps entry (per user). An entry
// of the same key name that is not this program's is left alone.
func registerUninstall(project, bin, trayDst, icon string) error {
	if _, ours := appsEntryProject(); !ours {
		return errors.New("another program uses the entry name SyncthingTray")
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	var size uint32
	for _, n := range []string{"sttray.exe", "syncthing.exe"} {
		if fi, err := os.Stat(filepath.Join(bin, n)); err == nil {
			size += uint32(fi.Size() / 1024)
		}
	}
	for name, v := range map[string]string{
		"DisplayName":          appName,
		"DisplayVersion":       version,
		"Publisher":            appMaker,
		"DisplayIcon":          icon,
		"InstallLocation":      project,
		"UninstallString":      `"` + trayDst + `" uninstall`,
		"QuietUninstallString": `"` + trayDst + `" uninstall --silent`,
		"URLInfoAbout":         appSite,
		"InstallDate":          time.Now().Format("20060102"),
	} {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	for name, v := range map[string]uint32{"NoModify": 1, "NoRepair": 1, "EstimatedSize": size} {
		if err := k.SetDWordValue(name, v); err != nil {
			return err
		}
	}
	return nil
}

// installedProject is the folder of an existing install (from its Settings >
// Apps entry), or "".
func installedProject() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	p, _, err := k.GetStringValue("InstallLocation")
	if err != nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(p, "bin", "sttray.exe")); err != nil {
		return ""
	}
	return p
}

// autostartIs reports whether the start-up entry runs exe.
func autostartIs(exe string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(autostartName)
	return err == nil && samePath(exeFromCommandLine(v), exe)
}

// samePath compares two folder paths the way Windows does (case-insensitive).
func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func uninstall(project string, purge bool) ([]string, error) {
	var out []string
	project, err := filepath.Abs(project)
	if err != nil {
		return out, err
	}
	trayExe := filepath.Join(project, "bin", "sttray.exe")
	if found, err := quitRunningTray(); err != nil {
		return out, err
	} else if found {
		out = append(out, "Stopped "+appName+" and its Syncthing.")
	}
	// Start-up, icons and the Settings > Apps entry are shared by name with
	// any other install of the program on this PC: remove them only if
	// they are this install's.
	if autostartIs(trayExe) {
		if err := setAutostart(false, ""); err != nil {
			return out, err
		}
		out = append(out, appName+" no longer starts with Windows.")
	}
	loc, ours := appsEntryProject()
	owner := ours && (loc == "" || samePath(loc, project))

	st := loadInstallState(project)
	if owner {
		for kind, made := range st.Shortcuts {
			if p, err := shortcutPath(kind); err == nil && os.Remove(p) == nil {
				out = append(out, "Removed the icon "+p)
				removeOldShortcut(made, p)
			}
		}
		if loc != "" && registry.DeleteKey(registry.CURRENT_USER, uninstallKey) == nil {
			out = append(out, "Removed from Settings > Apps.")
		}
	}
	st.Shortcuts = nil
	_ = saveInstallState(project, st)
	if st.SyncTrayzorRunValue != "" {
		if _, err := os.Stat(exeFromCommandLine(st.SyncTrayzorRunValue)); err == nil {
			if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
				if k.SetStringValue("SyncTrayzor", st.SyncTrayzorRunValue) == nil {
					out = append(out, "SyncTrayzor starts at sign-in again.")
				}
				k.Close()
			}
		}
	}

	// Remove the programs. The running uninstaller may be bin\sttray.exe
	// itself: a short-lived hidden cmd deletes it after this process exits.
	bin := filepath.Join(project, "bin")
	self, _ := os.Executable()
	var failed []string
	for _, name := range []string{"syncthing.exe", "syncthing.exe.old", "sttray.exe.old", appIconFile, oldAppIconFile} {
		if err := os.Remove(filepath.Join(bin, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = append(failed, name)
		}
	}
	if same, _ := sameFile(self, trayExe); same {
		pendingSelfDelete = trayExe // after the result window closes (runSetup)
	} else {
		if err := os.Remove(trayExe); err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = append(failed, "sttray.exe")
		}
		_ = os.Remove(bin) // only if empty; the folder itself below
	}
	if len(failed) > 0 {
		out = append(out, "Warning: could not remove from "+bin+" (in use?): "+strings.Join(failed, ", "))
	} else {
		out = append(out, "Removed the programs from "+bin)
	}

	if purge {
		closeSetupLog() // it is in there
		if err := removeAllPatiently(dataDirFor(project)); err != nil {
			out = append(out, "Warning: some settings or logs are still there: "+err.Error())
		} else {
			out = append(out, "Removed this PC's settings and logs (--purge).")
		}
		_ = os.Remove(filepath.Join(project, "local")) // only if empty: no other PC's
	} else {
		out = append(out, "Kept settings and logs in "+dataDirFor(project)+" (--purge removes them).")
	}
	_ = os.Remove(project) // only if empty
	out = append(out, "Syncthing's own configuration and database were not touched.")
	return out, nil
}

func processRunning(name string) bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		if strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), name) {
			return true
		}
	}
	return false
}
