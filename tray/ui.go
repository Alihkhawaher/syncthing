package main

import (
	"context"
	"fmt"
	"image"
	"log"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type page int

const (
	pageOverview page = iota
	pageFolders
	pageDevices
	pageConflicts
	pageActivity
	pageSettings
	pageCount
)

// UI is the window. It exists only while open: closed, nothing is drawn and
// nothing is polled.
type UI struct {
	a  *trayApp
	th *material.Theme

	mu          sync.Mutex
	win         *app.Window
	page        page
	balloonPg   page
	stopSampler context.CancelFunc

	// The window's own goroutine only, apart from hwnd.
	hwnd        atomic.Uintptr // the native window, once known (for the title bar's theme)
	themed      bool           // syncTheme has run once
	themeToggle widget.Clickable

	nav  [pageCount]widget.Clickable
	logo paint.ImageOp

	ov  overviewPage
	fo  foldersPage // ui_folders.go
	dv  devicesPage // ui_devices.go
	cf  conflictsPage
	act activityPage
	set settingsPage
}

func newUI(a *trayApp) *UI {
	u := &UI{a: a, th: newTheme(), balloonPg: pageOverview}
	u.logo = paint.NewImageOp(trayIcon(96, OverallIdle, false))
	u.cf.init()
	watchSystemTheme(u.Invalidate) // "system" theme: follow Windows' app mode as it changes
	return u
}

func (u *UI) SetBalloonPage(p page) {
	u.mu.Lock()
	u.balloonPg = p
	u.mu.Unlock()
}

func (u *UI) balloonPage() page {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.balloonPg
}

// windowCall runs a call on a Gio window that may be closing at the same
// moment; Gio panics when it can no longer wake the window.
func windowCall(f func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Println("window call on a closing window:", r)
		}
	}()
	f()
}

// openMu makes Open one-at-a-time: two callers (a click and a second
// sttray.exe) must not both set up the same new window.
var openMu sync.Mutex

// Open shows the window on a page, creating it if needed.
func (u *UI) Open(p page) {
	openMu.Lock()
	defer openMu.Unlock()
	u.mu.Lock()
	u.page = p
	w := u.win
	if w != nil {
		u.mu.Unlock()
		windowCall(func() { w.Perform(system.ActionRaise); w.Invalidate() })
		return
	}
	w = new(app.Window)
	u.win = w
	ctx, cancel := context.WithCancel(context.Background())
	u.stopSampler = cancel
	u.mu.Unlock()

	w.Option(
		app.Title("Syncthing"),
		app.Size(unit.Dp(1160), unit.Dp(740)),
		app.MinSize(unit.Dp(860), unit.Dp(560)),
	)
	if p == pageSettings {
		u.set.load(u.a)
	}
	go u.sampler(ctx)
	go u.loop(w)
	w.Perform(system.ActionCenter)
}

func (u *UI) Close() {
	u.mu.Lock()
	w := u.win
	u.mu.Unlock()
	if w != nil {
		windowCall(func() { w.Perform(system.ActionClose) })
	}
}

func (u *UI) Invalidate() {
	u.mu.Lock()
	w := u.win
	u.mu.Unlock()
	if w != nil {
		windowCall(w.Invalidate)
	}
}

func (u *UI) loop(w *app.Window) {
	var ops op.Ops
	styled := false
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			u.cf.reset() // before the window is marked gone, so a new one starts clean
			u.hwnd.Store(0)
			u.mu.Lock()
			u.win = nil
			if u.stopSampler != nil {
				u.stopSampler()
			}
			u.mu.Unlock()
			if e.Err != nil {
				log.Println("window:", e.Err)
			}
			// Hand the window's memory (frames, glyph caches, diffs) back to
			// Windows: closed, the tray should be as small as at start.
			go func() {
				time.Sleep(2 * time.Second)
				debug.FreeOSMemory()
			}()
			return
		case app.Win32ViewEvent:
			if e.HWND != 0 {
				// Windows' app mode now, in case the watcher missed a change
				// or could not start.
				systemLight.Store(readSystemLight())
				u.syncTheme()
				u.hwnd.Store(e.HWND)
				go styleNativeWindow(e.HWND) // as soon as the window exists; again after the first frame
			}
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			u.layout(gtx)
			e.Frame(gtx.Ops)
			if !styled {
				// After the first frame the window is shown, so the title
				// bar's theme takes effect; off the event loop (see
				// styleNativeWindow). If the view event never arrived, find
				// the window by process.
				styled = true
				h := u.hwnd.Load()
				go func() {
					if h == 0 {
						h = ownVisibleWindow()
						u.mu.Lock()
						if u.win == w { // not closed meanwhile
							u.hwnd.CompareAndSwap(0, h) // for later theme changes
						}
						u.mu.Unlock()
					}
					if h != 0 {
						styleNativeWindow(h)
					}
				}()
			}
		}
	}
}

