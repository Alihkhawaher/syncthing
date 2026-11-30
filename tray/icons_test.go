package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"testing"
)

// TestRenderIconSheet draws every tray icon state side by side. With
// STTRAY_ICONS_OUT set it writes the sheet there (used for the README).
func TestRenderIconSheet(t *testing.T) {
	type st struct {
		o Overall
		c bool
	}
	states := []st{{OverallIdle, false}, {OverallSyncing, false}, {OverallScanning, false}, {OverallPaused, false},
		{OverallError, false}, {OverallStopped, false}, {OverallIdle, true}}
	const size, pad = 64, 24
	sheet := image.NewNRGBA(image.Rect(0, 0, len(states)*(size+pad)+pad, size+2*pad))
	draw.Draw(sheet, sheet.Bounds(), &image.Uniform{color.NRGBA{0x0D, 0x12, 0x18, 0xFF}}, image.Point{}, draw.Src)
	for i, s := range states {
		ic := trayIcon(size, s.o, s.c)
		if ic.Bounds().Dx() != size {
			t.Fatalf("icon size %v", ic.Bounds())
		}
		// Must have both opaque and transparent pixels (a round badge).
		if ic.NRGBAAt(size/2, size/2).A != 255 || ic.NRGBAAt(0, 0).A != 0 {
			t.Errorf("state %v: not a round opaque badge", s.o)
		}
		at := image.Pt(pad+i*(size+pad), pad)
		draw.Draw(sheet, image.Rectangle{Min: at, Max: at.Add(image.Pt(size, size))}, ic, image.Point{}, draw.Over)
	}
	if out := os.Getenv("STTRAY_ICONS_OUT"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, sheet); err != nil {
			t.Fatal(err)
		}
	}
}
