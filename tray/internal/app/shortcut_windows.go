package app

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Desktop and Start menu shortcuts (.lnk) through the shell's IShellLinkW and
// IPersistFile, plain COM through the vtable like picker_windows.go.

var (
	clsidShellLink  = windows.GUID{Data1: 0x00021401, Data2: 0, Data3: 0, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIShellLinkW  = windows.GUID{Data1: 0x000214F9, Data2: 0, Data3: 0, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFile = windows.GUID{Data1: 0x0000010B, Data2: 0, Data3: 0, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// IShellLinkW and IPersistFile vtable slots.
const (
	vtQueryInterface      = 0
	vtSLSetDescription    = 7
	vtSLSetWorkingDir     = 9
	vtSLSetArguments      = 11
	vtSLSetIconLocation   = 17
	vtSLSetPath           = 20
	vtPFSave              = 6
	shortcutName          = appName + ".lnk"
	shortcutDescription   = appName + ": file sync status, conflicts, folders and devices"
	shortcutKindDesktop   = "desktop"
	shortcutKindStartMenu = "startmenu"
)

// AppIconICO is the program's icon as a .ico with PNG images at the sizes
// Windows asks for: for the shortcuts, the Settings > Apps entry and, in
// released programs, the exe itself (tools/resources).
func AppIconICO() ([]byte, error) {
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 256}
	var imgs [][]byte
	for _, s := range sizes {
		var b bytes.Buffer
		if err := png.Encode(&b, appIcon(s)); err != nil {
			return nil, err
		}
		imgs = append(imgs, b.Bytes())
	}
	var out bytes.Buffer
	le := binary.LittleEndian
	hdr := make([]byte, 6)
	le.PutUint16(hdr[2:], 1) // type: icon
	le.PutUint16(hdr[4:], uint16(len(sizes)))
	out.Write(hdr)
	offset := 6 + 16*len(sizes)
	for i, s := range sizes {
		e := make([]byte, 16)
		if s < 256 { // 0 means 256
			e[0], e[1] = byte(s), byte(s)
		}
		le.PutUint16(e[4:], 1)  // planes
		le.PutUint16(e[6:], 32) // bits per pixel
		le.PutUint32(e[8:], uint32(len(imgs[i])))
		le.PutUint32(e[12:], uint32(offset))
		offset += len(imgs[i])
		out.Write(e)
	}
	for _, b := range imgs {
		out.Write(b)
	}
	return out.Bytes(), nil
}

// Windows keeps an icon's picture by its file name, so the new icon has a new
// name: under the old one every shortcut would go on showing the old picture.
const (
	appIconFile    = "technlov-sync.ico"
	oldAppIconFile = "sttray.ico"
)

// writeAppIcon writes the program's icon file into bin and returns its path.
func writeAppIcon(bin string) (string, error) {
	ico, err := AppIconICO()
	if err != nil {
		return "", err
	}
	p := filepath.Join(bin, appIconFile)
	return p, os.WriteFile(p, ico, 0o644)
}

// shortcutPath is where a shortcut of the kind lives for this user.
func shortcutPath(kind string) (string, error) {
	id := windows.FOLDERID_Desktop
	if kind == shortcutKindStartMenu {
		id = windows.FOLDERID_Programs
	}
	dir, err := windows.KnownFolderPath(id, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, shortcutName), nil
}

// removeOldShortcut removes a shortcut an earlier version made under the old
// name, once the present one is dealt with. Anything else is left alone.
func removeOldShortcut(made, now string) {
	if made != "" && !samePath(made, now) && strings.EqualFold(filepath.Base(made), oldAppName+".lnk") {
		if os.Remove(made) == nil {
			shellFileRemoved(made)
		}
	}
}

var pSHChangeNotify = shell32.NewProc("SHChangeNotify")

// shellFileRemoved tells Explorer that a file is gone, so the desktop doesn't
// go on showing it.
func shellFileRemoved(path string) {
	const shcneDelete, shcnfPathW = 0x4, 0x5
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	pSHChangeNotify.Call(shcneDelete, shcnfPathW, uintptr(unsafe.Pointer(p)), 0)
}

// createShortcut writes lnk pointing at target (with args, starting in
// target's folder, with icon, or target's own if ""), replacing an existing
// one.
func createShortcut(lnk, target, args, description, icon string) error {
	if icon == "" {
		icon = target
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil {
		if !errors.Is(err, syscall.Errno(1)) { // S_FALSE: already initialised
			return err
		}
	}
	defer windows.CoUninitialize()

	var sl *comObj
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&sl)))
	if int32(hr) < 0 || sl == nil {
		return fmt.Errorf("shell link: %w", syscall.Errno(hr))
	}
	defer sl.release()

	// The UTF-16 strings are passed as uintptr: keep every one alive until
	// the last call (heap memory, so it does not move).
	var keep []*uint16
	defer func() { runtime.KeepAlive(keep) }()
	str := func(s string) uintptr {
		p, _ := windows.UTF16PtrFromString(s)
		keep = append(keep, p)
		return uintptr(unsafe.Pointer(p))
	}
	for _, c := range []struct {
		slot int
		args []uintptr
	}{
		{vtSLSetPath, []uintptr{str(target)}},
		{vtSLSetArguments, []uintptr{str(args)}},
		{vtSLSetWorkingDir, []uintptr{str(filepath.Dir(target))}},
		{vtSLSetDescription, []uintptr{str(description)}},
		{vtSLSetIconLocation, []uintptr{str(icon), 0}},
	} {
		if hr := sl.call(c.slot, c.args...); int32(hr) < 0 {
			return fmt.Errorf("shell link: %w", syscall.Errno(hr))
		}
	}

	var pf *comObj
	if hr := sl.call(vtQueryInterface, uintptr(unsafe.Pointer(&iidIPersistFile)), uintptr(unsafe.Pointer(&pf))); int32(hr) < 0 || pf == nil {
		return fmt.Errorf("shell link save: %w", syscall.Errno(hr))
	}
	defer pf.release()
	if err := os.MkdirAll(filepath.Dir(lnk), 0o755); err != nil {
		return err
	}
	if hr := pf.call(vtPFSave, str(lnk), 1); int32(hr) < 0 {
		return fmt.Errorf("save %s: %w", lnk, syscall.Errno(hr))
	}
	return nil
}
