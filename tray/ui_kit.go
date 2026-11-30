package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"time"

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

// Palette: a calm dark theme.
var (
	cBg        = rgb(0x0D1218)
	cSidebar   = rgb(0x091017)
	cCard      = rgb(0x141C25)
	cCardHi    = rgb(0x1A2430)
	cBorder    = rgb(0x22303F)
	cText      = rgb(0xE6EDF3)
	cMuted     = rgb(0x8B98A7)
	cFaint     = rgb(0x5B6878)
	cAccent    = rgb(0x2DD4BF)
	cAccentDim = rgb(0x134E4A)
	cGreen     = rgb(0x22C55E)
	cBlue      = rgb(0x3B82F6)
	cSky       = rgb(0x0EA5E9)
	cAmber     = rgb(0xF59E0B)
	cRed       = rgb(0xEF4444)
	cSlate     = rgb(0x94A3B8)
	cAddBg     = tint(cGreen, cCard, 0.14)
	cDelBg     = tint(cRed, cCard, 0.14)
)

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
	th.Palette = material.Palette{Bg: cBg, Fg: cText, ContrastBg: cAccent, ContrastFg: rgb(0x042F2E)}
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
				layout.Rigid(func(gtx C) D { return bold(lbl(th, 12, txt, col)).Layout(gtx) }),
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
		b.Background, b.Color = cAccent, rgb(0x042F2E)
	case btnGhost:
		b.Background, b.Color = cCardHi, cText
	case btnDanger:
		b.Background, b.Color = tint(cRed, cBg, 0.2), rgb(0xFCA5A5)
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
			bg = tint(cCardHi, cSidebar, 0.6)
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
								bold(lbl(th, 11, fmt.Sprint(badge), rgb(0x1C1100))).Layout)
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
