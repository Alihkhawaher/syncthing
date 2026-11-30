package main

import (
	"image/color"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var pDwmSetWindowAttribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")

const (
	dwmwaUseImmersiveDarkMode = 20 // Windows 10 20H1+ / 11
	dwmwaCaptionColor         = 35 // Windows 11
	wmSetIcon                 = 0x0080
)

var windowIcons struct{ small, big uintptr }

// styleNativeWindow gives Gio's window a title bar in the app's theme (light
// or dark, captioned in the sidebar's colour on Windows 11) and the app icon
// (taskbar and Alt-Tab). Called again whenever the theme changes. Never
// SendMessage here: Gio's window thread waits for the event loop that calls
// this, so a synchronous message to the window deadlocks both. PostMessage
// only.
func styleNativeWindow(hwnd uintptr, light bool, caption color.NRGBA) {
	dark := int32(1)
	if light {
		dark = 0
	}
	pDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&dark)), 4)
	colorref := uint32(caption.B)<<16 | uint32(caption.G)<<8 | uint32(caption.R) // COLORREF 0x00BBGGRR
	pDwmSetWindowAttribute.Call(hwnd, dwmwaCaptionColor, uintptr(unsafe.Pointer(&colorref)), 4)
	if windowIcons.small == 0 {
		windowIcons.small = makeHIcon(trayIcon(32, OverallIdle, false))
		windowIcons.big = makeHIcon(trayIcon(64, OverallIdle, false))
	}
	pPostMessageW.Call(hwnd, wmSetIcon, 0, windowIcons.small) // ICON_SMALL
	pPostMessageW.Call(hwnd, wmSetIcon, 1, windowIcons.big)   // ICON_BIG
	// Windows 10 repaints the caption in the new colours only when its
	// active state changes: post an inactive/active pair (posted, never
	// sent, see above), plus a frame change for Windows 11.
	const wmNCActivate = 0x0086
	pPostMessageW.Call(hwnd, wmNCActivate, 0, 0)
	pPostMessageW.Call(hwnd, wmNCActivate, 1, 0)
	const swpFlags = 0x0001 | 0x0002 | 0x0004 | 0x0010 | 0x0020 | 0x4000 // NOSIZE|NOMOVE|NOZORDER|NOACTIVATE|FRAMECHANGED|ASYNCWINDOWPOS
	pSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpFlags)
}

var (
	pSetWindowPos             = user32.NewProc("SetWindowPos")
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
