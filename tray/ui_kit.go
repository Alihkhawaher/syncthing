package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// The palette: every colour the window uses, by role. Pages use only these
// names, never colour literals, so switching the theme (applyPalette) changes
// every page at once. They are read and written only on the window's own
// goroutine (UI.syncTheme applies a new theme at the start of a frame).
var (
	cBg        color.NRGBA // the page behind the cards
	cSidebar   color.NRGBA // the sidebar, and the title bar on Windows 11
	cCard      color.NRGBA // cards, rows, dialogs
	cCardHi    color.NRGBA // the selected row or page, ghost buttons
	cNavHover  color.NRGBA // a sidebar entry under the mouse
	cHover     color.NRGBA // a row under the mouse (between cCard and cCardHi)
	cBorder    color.NRGBA // lines, empty progress bars, switch tracks
	cText      color.NRGBA // main text
	cMuted     color.NRGBA // secondary text
	cFaint     color.NRGBA // captions, hints, disabled text
	cAccent    color.NRGBA // the brand teal: primary buttons, the selected page
	cOnAccent  color.NRGBA // text on cAccent
	cGreen     color.NRGBA // up to date
	cBlue      color.NRGBA // syncing, from other devices
	cSky       color.NRGBA // scanning
	cAmber     color.NRGBA // waiting, conflicts
	cOnAmber   color.NRGBA // text on cAmber (the sidebar's count badges)
	cRed       color.NRGBA // errors
	cRedText   color.NRGBA // longer error text, danger buttons, removed lines
	cGreenText color.NRGBA // added lines
	cSlate     color.NRGBA // paused
	cAddBg     color.NRGBA // an added line in a comparison
	cDelBg     color.NRGBA // a removed line in a comparison
	cScrim     color.NRGBA // the dimmed backdrop behind a dialog
)

// palette is one theme's values for the colours above.
type palette struct {
	Light                                                     bool
	Bg, Sidebar, Card, CardHi, NavHover, Hover, Border        color.NRGBA
	Text, Muted, Faint, Accent, OnAccent                      color.NRGBA
	Green, Blue, Sky, Amber, OnAmber, Red, RedText, GreenText color.NRGBA
	Slate, Scrim                                              color.NRGBA
}

// darkPalette: a calm dark theme (the original look).
var darkPalette = palette{
	Bg:        rgb(0x0D1218),
	Sidebar:   rgb(0x091017),
	Card:      rgb(0x141C25),
	CardHi:    rgb(0x1A2430),
	NavHover:  rgb(0x131C26), // tint(CardHi, Sidebar, 0.6), as before themes
	Hover:     rgb(0x172029),
	Border:    rgb(0x22303F),
	Text:      rgb(0xE6EDF3),
	Muted:     rgb(0x8B98A7),
	Faint:     rgb(0x5B6878),
	Accent:    rgb(0x2DD4BF),
	OnAccent:  rgb(0x042F2E),
	Green:     rgb(0x22C55E),
	Blue:      rgb(0x3B82F6),
	Sky:       rgb(0x0EA5E9),
	Amber:     rgb(0xF59E0B),
	OnAmber:   rgb(0x1C1100),
	Red:       rgb(0xEF4444),
	RedText:   rgb(0xFCA5A5),
	GreenText: rgb(0x86EFAC),
	Slate:     rgb(0x94A3B8),
	Scrim:     rgba(0x000000, 0x9A),
}

