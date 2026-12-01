package main

import (
	"errors"
	"image"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A minimal Win32 notification-area icon: one hidden window, Shell_NotifyIcon
// with NOTIFYICON_VERSION_4, a popup menu and balloon notifications (shown as
// Windows toasts). All Win32 calls happen on one locked OS thread; other
// goroutines post to it.

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	pRegisterClassExW                        = user32.NewProc("RegisterClassExW")
	pCreateWindowExW                         = user32.NewProc("CreateWindowExW")
	pDefWindowProcW                          = user32.NewProc("DefWindowProcW")
	pGetMessageW                             = user32.NewProc("GetMessageW")
	pTranslateMessage                        = user32.NewProc("TranslateMessage")
	pDispatchMessageW                        = user32.NewProc("DispatchMessageW")
	pPostMessageW                            = user32.NewProc("PostMessageW")
	pPostQuitMessage                         = user32.NewProc("PostQuitMessage")
	pCreatePopupMenu                         = user32.NewProc("CreatePopupMenu")
	pAppendMenuW                             = user32.NewProc("AppendMenuW")
	pSetMenuDefaultItem                      = user32.NewProc("SetMenuDefaultItem")
	pTrackPopupMenu                          = user32.NewProc("TrackPopupMenu")
	pDestroyMenu                             = user32.NewProc("DestroyMenu")
	pSetForegroundWindow                     = user32.NewProc("SetForegroundWindow")
	pGetCursorPos                            = user32.NewProc("GetCursorPos")
	pRegisterWindowMessageW                  = user32.NewProc("RegisterWindowMessageW")
	pCreateIconIndirect                      = user32.NewProc("CreateIconIndirect")
	pDestroyIcon                             = user32.NewProc("DestroyIcon")
	pFindWindowW                             = user32.NewProc("FindWindowW")
	pDestroyWindow                           = user32.NewProc("DestroyWindow")
	pCreateDIBSection                        = gdi32.NewProc("CreateDIBSection")
	pCreateBitmap                            = gdi32.NewProc("CreateBitmap")
	pDeleteObject                            = gdi32.NewProc("DeleteObject")
	pShellNotifyIconW                        = shell32.NewProc("Shell_NotifyIconW")
	pGetModuleHandleW                        = kernel32.NewProc("GetModuleHandleW")
	pCreateMutexW                            = kernel32.NewProc("CreateMutexW")
	pSetCurrentProcessExplicitAppUserModelID = shell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
)

const (
	wmApp             = 0x8000
	wmTrayCallback    = wmApp + 1
	wmTrayUpdate      = wmApp + 2
	wmTrayBalloon     = wmApp + 3
	wmShowWindowCmd   = wmApp + 4 // sent by a second sttray.exe
	wmTrayQuit        = wmApp + 5
	wmAppQuit         = wmApp + 6 // sent by "sttray.exe uninstall/install": quit the whole app
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmCommand         = 0x0111
	wmContextMenu     = 0x007B
	wmLButtonUp       = 0x0202
	wmDestroy         = 0x0002

	ninSelect           = 0x0400
	ninKeySelect        = 0x0401
	ninBalloonUserClick = 0x0405

	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4

	nifMessage  = 0x01
	nifIcon     = 0x02
	nifTip      = 0x04
	nifInfo     = 0x10
	nifShowTip  = 0x80
	niifUser    = 0x04
	niifLargeIc = 0x20
	niifNoSound = 0x10

	mfString    = 0x0000
	mfSeparator = 0x0800
	mfGrayed    = 0x0001
	tpmRightBtn = 0x0002
	tpmReturnCm = 0x0100
	tpmNoNotify = 0x0080

	trayClassName = "SttrayHiddenWindow"
	appID         = "Technlov.SyncthingTray"
)

type notifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type msgT struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

// MenuItem is one entry of the tray menu. ID 0 = separator.
type MenuItem struct {
	ID       int
	Title    string
	Default  bool
	Disabled bool
}

type Tray struct {
	hwnd           uintptr
	taskbarCreated uint32

	mu           sync.Mutex
	icon         *image.NRGBA
	tip          string
	balloonT     string
	balloonM     string
	hIcon        uintptr
	hBalloon     uintptr
	added        bool
	menu         func() []MenuItem
	onCommand    func(id int)
	onOpen       func()
	onShow       func(page int) // from a second sttray.exe
	onQuit       func()         // from the installer
	onEndSession func()         // Windows shutting down / signing out; must be quick
	onBalloon    func()
}

