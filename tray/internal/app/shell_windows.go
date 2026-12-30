package app

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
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

// autostartName keeps the old name, so an update finds the entry (brand.go).
const autostartName = oldAppName

// Start with Windows uses the per-user Run key, like SyncTrayzor did. (A
// scheduled task "at log on" needs administrator rights to create.)
func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(autostartName)
	return err == nil
}

func setAutostart(on bool, exe string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue(autostartName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	return k.SetStringValue(autostartName, `"`+exe+`"`)
}

// launchDetached starts exe through Explorer, so it runs as if started by
// the user and is not a child of whatever ran the installer.
func launchDetached(exe string) error {
	return hiddenCmd("explorer.exe", exe).Start()
}

func hiddenCmd(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd
}
