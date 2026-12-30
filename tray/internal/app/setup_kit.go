package app

import (
	"image"
	"image/color"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/semantic"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// What the setup page (setup_ui.go) and the uninstall page (remove_ui.go)
// share: the two languages, the window and a few widgets. Both pages are
// Arabic where Windows is, right to left; the app itself is English.

// setupLang is the language of the two pages; true is Arabic.
type setupLang bool

const (
	langEnglish setupLang = false
	langArabic  setupLang = true
)

var pGetUserDefaultUILanguage = kernel32.NewProc("GetUserDefaultUILanguage")

// windowsLang is the language Windows itself speaks to this user.
func windowsLang() setupLang {
	id, _, _ := pGetUserDefaultUILanguage.Call()
	return setupLang(id&0x3ff == 0x01)
}

func (l setupLang) say(en, ar string) string {
	if l == langArabic {
		return ar
	}
	return en
}

// apply sets the reading direction of everything drawn with the context.
func (l setupLang) apply(gtx C) C {
	gtx.Locale = system.Locale{Language: "en", Direction: system.LTR}
	if l == langArabic {
		gtx.Locale = system.Locale{Language: "ar", Direction: system.RTL}
	}
	return gtx
}

// row lays children out from the side reading starts at. Gio's Flex always
// goes left to right, so Arabic gets them in the opposite order.
func (l setupLang) row(gtx C, children ...layout.FlexChild) D {
	if l == langArabic {
		turned := make([]layout.FlexChild, len(children))
		for i, c := range children {
			turned[len(children)-1-i] = c
		}
		children = turned
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// start is a row of things that don't fill the page: they stay at the side
// reading starts at.
func (l setupLang) start(gtx C, children ...layout.FlexChild) D {
	return l.row(gtx, append(children, layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }))...)
}

// latin draws w left to right also on an Arabic page: folders, versions.
func latin(w layout.Widget) layout.Widget {
	return func(gtx C) D { return w(langEnglish.apply(gtx)) }
}

func gapX(w unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Width: w}.Layout) }
func gapY(h unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Height: h}.Layout) }

// setupCard is a card as wide as the page.
func setupCard(w layout.Widget) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D { return boxFull(gtx, cCard, 10, 14, w) })
	})
}

func column(children ...layout.FlexChild) layout.Widget {
	return func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...) }
}

// setupHead is the icon, the title and, at the far side, the version.
func setupHead(th *material.Theme, l setupLang, logo paint.ImageOp, title, sub, far string) layout.Widget {
	return func(gtx C) D {
		return l.row(gtx,
			layout.Rigid(func(gtx C) D {
				return widget.Image{Src: logo, Fit: widget.Contain, Scale: 1}.Layout(sized(gtx, gtx.Dp(44)))
			}),
			gapX(14),
			layout.Flexed(1, column(
				layout.Rigid(bold(lbl(th, 22, title, cText)).Layout),
				layout.Rigid(lbl(th, 12.5, sub, cFaint).Layout),
			)),
			layout.Rigid(lbl(th, 12.5, far, cFaint).Layout),
		)
	}
}

// setupTick is a tick box with its words; a click on either switches it.
func setupTick(th *material.Theme, l setupLang, b *widget.Bool, words string) layout.Widget {
	return func(gtx C) D {
		return b.Layout(gtx, func(gtx C) D {
			semantic.CheckBox.Add(gtx.Ops)
			semantic.LabelOp(words).Add(gtx.Ops)
			gtx.Constraints.Min.X = 0
			return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
				return l.row(gtx,
					layout.Rigid(func(gtx C) D { return tickBox(gtx, b.Value, b.Hovered() || gtx.Focused(b)) }),
					gapX(8),
					layout.Rigid(lbl(th, 14, words, cText).Layout),
				)
			})
		})
	}
}

func tickBox(gtx C, on, near bool) D {
	s := gtx.Dp(18)
	r := gtx.Dp(4)
	size := image.Pt(s, s)
	line, in := cMuted, cCard
	if near {
		line = cAccent
	}
	if on {
		line, in = cAccent, cAccent
	}
	fillRect(gtx, line, size, r)
	b := max(1, gtx.Dp(1.5))
	inner := op.Offset(image.Pt(b, b)).Push(gtx.Ops)
	fillRect(gtx, in, image.Pt(s-2*b, s-2*b), max(1, r-b))
	inner.Pop()
	if on {
		f := float32(s)
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(f*0.25, f*0.52))
		p.LineTo(f32.Pt(f*0.43, f*0.70))
		p.LineTo(f32.Pt(f*0.76, f*0.32))
		paint.FillShape(gtx.Ops, cOnAccent, clip.Stroke{Path: p.End(), Width: f * 0.12}.Op())
	}
	return D{Size: size}
}

// checkLine is one line about this PC: a dot in col, then the words.
func checkLine(th *material.Theme, l setupLang, col color.NRGBA, words string) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
			textCol := cText
			if col != cGreen {
				textCol = hueText(col)
			}
			return l.row(gtx,
				layout.Rigid(func(gtx C) D { return dot(gtx, col, 7) }),
				gapX(10),
				layout.Flexed(1, lbl(th, 13.5, words, textCol).Layout),
			)
		})
	})
}

// runSetupWindow shows one of the two pages until it is closed. busy gives
// the work under way, if any: it is finished before the window's end is
// reported, so nothing is left half done.
func runSetupWindow(title string, set func(*app.Window), lay func(C, *app.Window) D, busy func() chan struct{}) {
	w := new(app.Window)
	set(w)
	w.Option(app.Title(title), app.Size(unit.Dp(640), unit.Dp(500)), app.MinSize(unit.Dp(520), unit.Dp(420)))
	w.Perform(system.ActionCenter)
	var ops op.Ops
	styled := false
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			set(nil)
			if done := busy(); done != nil {
				<-done
			}
			return
		case app.Win32ViewEvent:
			if e.HWND != 0 {
				go styleNativeWindow(e.HWND)
			}
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			lay(gtx, w)
			e.Frame(gtx.Ops)
			if !styled {
				styled = true
				go func() {
					if h := ownVisibleWindow(); h != 0 {
						styleNativeWindow(h)
					}
				}()
			}
		}
	}
}

// startSetupTheme gives the two pages Windows' own light or dark look.
func startSetupTheme(th *material.Theme) {
	light := readSystemLight()
	applyPalette(darkPalette)
	if light {
		applyPalette(lightPalette)
	}
	setThemePalette(th)
	setTitleBarTheme(light, cSidebar)
}