// askRunningToQuit asks a running sttray.exe to quit (it stops the Syncthing
// it runs first). It reports whether one was found.
func askRunningToQuit() bool {
	cls, _ := windows.UTF16PtrFromString(trayClassName)
	w, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	if w == 0 {
		return false
	}
	pPostMessageW.Call(w, wmAppQuit, 0, 0)
	return true
}

var theTray *Tray

// alreadyRunning reports whether another sttray.exe owns the single-instance
// mutex; if so it asks that one to show its window on page show (-1: none).
func alreadyRunning(show int) bool {
	name, _ := windows.UTF16PtrFromString("Local\\SyncthingTraySingleInstance")
	h, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h != 0 && errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		cls, _ := windows.UTF16PtrFromString(trayClassName)
		if w, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0); w != 0 {
			pPostMessageW.Call(w, wmShowWindowCmd, uintptr(max(0, show)), 0)
		}
		return true
	}
	return false
}

// runTray creates the icon and runs its message loop until Quit. It blocks;
// call it on its own goroutine.
func runTray(t *Tray, ready chan<- error) {
	runtime.LockOSThread()
	theTray = t
	if id, err := windows.UTF16PtrFromString(appID); err == nil {
		pSetCurrentProcessExplicitAppUserModelID.Call(uintptr(unsafe.Pointer(id)))
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	cls, _ := windows.UTF16PtrFromString(trayClassName)
	wc := wndClassEx{
		LpfnWndProc:   syscall.NewCallback(trayWndProc),
		HInstance:     hinst,
		LpszClassName: cls,
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		ready <- err
		return
	}
	title, _ := windows.UTF16PtrFromString("Syncthing Tray")
	hwnd, _, err := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)),
		0, 0, 0, 0, 0, 0, 0, hinst, 0)
	if hwnd == 0 {
		ready <- err
		return
	}
	t.hwnd = hwnd
	tc, _ := windows.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tc)))
	t.taskbarCreated = uint32(r)
	t.apply(true)
	ready <- nil

	var m msgT
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func trayWndProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	t := theTray
	if t == nil {
		r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wparam, lparam)
		return r
	}
	switch msg {
	case wmTrayCallback:
		switch uint32(lparam & 0xFFFF) {
		case ninSelect, ninKeySelect:
			// Not WM_LBUTTONUP as well: a click sends both, which opened the
			// window twice at once.
			if t.onOpen != nil {
				go t.onOpen()
			}
		case wmContextMenu:
			t.showMenu()
		case ninBalloonUserClick:
			if t.onBalloon != nil {
				go t.onBalloon()
			}
		}
		return 0
	case wmTrayUpdate:
		t.apply(false)
		return 0
	case wmQueryEndSession:
		return 1 // fine to end the session
	case wmEndSession:
		// Windows is shutting down or signing out (wparam != 0): stop
		// Syncthing cleanly while there is still time. Synchronous on
		// purpose: Windows waits for this message, briefly.
		if wparam != 0 && t.onEndSession != nil {
			t.onEndSession()
		}
		return 0
	case wmTrayBalloon:
		t.balloon()
		return 0
	case wmShowWindowCmd:
		if t.onShow != nil {
			go t.onShow(int(wparam))
		}
		return 0
	case wmTrayQuit:
		t.remove()
		pDestroyWindow.Call(hwnd)
		return 0
	case wmAppQuit:
		if t.onQuit != nil {
			go t.onQuit()
		}
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	if msg == t.taskbarCreated && msg != 0 {
		t.added = false // Explorer restarted: add the icon again
		t.apply(true)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, uintptr(msg), wparam, lparam)
	return r
}

// Update sets the icon image and tooltip; safe from any goroutine.
func (t *Tray) Update(icon *image.NRGBA, tip string) {
	t.mu.Lock()
	t.icon, t.tip = icon, tip
	t.mu.Unlock()
	if t.hwnd != 0 {
		pPostMessageW.Call(t.hwnd, wmTrayUpdate, 0, 0)
	}
}

// Notify shows a Windows notification from the tray icon.
func (t *Tray) Notify(title, message string) {
	t.mu.Lock()
	t.balloonT, t.balloonM = title, message
	t.mu.Unlock()
	if t.hwnd != 0 {
		pPostMessageW.Call(t.hwnd, wmTrayBalloon, 0, 0)
	}
}

