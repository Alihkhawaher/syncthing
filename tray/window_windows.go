package main

import (
	"image/color"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var pDwmSetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")

const (
	dwmwaUseImmersiveDarkMode = 20 // Windows 10 20H1+ / 11
	dwmwaUseImmersiveDarkOld  = 19 // Windows 10 1809-1909
	dwmwaCaptionColor         = 35 // Windows 11
	wmSetIcon                 = 0x0080
)

var (
	windowIcons     struct{ small, big uintptr }
	windowIconsOnce sync.Once

	// The title bar's theme. syncTheme sets it and styleNativeWindow reads
	// it, one call at a time, so whichever restyle runs last applies the
	// theme current then, however the goroutines are scheduled.
	titleBarMu      sync.Mutex
	titleBarLight   atomic.Bool
	titleBarCaption atomic.Uint32 // COLORREF 0x00BBGGRR
)

// setTitleBarTheme sets the theme the next styleNativeWindow applies.
func setTitleBarTheme(light bool, caption color.NRGBA) {
	titleBarLight.Store(light)
	titleBarCaption.Store(uint32(caption.B)<<16 | uint32(caption.G)<<8 | uint32(caption.R))
}

// styleNativeWindow gives Gio's window a title bar in the app's theme (the
// one set by setTitleBarTheme: light or dark, captioned in the sidebar's
// colour on Windows 11) and the app icon (taskbar and Alt-Tab). Called again
// whenever the theme changes. Never SendMessage here: Gio's window thread
// waits for the event loop that calls this, so a synchronous message to the
// window deadlocks both. PostMessage only.
func styleNativeWindow(hwnd uintptr) {
	titleBarMu.Lock()
	defer titleBarMu.Unlock()
	dark := int32(1)
	if titleBarLight.Load() {
		dark = 0
	}
	if hr, _, _ := pDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&dark)), 4); int32(hr) < 0 {
		pDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkOld, uintptr(unsafe.Pointer(&dark)), 4)
	}
	colorref := titleBarCaption.Load()
	pDwmSetWindowAttribute.Call(hwnd, dwmwaCaptionColor, uintptr(unsafe.Pointer(&colorref)), 4)
	windowIconsOnce.Do(func() {
		windowIcons.small = makeHIcon(trayIcon(32, OverallIdle, false))
		windowIcons.big = makeHIcon(trayIcon(64, OverallIdle, false))
	})
	pPostMessageW.Call(hwnd, wmSetIcon, 0, windowIcons.small) // ICON_SMALL
	pPostMessageW.Call(hwnd, wmSetIcon, 1, windowIcons.big)   // ICON_BIG
	// Windows 10 repaints the caption in the new colours only when its
	// active state changes: post a pair of activation changes that ends in
	// the window's real state (a theme can change while it is in the
	// background), plus a frame change for Windows 11. Posted, never sent.
	const wmNCActivate = 0x0086
	fg, _, _ := pGetForegroundWindow.Call()
	if fg == hwnd {
		pPostMessageW.Call(hwnd, wmNCActivate, 0, 0)
		pPostMessageW.Call(hwnd, wmNCActivate, 1, 0)
	} else {
		pPostMessageW.Call(hwnd, wmNCActivate, 1, 0)
		pPostMessageW.Call(hwnd, wmNCActivate, 0, 0)
	}
	const swpFlags = 0x0001 | 0x0002 | 0x0004 | 0x0010 | 0x0020 | 0x4000 // NOSIZE|NOMOVE|NOZORDER|NOACTIVATE|FRAMECHANGED|ASYNCWINDOWPOS
	pSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpFlags)
}

var (
	pSetWindowPos             = user32.NewProc("SetWindowPos")
	pGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	pEnumWindows              = user32.NewProc("EnumWindows")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pIsWindowVisible          = user32.NewProc("IsWindowVisible")
)

// ownVisibleWindow returns this process's visible top-level window (the
// Gio window; the tray's own window is never shown).
func ownVisibleWindow() uintptr {
	pid := uint32(windows.GetCurrentProcessId())
	var found uintptr
	cb := syscall.NewCallback(func(h uintptr, _ uintptr) uintptr {
		var p uint32
		pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&p)))
		if p == pid {
			if v, _, _ := pIsWindowVisible.Call(h); v != 0 {
				found = h
				return 0 // stop
			}
		}
		return 1
	})
	pEnumWindows.Call(cb, 0)
	return found
}
