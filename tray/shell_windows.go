package main

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// openPath opens a file or folder (or URL) with its default program.
func openPath(p string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

// revealInExplorer opens Explorer with the file selected.
func revealInExplorer(p string) error {
	cmd := exec.Command("explorer.exe")
	// explorer needs /select,"path" as one raw argument.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: fmt.Sprintf(`explorer.exe /select,"%s"`, p)}
	return cmd.Start()
}

const taskName = "Syncthing Tray"

// Start with Windows uses a per-user logon task (no admin): it starts sttray
// outside of whatever launched it, with a normal user context.
func autostartEnabled() bool {
	out, err := hiddenCmd("schtasks", "/Query", "/TN", taskName).CombinedOutput()
	return err == nil && strings.Contains(string(out), taskName)
}

func setAutostart(on bool, exe string) error {
	if !on {
		if !autostartEnabled() {
			return nil
		}
		out, err := hiddenCmd("schtasks", "/Delete", "/TN", taskName, "/F").CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %s", err, out)
		}
		return nil
	}
	out, err := hiddenCmd("schtasks", "/Create", "/TN", taskName, "/TR", `"`+exe+`"`, "/SC", "ONLOGON", "/RL", "LIMITED", "/F").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	return nil
}

func hiddenCmd(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd
}