func (t *Tray) Quit() {
	if t.hwnd != 0 {
		pPostMessageW.Call(t.hwnd, wmTrayQuit, 0, 0)
	}
}

func copyUTF16(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

func (t *Tray) base() notifyIconData {
	var nid notifyIconData
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = t.hwnd
	nid.UID = 1
	return nid
}

func (t *Tray) apply(add bool) {
	t.mu.Lock()
	icon, tip := t.icon, t.tip
	t.mu.Unlock()
	if icon == nil {
		icon = trayIcon(32, OverallStopped, false)
	}
	h := makeHIcon(icon)
	nid := t.base()
	nid.UFlags = nifMessage | nifIcon | nifTip | nifShowTip
	nid.UCallbackMessage = wmTrayCallback
	nid.HIcon = h
	copyUTF16(nid.SzTip[:], tip)
	if !t.added {
		pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
		nid.UVersion = 4 // NOTIFYICON_VERSION_4
		pShellNotifyIconW.Call(nimSetVersion, uintptr(unsafe.Pointer(&nid)))
		t.added = true
	} else {
		pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	}
	if t.hIcon != 0 {
		pDestroyIcon.Call(t.hIcon)
	}
	t.hIcon = h
}

func (t *Tray) balloon() {
	t.mu.Lock()
	title, msg := t.balloonT, t.balloonM
	t.mu.Unlock()
	if t.hBalloon == 0 {
		t.hBalloon = makeHIcon(trayIcon(64, OverallIdle, false))
	}
	nid := t.base()
	nid.UFlags = nifInfo
	copyUTF16(nid.SzInfoTitle[:], title)
	copyUTF16(nid.SzInfo[:], msg)
	nid.DwInfoFlags = niifUser | niifLargeIc
	nid.HBalloonIcon = t.hBalloon
	pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (t *Tray) remove() {
	nid := t.base()
	pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	t.added = false
}

func (t *Tray) showMenu() {
	if t.menu == nil {
		return
	}
	items := t.menu()
	m, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(m)
	for _, it := range items {
		if it.ID == 0 {
			pAppendMenuW.Call(m, mfSeparator, 0, 0)
			continue
		}
		flags := uintptr(mfString)
		if it.Disabled {
			flags |= mfGrayed
		}
		s, _ := windows.UTF16PtrFromString(it.Title)
		pAppendMenuW.Call(m, flags, uintptr(it.ID), uintptr(unsafe.Pointer(s)))
		if it.Default {
			pSetMenuDefaultItem.Call(m, uintptr(it.ID), 0)
		}
	}
	var pt struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// Needed so the menu closes when clicking elsewhere.
	pSetForegroundWindow.Call(t.hwnd)
	cmd, _, _ := pTrackPopupMenu.Call(m, tpmRightBtn|tpmReturnCm|tpmNoNotify, uintptr(pt.X), uintptr(pt.Y), 0, t.hwnd, 0)
	if cmd != 0 && t.onCommand != nil {
		go t.onCommand(int(cmd))
	}
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

// makeHIcon turns an NRGBA image into a 32-bit alpha HICON.
func makeHIcon(img *image.NRGBA) uintptr {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	bih := bitmapInfoHeader{BiWidth: int32(w), BiHeight: -int32(h), BiPlanes: 1, BiBitCount: 32}
	bih.BiSize = uint32(unsafe.Sizeof(bih))
	var bits unsafe.Pointer
	color, _, _ := pCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bih)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if color == 0 {
		return 0
	}
	dst := unsafe.Slice((*byte)(bits), w*h*4)
	for i := 0; i < w*h; i++ {
		p := img.Pix[i*4 : i*4+4]
		dst[i*4+0], dst[i*4+1], dst[i*4+2], dst[i*4+3] = p[2], p[1], p[0], p[3] // BGRA
	}
	// The AND mask is ignored for 32-bit alpha icons but must exist; zero it
	// (rows are WORD-aligned).
	maskBits := make([]byte, ((w+15)/16)*2*h)
	mask, _, _ := pCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, uintptr(unsafe.Pointer(&maskBits[0])))
	ii := iconInfo{FIcon: 1, HbmMask: mask, HbmColor: color}
	hicon, _, _ := pCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	pDeleteObject.Call(color)
	pDeleteObject.Call(mask)
	return hicon
}