// sampler refreshes process stats and transfer rates every 2 s, only while
// the window is open.
func (u *UI) sampler(ctx context.Context) {
	if u.a.demo {
		return // demo numbers are fixed
	}
	var ps procSampler
	var lastConn time.Time
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		pid := u.a.sup.PID()
		if pid == 0 {
			pid = findSyncthingPID()
		} else {
			pid = workerPID(pid)
		}
		if st, ok := ps.sample(pid); ok {
			u.a.st.SetProc(st)
		}
		if c := u.a.getClient(); c != nil {
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if conns, err := c.Connections(cctx); err == nil {
				now := time.Now()
				dt := time.Duration(0)
				if !lastConn.IsZero() {
					dt = now.Sub(lastConn)
				}
				u.a.st.SetConnections(conns, dt)
				lastConn = now
			}
			cancel()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (u *UI) currentPage() page {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.page
}

func (u *UI) setPage(p page) {
	u.mu.Lock()
	u.page = p
	u.mu.Unlock()
	if p == pageSettings {
		u.set.load(u.a)
	}
}

func (u *UI) layout(gtx C) D {
	u.syncTheme()
	paint.Fill(gtx.Ops, cBg)
	snap := u.a.st.Snapshot()
	for i := range u.nav {
		if u.nav[i].Clicked(gtx) {
			u.setPage(page(i))
		}
	}
	pg := u.currentPage()
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.sidebar(gtx, snap, pg) }),
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Left: 28, Right: 28, Top: 22, Bottom: 18}.Layout(gtx, func(gtx C) D {
				switch pg {
				case pageFolders:
					return u.fo.layout(gtx, u, snap)
				case pageDevices:
					return u.dv.layout(gtx, u, snap)
				case pageConflicts:
					return u.cf.layout(gtx, u, snap)
				case pageActivity:
					return u.act.layout(gtx, u, snap)
				case pageSettings:
					return u.set.layout(gtx, u, snap)
				}
				return u.ov.layout(gtx, u, snap)
			})
		}),
	)
}

func (u *UI) sidebar(gtx C, snap Snapshot, pg page) D {
	th := u.th
	w := gtx.Dp(232)
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
	fillRect(gtx, cSidebar, image.Pt(w, gtx.Constraints.Max.Y), 0)
	return layout.Inset{Left: 14, Right: 14, Top: 20, Bottom: 16}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			// Brand
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 6, Bottom: 22}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return widget.Image{Src: u.logo, Fit: widget.Contain, Scale: 1}.Layout(sized(gtx, gtx.Dp(34)))
						}),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(bold(lbl(th, 17, "Syncthing", cText)).Layout),
								layout.Rigid(lbl(th, 11, "Tray "+version, cFaint).Layout),
							)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx C) D {
				return navItem(th, gtx, &u.nav[pageOverview], "Overview", pg == pageOverview, 0, cAmber)
			}),
			layout.Rigid(layout.Spacer{Height: 2}.Layout),
			layout.Rigid(func(gtx C) D {
				return navItem(th, gtx, &u.nav[pageFolders], "Folders", pg == pageFolders, u.fo.badge(snap), cAmber)
			}),
			layout.Rigid(layout.Spacer{Height: 2}.Layout),
			layout.Rigid(func(gtx C) D {
				return navItem(th, gtx, &u.nav[pageDevices], "Devices", pg == pageDevices, u.dv.badge(snap), cAmber)
			}),
			layout.Rigid(layout.Spacer{Height: 2}.Layout),
			layout.Rigid(func(gtx C) D {
				return navItem(th, gtx, &u.nav[pageConflicts], "Conflicts", pg == pageConflicts, len(snap.Conflicts), cAmber)
			}),
			layout.Rigid(layout.Spacer{Height: 2}.Layout),
			layout.Rigid(func(gtx C) D {
				return navItem(th, gtx, &u.nav[pageActivity], "Activity", pg == pageActivity, 0, cAmber)
			}),
			layout.Rigid(layout.Spacer{Height: 2}.Layout),
			layout.Rigid(func(gtx C) D {
				return navItem(th, gtx, &u.nav[pageSettings], "Settings", pg == pageSettings, 0, cAmber)
			}),
			layout.Flexed(1, layout.Spacer{}.Layout),
			layout.Rigid(func(gtx C) D { return u.themeQuickToggle(gtx) }),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			// Engine status
			layout.Rigid(func(gtx C) D { return u.engineCard(gtx, snap) }),
		)
	})
}

