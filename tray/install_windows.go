package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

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

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

type installState struct {
	InstalledAt          time.Time `json:"installedAt"`
	SyncTrayzorRunValue  string    `json:"syncTrayzorRunValue,omitempty"` // what install removed, to restore
	SyncTrayzorWasActive bool      `json:"syncTrayzorWasActive"`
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
	project, syncthingSrc, purge := defaultProject(), "", false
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
		}
	}
	logDir := filepath.Join(dataDirFor(project), "logs")
	_ = os.MkdirAll(logDir, 0o755)
	if f, err := os.OpenFile(filepath.Join(logDir, "setup.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		defer f.Close()
		log.SetOutput(f)
	}
	log.Printf("%s: project %s", args[0], project)

	var lines []string
	var err error
	if args[0] == "install" {
		lines, err = install(project, syncthingSrc)
	} else {
		lines, err = uninstall(project, purge)
	}
	title := "Syncthing Tray " + args[0]
	log.Printf("%s: %s (err=%v)", args[0], strings.Join(lines, " | "), err)
	if err != nil {
		lines = append(lines, "", "Failed: "+err.Error())
		messageBox(title, strings.Join(lines, "\n"), true)
		os.Exit(1)
	}
	messageBox(title, strings.Join(lines, "\n"), false)
	return true
}

func statePath(project string) string { return filepath.Join(dataDirFor(project), "install-state.json") }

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
func quitRunningTray() bool {
	if !askRunningToQuit() {
		return false
	}
	for i := 0; i < 90; i++ { // stopping Syncthing can take up to 30 s
		time.Sleep(500 * time.Millisecond)
		if !askRunningToQuitProbe() {
			return true
		}
	}
	return true
}

func askRunningToQuitProbe() bool {
	cls, _ := windows.UTF16PtrFromString(trayClassName)
	w, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	return w != 0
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

func install(project, syncthingSrc string) ([]string, error) {
	var out []string
	bin, local := filepath.Join(project, "bin"), dataDirFor(project)
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return out, err
	}
	if err := os.MkdirAll(filepath.Join(local, "logs"), 0o755); err != nil {
		return out, err
	}
	if quitRunningTray() {
		out = append(out, "Stopped the running Syncthing Tray.")
	}

	st := loadInstallState(project)
	st.InstalledAt = time.Now()

	// SyncTrayzor: stop it and its start at sign-in.
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE); err == nil {
		if v, _, err := k.GetStringValue("SyncTrayzor"); err == nil {
			st.SyncTrayzorRunValue = v
			if err := k.DeleteValue("SyncTrayzor"); err == nil {
				out = append(out, "SyncTrayzor no longer starts at sign-in (restored by uninstall).")
			}
		}
		k.Close()
	}
	if stz := `C:\Program Files\SyncTrayzor\SyncTrayzor.exe`; processRunning("SyncTrayzor.exe") {
		st.SyncTrayzorWasActive = true
		_ = hiddenCmd(stz, "--shutdown").Run()
		for i := 0; i < 60 && (processRunning("SyncTrayzor.exe") || processRunning("syncthing.exe") || processRunning("syncthing-fork.exe")); i++ {
			time.Sleep(time.Second)
		}
		out = append(out, "Closed SyncTrayzor and its Syncthing.")
	}
	if err := saveInstallState(project, st); err != nil {
		return out, err
	}

	// Programs.
	self, err := os.Executable()
	if err != nil {
		return out, err
	}
	trayDst := filepath.Join(bin, "sttray.exe")
	if err := copyFile(self, trayDst); err != nil {
		return out, err
	}
	if syncthingSrc == "" {
		// The fork's build output (repo root) first: on an update it is newer
		// than the copy already in bin.
		for _, c := range []string{filepath.Join(project, "syncthing.exe"), filepath.Join(filepath.Dir(self), "syncthing.exe")} {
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

	// Start with Windows, and start now through the task (outside whatever
	// launched the installer).
	if err := setAutostart(true, trayDst); err != nil {
		return out, err
	}
	out = append(out, "Starts with Windows (Run key \""+autostartName+"\").")
	if err := launchDetached(trayDst); err != nil {
		return out, fmt.Errorf("start: %w", err)
	}
	out = append(out, "Started. Look for the round green icon in the notification area.")
	log.Println("install:", strings.Join(out, " | "))
	return out, nil
}

func uninstall(project string, purge bool) ([]string, error) {
	var out []string
	if quitRunningTray() {
		out = append(out, "Stopped Syncthing Tray and its Syncthing.")
	}
	if err := setAutostart(false, ""); err != nil {
		return out, err
	}
	out = append(out, "Syncthing Tray no longer starts with Windows.")

	st := loadInstallState(project)
	if st.SyncTrayzorRunValue != "" {
		if _, err := os.Stat(strings.Trim(strings.Fields(st.SyncTrayzorRunValue)[0], `"`)); err == nil {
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
	for _, name := range []string{"syncthing.exe", "syncthing.exe.old", "sttray.exe.old"} {
		_ = os.Remove(filepath.Join(bin, name))
	}
	trayExe := filepath.Join(bin, "sttray.exe")
	if same, _ := sameFile(self, trayExe); same {
		cmd := hiddenCmd("cmd", "/C", fmt.Sprintf(`ping -n 3 127.0.0.1 >nul & del /f /q "%s" & rmdir "%s"`, trayExe, bin))
		_ = cmd.Start()
	} else {
		_ = os.Remove(trayExe)
		_ = os.Remove(bin)
	}
	out = append(out, "Removed the programs from "+bin)

	if purge {
		if err := os.RemoveAll(dataDirFor(project)); err != nil {
			return out, err
		}
		out = append(out, "Removed this PC's settings and logs (--purge).")
	} else {
		out = append(out, "Kept settings and logs in "+dataDirFor(project)+" (--purge removes them).")
	}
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