// lightPalette: the same calm layout on white cards over a cool grey page.
// The hues are the dark theme's, one or two steps deeper so that text in
// them reads on white cards (at least 4.5:1). On tinted or grey backgrounds
// (pills, tooltips, chips) hue text goes through hueText, which deepens it
// further. theme_test.go checks these pairs.
var lightPalette = palette{
	Light:     true,
	Bg:        rgb(0xF2F4F7),
	Sidebar:   rgb(0xE8ECF1),
	Card:      rgb(0xFFFFFF),
	CardHi:    rgb(0xD3DBE5),
	NavHover:  rgb(0xDCE2EA),
	Hover:     rgb(0xEEF2F6),
	Border:    rgb(0xD3DAE3),
	Text:      rgb(0x16202B),
	Muted:     rgb(0x4A5767),
	Faint:     rgb(0x657080),
	Accent:    rgb(0x0F766E),
	OnAccent:  rgb(0xFFFFFF),
	Green:     rgb(0x15803D),
	Blue:      rgb(0x2563EB),
	Sky:       rgb(0x0369A1),
	Amber:     rgb(0xB45309),
	OnAmber:   rgb(0xFFFFFF),
	Red:       rgb(0xDC2626),
	RedText:   rgb(0xB91C1C),
	GreenText: rgb(0x166534),
	Slate:     rgb(0x5E6B7D),
	Scrim:     rgba(0x0B1220, 0x70),
}

// paletteLight is the theme applied now.
var paletteLight bool

func init() { applyPalette(darkPalette) }

// applyPalette makes p the window's colours. Call it on the window's
// goroutine only (or before the window exists).
func applyPalette(p palette) {
	cBg, cSidebar, cCard, cCardHi, cNavHover, cHover, cBorder = p.Bg, p.Sidebar, p.Card, p.CardHi, p.NavHover, p.Hover, p.Border
	cText, cMuted, cFaint, cAccent, cOnAccent = p.Text, p.Muted, p.Faint, p.Accent, p.OnAccent
	cGreen, cBlue, cSky, cAmber, cOnAmber = p.Green, p.Blue, p.Sky, p.Amber, p.OnAmber
	cRed, cRedText, cGreenText, cSlate, cScrim = p.Red, p.RedText, p.GreenText, p.Slate, p.Scrim
	cAddBg = tint(cGreen, cCard, 0.14)
	cDelBg = tint(cRed, cCard, 0.14)
	if p.Light {
		// Deeper hues tint more strongly on white; keep the rows as quiet.
		cAddBg = tint(cGreen, cCard, 0.10)
		cDelBg = tint(cRed, cCard, 0.09)
	}
	paletteLight = p.Light
}

// hueText is a status hue for text on a tinted or grey background (a pill,
// a tooltip, a selected chip). In the light theme the hue is mixed 30%
// towards the text colour, so that it still reads at 4.5:1 there; the dark
// theme uses the hue as it is.
func hueText(c color.NRGBA) color.NRGBA {
	if paletteLight {
		return tint(c, cText, 0.7)
	}
	return c
}

// dangerBg is the background of a danger button.
func dangerBg() color.NRGBA {
	if paletteLight {
		return tint(cRed, cBg, 0.12)
	}
	return tint(cRed, cBg, 0.2)
}

// setThemePalette points a material theme at the current palette.
func setThemePalette(th *material.Theme) {
	th.Palette = material.Palette{Bg: cBg, Fg: cText, ContrastBg: cAccent, ContrastFg: cOnAccent}
}

// tint mixes c over bg in sRGB and returns an opaque colour. Gio blends
// translucent colours in linear light, which makes a 15% tint look like 40%,
// so tints are precomputed instead.
func tint(c, bg color.NRGBA, amount float64) color.NRGBA {
	mix := func(a, b uint8) uint8 { return uint8(math.Round(float64(b) + (float64(a)-float64(b))*amount)) }
	return color.NRGBA{mix(c.R, bg.R), mix(c.G, bg.G), mix(c.B, bg.B), 0xFF}
}

const (
	uiFont   = "Segoe UI Variable Text, Segoe UI, Go"
	monoFont = "Cascadia Mono, Consolas, Go Mono"
)

func rgb(v uint32) color.NRGBA {
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xFF}
}

func rgba(v uint32, a uint8) color.NRGBA {
	c := rgb(v)
	c.A = a
	return c
}

