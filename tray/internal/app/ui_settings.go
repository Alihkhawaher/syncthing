package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type settingsPage struct {
	mu        sync.Mutex
	loaded    bool
	autostart widget.Bool
	autoKnown bool
	lastAuto  bool

	notifyConflicts, notifyErrors, notifyDevices widget.Bool
	startSyncthing                               widget.Bool

	exePath, homePath, env, notifyHours widget.Editor
	list                                widget.List

	save, restart, web, logs, stlog widget.Clickable
	site, source                    widget.Clickable
	theme                           [3]widget.Clickable // System, Light, Dark
	status                          string
	statErr                         bool
}

func (p *settingsPage) load(a *trayApp) {
	s := a.Settings()
	p.notifyConflicts.Value = s.NotifyConflicts
	p.notifyErrors.Value = s.NotifyErrors
	p.notifyDevices.Value = s.NotifyDevices
	p.startSyncthing.Value = s.StartSyncthing
	p.exePath.SingleLine, p.homePath.SingleLine, p.notifyHours.SingleLine = true, true, true
	p.notifyHours.SetText(strconv.FormatFloat(s.NotifyEveryHours, 'f', -1, 64))
	p.exePath.SetText(s.SyncthingPath)
	p.homePath.SetText(s.SyncthingHome)
	p.env.SetText(strings.TrimSpace(s.envText()))
	p.status = ""
	p.loaded = true
	if a.demo {
		p.autostart.Value, p.lastAuto, p.autoKnown = true, true, true
		return
	}
	// Reading the start-up entry is quick, but keep it off the UI thread.
	go func() {
		on := autostartEnabled()
		p.mu.Lock()
		p.autostart.Value, p.lastAuto, p.autoKnown = on, on, true
		p.mu.Unlock()
		a.ui.Invalidate()
	}()
}

func (p *settingsPage) setStatus(msg string, isErr bool) {
	p.mu.Lock()
	p.status, p.statErr = msg, isErr
	p.mu.Unlock()
}

