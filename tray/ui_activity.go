package main

import (
	"fmt"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type activityPage struct {
	list widget.List
}

func (p *activityPage) layout(gtx C, u *UI, snap Snapshot) D {
	th := u.th
	p.list.Axis = layout.Vertical
	acts := snap.Activity
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return header(th, gtx, "Activity", fmt.Sprintf("The last %d changes since this window's app started", len(acts)))
		}),
		layout.Flexed(1, func(gtx C) D {
			if len(acts) == 0 {
				return layout.Center.Layout(gtx, lbl(th, 13, "No changes yet. Files synced or changed will appear here.", cMuted).Layout)
			}
			return box(gtx, cCard, 12, 0, func(gtx C) D {
				gtx.Constraints.Min = gtx.Constraints.Max
				return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
					return material.List(th, &p.list).Layout(gtx, len(acts), func(gtx C, i int) D {
						a := acts[len(acts)-1-i] // newest first
						col := cMuted
						switch {
						case a.Error != "":
							col = cRed
						case strings.HasPrefix(a.Kind, "synced"):
							col = cGreen
						case strings.Contains(a.Kind, "deleted"):
							col = cAmber
						case strings.Contains(a.Kind, "remotely"):
							col = cBlue
						case strings.Contains(a.Kind, "here"):
							col = cAccent
						}
						kind := a.Kind
						if a.Error != "" {
							kind = "failed"
						}
						return layout.Inset{Left: 8, Right: 8, Top: 5, Bottom: 5}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(70), gtx.Dp(70)
									return lbl(th, 12, a.Time.Local().Format("15:04:05"), cFaint).Layout(gtx)
								}),
								layout.Rigid(func(gtx C) D {
									gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(170), gtx.Dp(170)
									return pill(th, gtx, col, kind)
								}),
								layout.Rigid(func(gtx C) D {
									gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(140), gtx.Dp(140)
									return oneLine(lbl(th, 12, a.Folder, cMuted)).Layout(gtx)
								}),
								layout.Flexed(1, func(gtx C) D {
									txt := a.Path
									if a.Error != "" {
										txt += "  —  " + a.Error
									}
									return oneLine(lbl(th, 13, txt, cText)).Layout(gtx)
								}),
							)
						})
					})
				})
			})
		}),
	)
}