func newTheme() *material.Theme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper() // system fonts too: Segoe UI, Arabic, emoji
	th.Face = uiFont
	th.TextSize = unit.Sp(14)
	setThemePalette(th)
	return th
}

// --- text ---

func lbl(th *material.Theme, size float32, txt string, col color.NRGBA) material.LabelStyle {
	l := material.Label(th, unit.Sp(size), txt)
	l.Color = col
	return l
}

func bold(l material.LabelStyle) material.LabelStyle {
	l.Font.Weight = font.SemiBold
	return l
}

func oneLine(l material.LabelStyle) material.LabelStyle {
	l.MaxLines = 1
	return l
}

// --- boxes ---

// box draws w on a rounded background.
func box(gtx C, bg color.NRGBA, radius, pad unit.Dp, w layout.Widget) D {
	macro := op.Record(gtx.Ops)
	dims := layout.UniformInset(pad).Layout(gtx, w)
	call := macro.Stop()
	rr := gtx.Dp(radius)
	defer clip.UniformRRect(image.Rectangle{Max: dims.Size}, rr).Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, bg)
	call.Add(gtx.Ops)
	return dims
}

// boxFull is box stretched to the full available width.
func boxFull(gtx C, bg color.NRGBA, radius, pad unit.Dp, w layout.Widget) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return box(gtx, bg, radius, pad, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return w(gtx)
	})
}

func fillRect(gtx C, col color.NRGBA, size image.Point, radius int) {
	defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, col)
}

func dot(gtx C, col color.NRGBA, d unit.Dp) D {
	s := gtx.Dp(d)
	fillRect(gtx, col, image.Pt(s, s), s/2)
	return D{Size: image.Pt(s, s)}
}

// pill is a small rounded label with a coloured dot.
func pill(th *material.Theme, gtx C, col color.NRGBA, txt string) D {
	bg := tint(col, cCard, 0.16)
	gtx.Constraints.Min = image.Point{} // as wide as its text, not its column
	return box(gtx, bg, 10, 0, func(gtx C) D {
		return layout.Inset{Left: 8, Right: 10, Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return dot(gtx, col, 7) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(func(gtx C) D { return bold(lbl(th, 12, txt, hueText(col))).Layout(gtx) }),
			)
		})
	})
}

// progress draws a thin bar.
func progress(gtx C, frac float64, col color.NRGBA) D {
	w, h := gtx.Constraints.Max.X, gtx.Dp(5)
	fillRect(gtx, cBorder, image.Pt(w, h), h/2)
	fw := int(math.Round(float64(w) * min(1, max(0, frac))))
	if fw > 0 {
		fillRect(gtx, col, image.Pt(fw, h), h/2)
	}
	return D{Size: image.Pt(w, h)}
}

// --- buttons ---

type btnKind int

const (
	btnPrimary btnKind = iota
	btnGhost
	btnDanger
	btnSubtle
)

func button(th *material.Theme, gtx C, clk *widget.Clickable, kind btnKind, txt string, enabled bool) D {
	b := material.Button(th, clk, txt)
	b.CornerRadius = 8
	b.TextSize = unit.Sp(13)
	b.Font.Weight = font.SemiBold
	b.Inset = layout.Inset{Top: 7, Bottom: 7, Left: 14, Right: 14}
	switch kind {
	case btnPrimary:
		b.Background, b.Color = cAccent, cOnAccent
	case btnGhost:
		b.Background, b.Color = cCardHi, cText
	case btnDanger:
		b.Background, b.Color = dangerBg(), cRedText
	case btnSubtle:
		b.Background, b.Color = color.NRGBA{}, cMuted
	}
	if !enabled {
		if b.Background.A != 0 {
			b.Background = tint(b.Background, cBg, 0.35)
		}
		b.Color = cFaint
		gtx = gtx.Disabled()
	}
	return b.Layout(gtx)
}

