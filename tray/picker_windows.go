package main

import (
	"errors"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Windows file dialog (IFileOpenDialog), for picking a folder to sync or
// a file or folder to ignore. Plain COM calls through the vtable; no cgo.
//
// The dialog has no owner window: the Gio window's thread must never wait
// on ours (an owned dialog disables its owner with a sent message). It opens
// in front because the user has just clicked in our window.

var (
	pickerOle32                 = windows.NewLazySystemDLL("ole32.dll")
	pickerShell32               = windows.NewLazySystemDLL("shell32.dll")
	procCoCreateInstance        = pickerOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree           = pickerOle32.NewProc("CoTaskMemFree")
	procSHCreateItemFromParsing = pickerShell32.NewProc("SHCreateItemFromParsingName")

	clsidFileOpenDialog = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidIFileOpenDialog  = windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidIShellItem       = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
)

const (
	fosNoChangeDir        = 0x8
	fosPickFolders        = 0x20
	fosForceFileSystem    = 0x40
	fosPathMustExist      = 0x800
	fosNoDereferenceLinks = 0x100000
	fosFileMustExist      = 0x1000
	sigdnFileSysPath      = 0x80058000
	clsctxInprocServer    = 0x1
	hrCancelled           = 0x800704C7
	vtShow                = 3
	vtSetOptions          = 9
	vtGetOptions          = 10
	vtSetFolder           = 12
	vtSetTitle            = 17
	vtSetOkButtonLabel    = 18
	vtGetResult           = 20
	vtRelease             = 2
	vtItemGetDisplayName  = 5
)

var errPickCancelled = errors.New("cancelled")

// pickerBusy keeps to one dialog at a time.
var pickerBusy sync.Mutex

// comObj is a COM interface pointer: its first word points to the vtable.
type comObj struct{ vtbl *[64]uintptr }

// call invokes vtable entry i. Pointer arguments converted to uintptr at
// the call site are kept alive and off the movable stack for the call.
//
//go:uintptrescapes
func (o *comObj) call(i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func (o *comObj) release() {
	if o != nil {
		o.call(vtRelease)
	}
}

// pickPath shows the dialog and returns the chosen path. folders picks a
// folder, otherwise a file; start is the folder it opens in (may be "").
// It blocks; call it off the UI goroutine. errPickCancelled when the user
// closes it.
func pickPath(title, okLabel, start string, folders bool) (string, error) {
	if !pickerBusy.TryLock() {
		return "", errors.New("a file dialog is already open")
	}
	defer pickerBusy.Unlock()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err != nil {
		// S_FALSE (already initialised) is not an error for us.
		if !errors.Is(err, syscall.Errno(1)) {
			return "", err
		}
	}
	defer windows.CoUninitialize()

	var dlg *comObj
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIFileOpenDialog)), uintptr(unsafe.Pointer(&dlg)))
	if int32(hr) < 0 || dlg == nil {
		return "", syscall.Errno(hr)
	}
	defer dlg.release()

	var opts uint32
	dlg.call(vtGetOptions, uintptr(unsafe.Pointer(&opts)))
	opts |= fosForceFileSystem | fosPathMustExist | fosNoChangeDir
	if folders {
		opts |= fosPickFolders
	} else {
		opts |= fosFileMustExist | fosNoDereferenceLinks // a shortcut itself, not its target
	}
	dlg.call(vtSetOptions, uintptr(opts))
	if t, err := windows.UTF16PtrFromString(title); err == nil {
		dlg.call(vtSetTitle, uintptr(unsafe.Pointer(t)))
	}
	if okLabel != "" {
		if t, err := windows.UTF16PtrFromString(okLabel); err == nil {
			dlg.call(vtSetOkButtonLabel, uintptr(unsafe.Pointer(t)))
		}
	}
	if start != "" {
		if p, err := windows.UTF16PtrFromString(start); err == nil {
			var item *comObj
			r, _, _ := procSHCreateItemFromParsing.Call(uintptr(unsafe.Pointer(p)), 0,
				uintptr(unsafe.Pointer(&iidIShellItem)), uintptr(unsafe.Pointer(&item)))
			if int32(r) >= 0 && item != nil {
				dlg.call(vtSetFolder, uintptr(unsafe.Pointer(item)))
				item.release()
			}
		}
	}

	hr = dlg.call(vtShow, 0)
	if uint32(hr) == hrCancelled {
		return "", errPickCancelled
	}
	if int32(hr) < 0 {
		return "", syscall.Errno(hr)
	}
	var res *comObj
	if hr := dlg.call(vtGetResult, uintptr(unsafe.Pointer(&res))); int32(hr) < 0 || res == nil {
		return "", syscall.Errno(hr)
	}
	defer res.release()
	var name *uint16
	if hr := res.call(vtItemGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&name))); int32(hr) < 0 || name == nil {
		return "", errors.New("the chosen item is not a folder on disk")
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(name)))
	return windows.UTF16PtrToString(name), nil
}
