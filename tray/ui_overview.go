package main

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"fmt"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"
)

type folderWidgets struct {
	rescan, open, pause widget.Clickable
}

type overviewPage struct {
	list          widget.List
	rescanAll     widget.Clickable
	pauseAll      widget.Clickable
	conflictsTile widget.Clickable
	devicesTile   widget.Clickable
	folders       map[string]*folderWidgets
}

func (p *overviewPage) fw(id string) *folderWidgets {
	if p.folders == nil {
		p.folders = map[string]*folderWidgets{}
	}
	w := p.folders[id]
	if w == nil {
		w = &folderWidgets{}
		p.folders[id] = w
	}
	return w
}

func (p *overviewPage) layout(gtx C, u *UI, snap Snapshot) D {
	th := u.th
	a := u.a
	run := func(f func(ctx context.Context, c *syncthing.Client) error) {
		go func() {
			c := a.getClient()
			if c == nil {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = f(ctx, c)
		}()
	}
	if p.rescanAll.Clicked(gtx) {
		run(func(ctx context.Context, c *syncthing.Client) error { return c.Rescan(ctx, "") })
	}
	if p.pauseAll.Clicked(gtx) {
		paused := snap.Overall == OverallPaused
		run(func(ctx context.Context, c *syncthing.Client) error {
			if paused {
				return c.ResumeAll(ctx)
			}
			return c.PauseAll(ctx)
		})
	}
	if p.conflictsTile.Clicked(gtx) {
		u.setPage(pageConflicts)
	}
	if p.devicesTile.Clicked(gtx) {
		u.setPage(pageDevices)
	}
	for _, f := range snap.Folders {
		w := p.fw(f.ID)
		id, path, paused := f.ID, f.Path, f.Paused
		if w.rescan.Clicked(gtx) {
			run(func(ctx context.Context, c *syncthing.Client) error { return c.Rescan(ctx, id) })
		}
		if w.open.Clicked(gtx) {
			go openPath(path)
		}
		if w.pause.Clicked(gtx) {
			run(func(ctx context.Context, c *syncthing.Client) error { return c.SetFolderPaused(ctx, id, !paused) })
		}
	}

	pauseTxt := "Pause all"
	if snap.Overall == OverallPaused {
		pauseTxt = "Resume all"
	}

	p.list.Axis = layout.Vertical
	sections := []layout.Widget{
		func(gtx C) D {
			return header(th, gtx, snap.Overall.String(), strings.TrimPrefix(snap.Detail, snap.Overall.String()+" · "),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &p.rescanAll, btnGhost, "Rescan all", snap.Running) }),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &p.pauseAll, btnGhost, pauseTxt, snap.Running) }),
			)
		},
		func(gtx C) D { return p.tiles(gtx, u, snap) },
		func(gtx C) D {
			return sectionTitle(th, gtx, "Folders", fmt.Sprintf("%d shared", len(snap.Folders)))
		},
	}
	for _, f := range snap.Folders {
		f := f
		sections = append(sections, func(gtx C) D {
			return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D { return p.folderCard(gtx, u, f, snap.Running) })
		})
	}
	sections = append(sections, func(gtx C) D {
		connected := 0
		for _, d := range snap.Devices {
			if d.Connected {
				connected++
			}
		}
		return sectionTitle(th, gtx, "Devices", fmt.Sprintf("%d of %d connected", connected, len(snap.Devices)))
	})
	for _, d := range snap.Devices {
		d := d
		sections = append(sections, func(gtx C) D {
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return deviceRow(gtx, u, d) })
		})
	}
	if !snap.Running {
		sections = append(sections, func(gtx C) D {
			return layout.Inset{Top: 20}.Layout(gtx, lbl(th, 13, "Waiting for Syncthing to start…", cMuted).Layout)
		})
	}
	return p.list.Layout(gtx, len(sections), func(gtx C, i int) D { return sections[i](gtx) })
}

func (p *overviewPage) tiles(gtx C, u *UI, snap Snapshot) D {
	th := u.th
	var files, bytes, need int64
	for _, f := range snap.Folders {
		files += f.Status.LocalFiles
		bytes += f.Status.LocalBytes
		need += f.Status.NeedFiles
	}
	connected := 0
	for _, d := range snap.Devices {
		if d.Connected {
			connected++
		}
	}
	nc := len(snap.Conflicts)
	conflictCol, conflictSub := cGreen, "nothing to review"
	if nc > 0 {
		conflictCol, conflictSub = cAmber, "click to review"
	}
	devCol := cGreen
	if connected < len(snap.Devices) {
		devCol = cAmber
	}
	needSub := "all in sync"
	if need > 0 {
		needSub = thousands(need) + " still to sync"
	}
	cpu := "-"
	cpuSub := "engine not found"
	if snap.Proc.PID != 0 {
		cpu = fmt.Sprintf("%.1f%%", snap.Proc.CPUPercent)
		cpuSub = fmt.Sprintf("%.0f MB · disk priority %s", snap.Proc.MemMB, ioPrioText(snap.Proc.IOPriority))
	}
	gap := layout.Rigid(layout.Spacer{Width: 12}.Layout)
	return layout.Flex{}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return statTile(th, gtx, "Files", thousands(files), humanBytes(bytes)+" · "+needSub, cText, nil)
		}),
		gap,
		layout.Flexed(1, func(gtx C) D {
			return statTile(th, gtx, "Devices", fmt.Sprintf("%d / %d", connected, len(snap.Devices)), "connected now", devCol, &p.devicesTile)
		}),
		gap,
		layout.Flexed(1, func(gtx C) D {
			return statTile(th, gtx, "Conflicts", fmt.Sprint(nc), conflictSub, conflictCol, &p.conflictsTile)
		}),
		gap,
		layout.Flexed(1, func(gtx C) D {
			return statTile(th, gtx, "Engine CPU", cpu, cpuSub, cAccent, nil)
		}),
	)
}