func (p *settingsPage) layout(gtx C, u *UI, snap Snapshot) D {
	th := u.th
	a := u.a
	if !p.loaded {
		p.load(a)
	}

	p.mu.Lock()
	autoChanged := p.autoKnown && p.autostart.Value != p.lastAuto
	want := p.autostart.Value
	p.mu.Unlock()
	if autoChanged {
		p.mu.Lock()
		p.lastAuto = want
		p.mu.Unlock()
		exe, _ := os.Executable()
		go func() {
			if err := setAutostart(want, exe); err != nil {
				p.setStatus("Start with Windows: "+err.Error(), true)
			} else if want {
				p.setStatus(appName+" will start when you sign in to Windows.", false)
			} else {
				p.setStatus(appName+" will no longer start with Windows.", false)
			}
			u.Invalidate()
		}()
	}

	if p.save.Clicked(gtx) {
		s := a.Settings()
		old := s
		s.NotifyConflicts, s.NotifyErrors, s.NotifyDevices = p.notifyConflicts.Value, p.notifyErrors.Value, p.notifyDevices.Value
		s.StartSyncthing = p.startSyncthing.Value
		s.SyncthingPath = strings.TrimSpace(p.exePath.Text())
		s.SyncthingHome = strings.TrimSpace(p.homePath.Text())
		s.Env = parseEnvText(p.env.Text())
		hours, herr := strconv.ParseFloat(strings.TrimSpace(p.notifyHours.Text()), 64)
		if herr == nil && hours >= 0 {
			s.NotifyEveryHours = hours
		}
		if herr != nil || hours < 0 {
			p.setStatus("Notifications: enter a number of hours, e.g. 24 (0 means no limit). Nothing was saved.", true)
		} else if err := a.SetSettings(s); err != nil {
			p.setStatus("Could not save: "+err.Error(), true)
		} else if s.SyncthingPath != old.SyncthingPath || s.SyncthingHome != old.SyncthingHome || s.envText() != old.envText() {
			p.setStatus("Saved. Restart Syncthing to use the new engine settings.", false)
		} else {
			p.setStatus("Saved.", false)
		}
	}
	if p.restart.Clicked(gtx) {
		a.RestartSyncthing()
		p.setStatus("Restarting Syncthing…", false)
	}
	if p.web.Clicked(gtx) {
		if c := a.getClient(); c != nil {
			go openPath(c.WebURL())
		}
	}
	if p.logs.Clicked(gtx) {
		go openPath(logsDir())
	}
	if p.stlog.Clicked(gtx) {
		go openPath(filepath.Join(logsDir(), "syncthing.log"))
	}

	p.list.Axis = layout.Vertical
	sections := []layout.Widget{
		func(gtx C) D {
			where := dataDir()
			if a.demo {
				where = `D:\Apps\syncthing\local\MY-PC`
			}
			return header(th, gtx, "Settings", "This PC's settings and logs: "+where)
		},
		func(gtx C) D {
			return card(th, gtx, "General", func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						p.mu.Lock()
						known := p.autoKnown
						p.mu.Unlock()
						if !known {
							return toggleRow(th, gtx, &p.autostart, "Start with Windows", "Checking…", false)
						}
						return toggleRow(th, gtx, &p.autostart, "Start with Windows", "Starts when you sign in (your user's start-up list; no admin rights needed).", true)
					}),
					layout.Rigid(func(gtx C) D {
						return toggleRow(th, gtx, &p.startSyncthing, "Run Syncthing", "Start Syncthing with the tray and restart it if it stops. Off: only show a Syncthing that is already running.", true)
					}),
				)
			})
		},
		func(gtx C) D {
			return card(th, gtx, "Appearance", func(gtx C) D {
				return p.themeRow(gtx, u)
			})
		},
		func(gtx C) D {
			return card(th, gtx, "Notifications", func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return toggleRow(th, gtx, &p.notifyConflicts, "New conflicts", "When both devices changed the same file.", true)
					}),
					layout.Rigid(func(gtx C) D {
						return toggleRow(th, gtx, &p.notifyErrors, "Sync errors", "Files that could not be synced, and Syncthing stopping unexpectedly.", true)
					}),
					layout.Rigid(func(gtx C) D {
						return toggleRow(th, gtx, &p.notifyDevices, "Device disconnected", "Only after it has been away for 2 minutes.", true)
					}),
					layout.Rigid(func(gtx C) D {
						return numberRow(th, gtx, &p.notifyHours, "At most one notification every", "hours",
							"Shared by all kinds. Whatever is held back stays visible on the tray icon and in this window. 0 = no limit.")
					}),
				)
			})
		},
		func(gtx C) D {
			return card(th, gtx, "Engine", func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return field(th, gtx, "Syncthing program", "Empty: syncthing.exe next to sttray.exe", &p.exePath, false)
					}),
					layout.Rigid(func(gtx C) D {
						return field(th, gtx, "Syncthing configuration folder", "Empty: %LOCALAPPDATA%\\Syncthing", &p.homePath, false)
					}),
					layout.Rigid(func(gtx C) D {
						return field(th, gtx, "Environment (one KEY=VALUE per line)",
							"STUSNJOURNAL=1 uses the NTFS change journal · GOMAXPROCS caps the cores · STIOPRIORITY=verylow|low|normal", &p.env, true)
					}),
				)
			})
		},
		func(gtx C) D { return p.about(th, gtx, a.demo) },
		func(gtx C) D {
			return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return button(th, gtx, &p.save, btnPrimary, "Save", true) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &p.restart, btnGhost, "Restart Syncthing", true) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &p.web, btnGhost, "Syncthing web settings", snap.Running) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &p.stlog, btnSubtle, "Syncthing log", true) }),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &p.logs, btnSubtle, "Logs folder", true) }),
				)
			})
		},
		func(gtx C) D {
			p.mu.Lock()
			msg, isErr := p.status, p.statErr
			p.mu.Unlock()
			if msg == "" {
				return D{}
			}
			col := cAccent
			if isErr {
				col = cRedText
			}
			return layout.Inset{Top: 12}.Layout(gtx, lbl(th, 13, msg, col).Layout)
		},
	}
	return p.list.Layout(gtx, len(sections), func(gtx C, i int) D { return sections[i](gtx) })
}

