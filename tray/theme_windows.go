package main

import (
	"log"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The "theme" setting.
const (
	themeSystem = "system" // follow Windows' app mode (the default)
	themeLight  = "light"
	themeDark   = "dark"
)

// normalizeTheme maps a stored value to one of the three; anything else
// (missing, misspelt) means "system".
func normalizeTheme(s string) string {
	switch t := strings.ToLower(strings.TrimSpace(s)); t {
	case themeLight, themeDark:
		return t
	}
	return themeSystem
}

// wantLight says whether the setting, with Windows' app mode, asks for the
// light palette.
func wantLight(setting string, systemLight bool) bool {
	switch normalizeTheme(setting) {
	case themeLight:
		return true
	case themeDark:
		return false
	}
	return systemLight
}

const personalizeKey = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`

// systemLight is Windows' app mode ("Choose your default app mode"), kept
// current by watchSystemTheme.
var systemLight atomic.Bool

func init() { systemLight.Store(readSystemLight()) }

// readSystemLight reads AppsUseLightTheme. Missing means light, as it does
// for Windows itself.
func readSystemLight() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, personalizeKey, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		return true
	}
	return v != 0
}

var watchThemeOnce sync.Once

// watchSystemTheme calls changed whenever Windows' app mode changes. One
// goroutine for the life of the process, blocked in the registry's own
// change notification: no polling.
func watchSystemTheme(changed func()) {
	watchThemeOnce.Do(func() {
		go func() {
			k, err := registry.OpenKey(registry.CURRENT_USER, personalizeKey, registry.QUERY_VALUE|registry.NOTIFY)
			if err != nil {
				log.Println("theme: cannot watch Windows' app mode:", err)
				return
			}
			defer k.Close()
			if light := readSystemLight(); light != systemLight.Load() { // changed since start-up
				systemLight.Store(light)
				changed()
			}
			for {
				// Synchronous: returns when a value under the key is set.
				if err := windows.RegNotifyChangeKeyValue(windows.Handle(k), false, windows.REG_NOTIFY_CHANGE_LAST_SET, 0, false); err != nil {
					log.Println("theme: watching Windows' app mode stopped:", err)
					return
				}
				if light := readSystemLight(); light != systemLight.Load() {
					systemLight.Store(light)
					changed()
				}
			}
		}()
	})
}

// wantLight says whether the window should be light now.
func (a *trayApp) wantLight() bool {
	return wantLight(a.Settings().Theme, systemLight.Load())
}

// SetTheme saves and applies the theme setting (system, light or dark).
func (a *trayApp) SetTheme(theme string) error {
	s := a.Settings()
	s.Theme = normalizeTheme(theme)
	err := a.SetSettings(s)
	a.ui.Invalidate() // the next frame applies it
	return err
}

// syncTheme applies the wanted palette if it is not the one in use, and
// gives the title bar the same theme. On the window's goroutine only, at the
// start of a frame (or before the window is styled).
func (u *UI) syncTheme() {
	light := u.a.wantLight()
	if light == paletteLight && u.themed {
		return
	}
	u.themed = true
	if light {
		applyPalette(lightPalette)
	} else {
		applyPalette(darkPalette)
	}
	setThemePalette(u.th)
	setTitleBarTheme(light, cSidebar)
	if h := u.hwnd.Load(); h != 0 {
		go styleNativeWindow(h) // never on the event loop: see styleNativeWindow
	}
}