// navItem is a sidebar entry.
func navItem(th *material.Theme, gtx C, clk *widget.Clickable, txt string, active bool, badge int, badgeCol color.NRGBA) D {
	return clk.Layout(gtx, func(gtx C) D {
		bg := color.NRGBA{}
		if active {
			bg = cCardHi
		} else if clk.Hovered() {
			bg = cNavHover
		}
		return boxFull(gtx, bg, 8, 0, func(gtx C) D {
			return layout.Inset{Left: 12, Right: 10, Top: 9, Bottom: 9}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						col := cAccent
						if !active {
							col = color.NRGBA{}
						}
						return dot(gtx, col, 6)
					}),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(1, func(gtx C) D {
						col := cMuted
						if active {
							col = cText
						}
						l := lbl(th, 14, txt, col)
						if active {
							l = bold(l)
						}
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						if badge <= 0 {
							return D{}
						}
						return box(gtx, badgeCol, 9, 0, func(gtx C) D {
							return layout.Inset{Left: 7, Right: 7, Top: 1, Bottom: 1}.Layout(gtx,
								bold(lbl(th, 11, fmt.Sprint(badge), cOnAmber)).Layout)
						})
					}),
				)
			})
		})
	})
}

// statTile is a number with a caption.
func statTile(th *material.Theme, gtx C, caption, value, sub string, col color.NRGBA, clk *widget.Clickable) D {
	content := func(gtx C) D {
		bg := cCard
		if clk != nil && clk.Hovered() {
			bg = cCardHi
		}
		return boxFull(gtx, bg, 12, 16, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(lbl(th, 12, strings.ToUpper(caption), cMuted).Layout),
				layout.Rigid(layout.Spacer{Height: 6}.Layout),
				layout.Rigid(bold(oneLine(lbl(th, 22, value, col))).Layout),
				layout.Rigid(layout.Spacer{Height: 2}.Layout),
				layout.Rigid(oneLine(lbl(th, 12, sub, cFaint)).Layout),
			)
		})
	}
	if clk != nil {
		return clk.Layout(gtx, content)
	}
	return content(gtx)
}

func sectionTitle(th *material.Theme, gtx C, txt, sub string) D {
	return layout.Inset{Top: 18, Bottom: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
			layout.Rigid(bold(lbl(th, 15, txt, cText)).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(lbl(th, 12, sub, cFaint).Layout),
		)
	})
}

// --- formatting ---

func humanBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func humanRate(bps float64) string {
	if bps < 1 {
		return "0 B/s"
	}
	return humanBytes(int64(bps)) + "/s"
}

