package main

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Small widgets used by the Folders page and its editors. Only palette
// colours, so the light/dark theme applies.

// tintText is the colour for text in hue c on a tint of c (chips, tags,
// notes). With the light theme (tray-theme branch) this becomes
// hueText(c), which deepens the hue so it reads on a pale tint.
func tintText(c color.NRGBA) color.NRGBA { return c }

// onAccentText is the colour for text on a cAccent fill (cOnAccent with the
// light/dark theme).
func onAccentText() color.NRGBA { return cBg }

// choiceRow is one option of a set: a round marker, a title and a line
// saying what it means. Disabled options are greyed and can't be clicked.
func choiceRow(th *material.Theme, gtx C, clk *widget.Clickable, selected, enabled bool, title, sub string) D {
	if !enabled {
		gtx = gtx.Disabled()
	}
	return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
		return clk.Layout(gtx, func(gtx C) D {
			bg := cBg
			if selected {
				bg = tint(cAccent, cCard, 0.12)
			} else if clk.Hovered() && enabled {
				bg = cCardHi
			}
			return boxFull(gtx, bg, 10, 0, func(gtx C) D {
				return layout.Inset{Left: 12, Right: 12, Top: 9, Bottom: 9}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return radioMark(gtx, selected, enabled) }),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Flexed(1, func(gtx C) D {
							tc, sc := cText, cMuted
							if !enabled {
								tc, sc = cFaint, cFaint
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(bold(lbl(th, 14, title, tc)).Layout),
								layout.Rigid(func(gtx C) D {
									if sub == "" {
										return D{}
									}
									return lbl(th, 12, sub, sc).Layout(gtx)
								}),
							)
						}),
					)
				})
			})
		})
	})
}

func radioMark(gtx C, on, enabled bool) D {
	s := gtx.Dp(16)
	ring := cFaint
	if on {
		ring = cAccent
	}
	if !enabled {
		ring = cBorder
	}
	fillRect(gtx, ring, image.Pt(s, s), s/2)
	in := gtx.Dp(2)
	inner := s - 2*in
	st := op.Offset(image.Pt(in, in)).Push(gtx.Ops)
	fillRect(gtx, cCard, image.Pt(inner, inner), inner/2)
	st.Pop()
	if on {
		d := gtx.Dp(8)
		o := (s - d) / 2
		st := op.Offset(image.Pt(o, o)).Push(gtx.Ops)
		fillRect(gtx, cAccent, image.Pt(d, d), d/2)
		st.Pop()
	}
	return D{Size: image.Pt(s, s)}
}

// tabBar is a row of tabs; it returns the clicked one or -1.
func tabBar(th *material.Theme, gtx C, clicks []widget.Clickable, labels []string, sel int, badges []string) D {
	children := make([]layout.FlexChild, 0, len(labels))
	for i := range labels {
		i := i
		children = append(children, layout.Rigid(func(gtx C) D {
			clk := &clicks[i]
			return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D {
				return clk.Layout(gtx, func(gtx C) D {
					bg := color.NRGBA{}
					col := cMuted
					if i == sel {
						bg, col = cCardHi, cText
					} else if clk.Hovered() {
						bg = cCard
					}
					return box(gtx, bg, 8, 0, func(gtx C) D {
						return layout.Inset{Left: 14, Right: 14, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
							l := lbl(th, 14, labels[i], col)
							if i == sel {
								l = bold(l)
							}
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(l.Layout),
								layout.Rigid(func(gtx C) D {
									if i >= len(badges) || badges[i] == "" {
										return D{}
									}
									return layout.Inset{Left: 6}.Layout(gtx, lbl(th, 12, badges[i], cFaint).Layout)
								}),
							)
						})
					})
				})
			})
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// chip is a small on/off toggle with a label.
func chip(th *material.Theme, gtx C, b *widget.Bool, txt string, onCol color.NRGBA) D {
	return b.Layout(gtx, func(gtx C) D {
		bg, fg := cCardHi, cMuted
		if b.Value {
			bg, fg = tint(onCol, cCard, 0.22), tintText(onCol)
		} else if b.Hovered() {
			fg = cText
		}
		return box(gtx, bg, 9, 0, func(gtx C) D {
			return layout.Inset{Left: 9, Right: 9, Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
				mark := "○ "
				if b.Value {
					mark = "● "
				}
				l := lbl(th, 12, mark+txt, fg)
				l.Font.Weight = font.Medium
				return l.Layout(gtx)
			})
		})
	})
}

// tag is a small static label on a tinted background.
func tag(th *material.Theme, gtx C, col color.NRGBA, txt string) D {
	gtx.Constraints.Min = image.Point{}
	return box(gtx, tint(col, cCard, 0.16), 6, 0, func(gtx C) D {
		return layout.Inset{Left: 7, Right: 7, Top: 2, Bottom: 2}.Layout(gtx, bold(lbl(th, 11, txt, tintText(col))).Layout)
	})
}

// checkRow is a check box with a title and an explanation; the whole row
// is clickable.
func checkRow(th *material.Theme, gtx C, b *widget.Bool, title, sub string) D {
	return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
		return b.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return checkMark(th, gtx, b.Value, b.Hovered()) }),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(lbl(th, 14, title, cText).Layout),
						layout.Rigid(func(gtx C) D {
							if sub == "" {
								return D{}
							}
							return lbl(th, 12, sub, cFaint).Layout(gtx)
						}),
					)
				}),
			)
		})
	})
}