// themeQuickToggle is the sidebar's sun/moon: it switches to the other
// theme (saved as light or dark; Settings has "System" too).
func (u *UI) themeQuickToggle(gtx C) D {
	th := u.th
	if u.themeToggle.Clicked(gtx) {
		next := themeLight
		if paletteLight {
			next = themeDark
		}
		if err := u.a.SetTheme(next); err != nil {
			log.Println("theme:", err)
		}
	}
	return u.themeToggle.Layout(gtx, func(gtx C) D {
		bg := cSidebar
		if u.themeToggle.Hovered() {
			bg = cNavHover
		}
		return boxFull(gtx, bg, 8, 0, func(gtx C) D {
			return layout.Inset{Left: 12, Right: 10, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if paletteLight {
							return moonIcon(gtx, cMuted, bg, 16)
						}
						return sunIcon(gtx, cMuted, 16)
					}),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(func(gtx C) D {
						txt := "Light theme"
						if paletteLight {
							txt = "Dark theme"
						}
						return lbl(th, 13, txt, cMuted).Layout(gtx)
					}),
				)
			})
		})
	})
}

func (u *UI) engineCard(gtx C, snap Snapshot) D {
	th := u.th
	return boxFull(gtx, cCard, 10, 12, func(gtx C) D {
		col := overallColor(snap.Overall)
		state := "Running"
		if !snap.Running {
			state = "Not running"
		}
		p := snap.Proc
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return dot(gtx, col, 8) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(bold(lbl(th, 13, "Engine · "+state, cText)).Layout),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(oneLine(lbl(th, 11, snap.Version, cFaint)).Layout),
			layout.Rigid(func(gtx C) D {
				if snap.StartTime.IsZero() || !snap.Running {
					return D{}
				}
				return lbl(th, 11, "up "+uptime(snap.StartTime), cFaint).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				if p.PID == 0 {
					return D{}
				}
				return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(lbl(th, 12, fmt.Sprintf("CPU %.1f%%  ·  %.0f MB", p.CPUPercent, p.MemMB), cMuted).Layout),
						layout.Rigid(lbl(th, 12, fmt.Sprintf("Priority %s  ·  disk %s", p.Class, ioPrioText(p.IOPriority)), cMuted).Layout),
					)
				})
			}),
		)
	})
}

// header draws a page title, a subtitle and right-aligned actions.
func header(th *material.Theme, gtx C, title, sub string, actions ...layout.FlexChild) D {
	children := []layout.FlexChild{
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(bold(lbl(th, 24, title, cText)).Layout),
				layout.Rigid(layout.Spacer{Height: 2}.Layout),
				layout.Rigid(oneLine(lbl(th, 13, sub, cMuted)).Layout),
			)
		}),
	}
	for i, a := range actions {
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout))
		}
		children = append(children, a)
	}
	return layout.Inset{Bottom: 16}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	})
}
