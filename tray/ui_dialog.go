package main

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// dialog is the one modal used by every page (add folder, add device, accept
// a device, confirm a removal...): a dimmed backdrop over the page that
// swallows clicks, and a centred card with a title, a body and buttons on the
// right. Lay it out last in the page's layout; it is drawn above everything
// else in the page. Keep a dialog per purpose in the page struct and an
// "open" flag of the page's own.
type dialog struct {
	backdrop widget.Clickable
}

// Layout draws the dialog. width is the card's width; actions are the
// buttons (usually from button()), laid out right-aligned in order.
func (d *dialog) Layout(gtx C, th *material.Theme, title string, width unit.Dp, body layout.Widget, actions ...layout.Widget) D {
	macro := op.Record(gtx.Ops)
	full := gtx.Constraints.Max
	gtx.Constraints.Min = full
	fillRect(gtx, rgba(0x000000, 0x9a), full, 0)
	d.backdrop.Layout(gtx, func(gtx C) D { return D{Size: full} })
	layout.Center.Layout(gtx, func(gtx C) D {
		w := min(gtx.Dp(width), full.X-gtx.Dp(32))
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
		gtx.Constraints.Min.Y = 0
		return box(gtx, cCard, 14, 22, func(gtx C) D {
			children := []layout.FlexChild{
				layout.Rigid(bold(lbl(th, 18, title, cText)).Layout),
				layout.Rigid(layout.Spacer{Height: 14}.Layout),
				layout.Rigid(body),
			}
			if len(actions) > 0 {
				btns := []layout.FlexChild{layout.Flexed(1, layout.Spacer{}.Layout)}
				for i, a := range actions {
					if i > 0 {
						btns = append(btns, layout.Rigid(layout.Spacer{Width: 8}.Layout))
					}
					btns = append(btns, layout.Rigid(a))
				}
				children = append(children,
					layout.Rigid(layout.Spacer{Height: 20}.Layout),
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx, btns...)
					}),
				)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		})
	})
	op.Defer(gtx.Ops, macro.Stop())
	return D{Size: image.Point{}}
}