// checkMark draws a check box: a filled square with a tick when on.
func checkMark(th *material.Theme, gtx C, on, hover bool) D {
	s := gtx.Dp(18)
	border := cFaint
	if hover {
		border = cMuted
	}
	if on {
		fillRect(gtx, cAccent, image.Pt(s, s), gtx.Dp(4))
		layout.Center.Layout(sized(gtx, s), bold(lbl(th, 12, "✓", onAccentText())).Layout)
	} else {
		fillRect(gtx, border, image.Pt(s, s), gtx.Dp(4))
		in := gtx.Dp(2)
		st := op.Offset(image.Pt(in, in)).Push(gtx.Ops)
		fillRect(gtx, cCard, image.Pt(s-2*in, s-2*in), gtx.Dp(3))
		st.Pop()
	}
	return D{Size: image.Pt(s, s)}
}

// textInput is a one-line text box; width 0 means the full width.
func textInput(th *material.Theme, gtx C, ed *widget.Editor, hint string, width unit.Dp, mono bool) D {
	ed.SingleLine = true
	if width > 0 {
		w := gtx.Dp(width)
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
	} else {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
	}
	return box(gtx, cBg, 8, 0, func(gtx C) D {
		return layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			e := material.Editor(th, ed, hint)
			e.Color, e.HintColor, e.TextSize = cText, cFaint, unit.Sp(13)
			if mono {
				e.Font.Typeface = monoFont
			}
			if ed.ReadOnly {
				e.Color = cMuted
			}
			return e.Layout(gtx)
		})
	})
}

// labelled puts a caption above a widget, with an optional hint below.
func labelled(th *material.Theme, gtx C, caption, hint string, w layout.Widget) D {
	return layout.Inset{Top: 6, Bottom: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(lbl(th, 13, caption, cText).Layout),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(w),
			layout.Rigid(func(gtx C) D {
				if hint == "" {
					return D{}
				}
				return layout.Inset{Top: 4}.Layout(gtx, lbl(th, 12, hint, cFaint).Layout)
			}),
		)
	})
}

// note is a tinted box with a message (info, warning or error colour).
func note(th *material.Theme, gtx C, col color.NRGBA, txt string) D {
	return boxFull(gtx, tint(col, cCard, 0.12), 8, 10, func(gtx C) D {
		return lbl(th, 13, txt, tintText(col)).Layout(gtx)
	})
}

// submitted drains an editor's events and reports whether Enter was pressed.
func submitted(gtx C, ed *widget.Editor) bool {
	sub := false
	for {
		ev, ok := ed.Update(gtx)
		if !ok {
			return sub
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			sub = true
		}
	}
}

// rowGap is vertical space between rows.
func rowGap(h unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Height: h}.Layout) }
