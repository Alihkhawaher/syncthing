package main

import (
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

// styleNativeWindow gives Gio's window a dark title bar matching the app and
// the app icon (taskbar and Alt-Tab). Never SendMessage here: Gio's window
// thread waits for the event loop that calls this, so a synchronous message
// to the window deadlocks both. PostMessage only.
func styleNativeWindow(hwnd uintptr) {
	on := int32(1)
	pDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&on)), 4)
	caption := uint32(0x00171009) // cSidebar #091017 as COLORREF 0x00BBGGRR
	pDwmSetWindowAttribute.Call(hwnd, dwmwaCaptionColor, uintptr(unsafe.Pointer(&caption)), 4)
	if windowIcons.small == 0 {
		windowIcons.small = makeHIcon(trayIcon(32, OverallIdle, false))
		windowIcons.big = makeHIcon(trayIcon(64, OverallIdle, false))
	}
	pPostMessageW.Call(hwnd, wmSetIcon, 0, windowIcons.small) // ICON_SMALL
	pPostMessageW.Call(hwnd, wmSetIcon, 1, windowIcons.big)   // ICON_BIG
}