func thousands(n int64) string {
	s := fmt.Sprint(n)
	if n < 0 {
		return s
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func ago(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
	return t.Format("2 Jan 2006")
}

func shortTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	if time.Since(t) < 24*time.Hour && t.Day() == time.Now().Day() {
		return "today " + t.Format("15:04")
	}
	if t.Year() == time.Now().Year() {
		return t.Format("2 Jan 15:04")
	}
	return t.Format("2 Jan 2006 15:04")
}

func uptime(start time.Time) string {
	if start.IsZero() {
		return ""
	}
	d := time.Since(start)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

func folderStateText(f FolderView) (string, color.NRGBA) {
	if f.Paused {
		return "Paused", cSlate
	}
	st := f.Status.State
	switch {
	case st == "error" || f.Status.Error != "":
		return "Error", cRed
	case f.Status.Errors > 0:
		return fmt.Sprintf("%d failed", f.Status.Errors), cRed
	case st == "syncing":
		return fmt.Sprintf("Syncing %.0f%%", f.Completion), cBlue
	case st == "sync-preparing" || st == "sync-waiting":
		return "Preparing to sync", cBlue
	case st == "scanning":
		return "Scanning", cSky
	case st == "scan-waiting":
		return "Waiting to scan", cSky
	case st == "cleaning" || st == "clean-waiting":
		return "Cleaning", cSky
	case f.Status.NeedFiles > 0:
		return fmt.Sprintf("%s to sync", thousands(f.Status.NeedFiles)), cAmber
	}
	return "Up to date", cGreen
}

func overallColor(o Overall) color.NRGBA {
	switch o {
	case OverallIdle:
		return cGreen
	case OverallSyncing:
		return cBlue
	case OverallScanning:
		return cSky
	case OverallPaused:
		return cSlate
	case OverallError:
		return cRed
	}
	return cFaint
}

func ioPrioText(p int) string {
	switch p {
	case 0:
		return "very low"
	case 1:
		return "low"
	case 2:
		return "normal"
	case 3:
		return "high"
	}
	return "?"
}

// sized constrains gtx to an exact square of px pixels.
func sized(gtx C, px int) C {
	gtx.Constraints = layout.Exact(image.Pt(px, px))
	return gtx
}

// --- theme controls ---

// choicePills is a row of mutually exclusive options (the theme: System,
// Light, Dark), styled like the Activity page's filters. It returns the
// option clicked this frame, or -1.
func choicePills(th *material.Theme, gtx C, clks []widget.Clickable, names []string, selected int) (D, int) {
	clicked := -1
	var children []layout.FlexChild
	for i := range names {
		if clks[i].Clicked(gtx) {
			clicked = i
		}
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 6}.Layout))
		}
		children = append(children, layout.Rigid(func(gtx C) D {
			active := i == selected
			return clks[i].Layout(gtx, func(gtx C) D {
				bg, fg := cBg, cMuted
				switch {
				case active:
					bg, fg = tint(cAccent, cCard, 0.22), cText
				case clks[i].Hovered():
					bg = cCardHi
				}
				return box(gtx, bg, 16, 0, func(gtx C) D {
					return layout.Inset{Left: 14, Right: 14, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
						l := lbl(th, 13, names[i], fg)
						if active {
							l = bold(l)
						}
						return l.Layout(gtx)
					})
				})
			})
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...), clicked
}

// sunIcon draws a sun (a disc and eight rays) in a square of size dp.
func sunIcon(gtx C, col color.NRGBA, size unit.Dp) D {
	s := float32(gtx.Dp(size))
	c := f32.Pt(s/2, s/2)
	r := s * 0.2
	disc := image.Rect(int(c.X-r+0.5), int(c.Y-r+0.5), int(c.X+r+0.5), int(c.Y+r+0.5))
	paint.FillShape(gtx.Ops, col, clip.Ellipse(disc).Op(gtx.Ops))
	var p clip.Path
	p.Begin(gtx.Ops)
	for i := range 8 {
		a := float64(i) * math.Pi / 4
		dx, dy := float32(math.Cos(a)), float32(math.Sin(a))
		p.MoveTo(f32.Pt(c.X+dx*s*0.32, c.Y+dy*s*0.32))
		p.LineTo(f32.Pt(c.X+dx*s*0.46, c.Y+dy*s*0.46))
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: max(1, s*0.09)}.Op())
	return D{Size: image.Pt(int(s), int(s))}
}

// moonIcon draws a crescent moon in a square of size dp, on background bg
// (the crescent is a disc with a disc of bg over it).
func moonIcon(gtx C, col, bg color.NRGBA, size unit.Dp) D {
	s := float32(gtx.Dp(size))
	circle := func(cx, cy, r float32, c color.NRGBA) {
		rc := image.Rect(int(cx-r+0.5), int(cy-r+0.5), int(cx+r+0.5), int(cy+r+0.5))
		paint.FillShape(gtx.Ops, c, clip.Ellipse(rc).Op(gtx.Ops))
	}
	circle(s*0.5, s*0.5, s*0.4, col)
	circle(s*0.72, s*0.32, s*0.33, bg)
	return D{Size: image.Pt(int(s), int(s))}
}