// about says who made the program and what it is built on.
func (p *settingsPage) about(th *material.Theme, gtx C, demo bool) D {
	for _, x := range []struct {
		b   *widget.Clickable
		url string
	}{{&p.site, appSite}, {&p.source, appSource}} {
		if x.b.Clicked(gtx) && !demo {
			go func() { _ = openPath(x.url) }()
		}
	}
	return card(th, gtx, "About", func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(lbl(th, 14, appName+" "+version+", by "+appMaker, cText).Layout),
			rowGap(4),
			layout.Rigid(lbl(th, 12, appCredit, cFaint).Layout),
			rowGap(10),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return button(th, gtx, &p.site, btnSubtle, "technlov.com", true) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &p.source, btnSubtle, "Source code", true) }),
				)
			}),
		)
	})
}

var themeChoices = [3]string{themeSystem, themeLight, themeDark}

// themeRow is the three-way theme choice. Unlike the switches around it, it
// applies and saves at once, without Save: the change is plain to see, so it
// should not wait for a button.
func (p *settingsPage) themeRow(gtx C, u *UI) D {
	th := u.th
	cur := normalizeTheme(u.a.Settings().Theme)
	selected := 0
	for i, t := range themeChoices {
		if t == cur {
			selected = i
		}
	}
	sub := "Follows Windows' app mode (Settings › Personalization › Colors), and changes with it."
	switch cur {
	case themeLight:
		sub = "Always light."
	case themeDark:
		sub = "Always dark."
	}
	return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(lbl(th, 14, "Theme", cText).Layout),
					layout.Rigid(lbl(th, 12, sub, cFaint).Layout),
				)
			}),
			layout.Rigid(func(gtx C) D {
				dims, clicked := choicePills(th, gtx, p.theme[:], []string{"System", "Light", "Dark"}, selected)
				if clicked >= 0 && themeChoices[clicked] != cur {
					if err := u.a.SetTheme(themeChoices[clicked]); err != nil {
						p.setStatus("Could not save the theme: "+err.Error(), true)
					}
				}
				return dims
			}),
		)
	})
}

func card(th *material.Theme, gtx C, title string, w layout.Widget) D {
	return layout.Inset{Bottom: 14}.Layout(gtx, func(gtx C) D {
		return boxFull(gtx, cCard, 12, 18, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(bold(lbl(th, 15, title, cText)).Layout),
				layout.Rigid(layout.Spacer{Height: 10}.Layout),
				layout.Rigid(w),
			)
		})
	})
}

func toggleRow(th *material.Theme, gtx C, b *widget.Bool, title, sub string, enabled bool) D {
	return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(lbl(th, 14, title, cText).Layout),
					layout.Rigid(lbl(th, 12, sub, cFaint).Layout),
				)
			}),
			layout.Rigid(func(gtx C) D {
				if !enabled {
					gtx = gtx.Disabled()
				}
				sw := material.Switch(th, b, title)
				sw.Color.Enabled, sw.Color.Disabled, sw.Color.Track = cAccent, cFaint, cBorder
				return sw.Layout(gtx)
			}),
		)
	})
}

// numberRow is "<title> [ n ] <unit>" with an explanation underneath.
func numberRow(th *material.Theme, gtx C, ed *widget.Editor, title, unitTxt, sub string) D {
	return layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(lbl(th, 14, title, cText).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(64), gtx.Dp(64)
						return box(gtx, cBg, 6, 6, func(gtx C) D {
							e := material.Editor(th, ed, "24")
							e.Color, e.HintColor, e.TextSize = cText, cFaint, unit.Sp(14)
							return e.Layout(gtx)
						})
					}),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(lbl(th, 14, unitTxt, cText).Layout),
				)
			}),
			layout.Rigid(lbl(th, 12, sub, cFaint).Layout),
		)
	})
}

func field(th *material.Theme, gtx C, title, hint string, ed *widget.Editor, multi bool) D {
	return layout.Inset{Top: 6, Bottom: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(lbl(th, 13, title, cText).Layout),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				return boxFull(gtx, cBg, 8, 10, func(gtx C) D {
					if multi {
						gtx.Constraints.Min.Y = gtx.Dp(70)
					}
					e := material.Editor(th, ed, hint)
					e.Color, e.HintColor, e.TextSize = cText, cFaint, unit.Sp(13)
					if multi {
						e.Font.Typeface = monoFont
					}
					return e.Layout(gtx)
				})
			}),
			layout.Rigid(func(gtx C) D {
				if !multi {
					return D{}
				}
				return layout.Inset{Top: 4}.Layout(gtx, lbl(th, 11, hint, cFaint).Layout)
			}),
		)
	})
}