func (p *overviewPage) folderCard(gtx C, u *UI, f FolderView, running bool) D {
	th := u.th
	w := p.fw(f.ID)
	stTxt, stCol := folderStateText(f)
	pauseTxt := "Pause"
	if f.Paused {
		pauseTxt = "Resume"
	}
	return boxFull(gtx, cCard, 12, 16, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(bold(oneLine(lbl(th, 16, f.Name(), cText))).Layout),
									layout.Rigid(layout.Spacer{Width: 10}.Layout),
									layout.Rigid(func(gtx C) D { return pill(th, gtx, stCol, stTxt) }),
								)
							}),
							layout.Rigid(layout.Spacer{Height: 3}.Layout),
							layout.Rigid(func(gtx C) D {
								// The path, unless the label already is the path.
								sub := f.Path
								if strings.EqualFold(strings.TrimRight(f.Label, `\/`), strings.TrimRight(f.Path, `\/`)) {
									sub = "Folder ID " + f.ID
								}
								return oneLine(lbl(th, 12, sub, cFaint)).Layout(gtx)
							}),
						)
					}),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &w.open, btnSubtle, "Open", true) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &w.rescan, btnGhost, "Rescan", running && !f.Paused) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &w.pause, btnGhost, pauseTxt, running) }),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 12}.Layout),
			layout.Rigid(func(gtx C) D {
				col := stCol
				if col == cGreen {
					col = cAccent
				}
				return progress(gtx, f.Completion/100, col)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(func(gtx C) D {
				s := f.Status
				parts := []layout.FlexChild{
					layout.Rigid(lbl(th, 12, fmt.Sprintf("%s files · %s", thousands(s.LocalFiles), humanBytes(s.LocalBytes)), cMuted).Layout),
				}
				if s.NeedFiles > 0 || s.NeedDeletes > 0 {
					parts = append(parts,
						layout.Rigid(layout.Spacer{Width: 16}.Layout),
						layout.Rigid(lbl(th, 12, fmt.Sprintf("%s to download (%s)", thousands(s.NeedFiles+s.NeedDeletes), humanBytes(s.NeedBytes)), cAmber).Layout))
				}
				if s.Errors > 0 {
					parts = append(parts,
						layout.Rigid(layout.Spacer{Width: 16}.Layout),
						layout.Rigid(lbl(th, 12, fmt.Sprintf("%d files failed", s.Errors), cRed).Layout))
				}
				parts = append(parts,
					layout.Flexed(1, layout.Spacer{}.Layout),
					layout.Rigid(lbl(th, 12, "state changed "+ago(s.StateChanged), cFaint).Layout))
				return layout.Flex{}.Layout(gtx, parts...)
			}),
			layout.Rigid(func(gtx C) D {
				if f.Status.Error == "" {
					return D{}
				}
				return layout.Inset{Top: 8}.Layout(gtx, lbl(th, 12, f.Status.Error, cRed).Layout)
			}),
		)
	})
}

func deviceRow(gtx C, u *UI, d DeviceView) D {
	th := u.th
	stTxt, stCol := "Connected", cGreen
	switch {
	case d.Paused:
		stTxt, stCol = "Paused", cSlate
	case !d.Connected:
		stTxt, stCol = "Disconnected", cFaint
		if !d.DisconnTime.IsZero() {
			stTxt = "Disconnected " + ago(d.DisconnTime)
		}
	}
	return boxFull(gtx, cCard, 12, 14, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(bold(lbl(th, 15, d.Name, cText)).Layout),
							layout.Rigid(layout.Spacer{Width: 10}.Layout),
							layout.Rigid(func(gtx C) D { return pill(th, gtx, stCol, stTxt) }),
						)
					}),
					layout.Rigid(layout.Spacer{Height: 3}.Layout),
					layout.Rigid(func(gtx C) D {
						sub := d.ID[:min(len(d.ID), 7)]
						if d.Connected {
							sub += " · " + d.Address
							if d.Version != "" {
								sub += " · " + d.Version
							}
						}
						return oneLine(lbl(th, 12, sub, cFaint)).Layout(gtx)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D {
				if !d.Connected {
					return D{}
				}
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
					layout.Rigid(lbl(th, 12, fmt.Sprintf("↓ %s   ↑ %s", humanRate(d.InRate), humanRate(d.OutRate)), cMuted).Layout),
					layout.Rigid(layout.Spacer{Height: 3}.Layout),
					layout.Rigid(lbl(th, 12, fmt.Sprintf("%.0f%% in sync", d.Completion), cFaint).Layout),
				)
			}),
		)
	})
}
