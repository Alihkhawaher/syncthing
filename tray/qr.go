package main

import (
	"image"
	"sync"

	"gioui.org/f32"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"rsc.io/qr"
)

// A QR code of the device ID, for the Syncthing app on a phone (it scans
// the plain ID, as the web page's QR does). Always dark modules on white
// with a quiet zone, whatever the window's theme: scanners need it.
var (
	qrDark  = rgb(0x000000)
	qrLight = rgb(0xFFFFFF)
)

const qrQuiet = 4 // modules of white around the code (the standard's minimum)

var qrCache struct {
	sync.Mutex
	text string
	code *qr.Code
}

// qrFor encodes text (cached: the page draws the same ID every frame).
func qrFor(text string) (*qr.Code, error) {
	qrCache.Lock()
	defer qrCache.Unlock()
	if qrCache.code != nil && qrCache.text == text {
		return qrCache.code, nil
	}
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	qrCache.text, qrCache.code = text, c
	return c, nil
}

// qrWidget draws the code of text in a square of side px pixels (rounded
// down to whole pixels per module, so every module is sharp).
func qrWidget(gtx C, text string, px int) D {
	c, err := qrFor(text)
	if err != nil || c.Size == 0 {
		return D{}
	}
	n := c.Size + 2*qrQuiet
	mod := max(1, px/n)
	side := mod * n
	fillRect(gtx, qrLight, image.Pt(side, side), gtx.Dp(6))
	var path clip.Path
	path.Begin(gtx.Ops)
	for y := range c.Size {
		for x := 0; x < c.Size; {
			if !c.Black(x, y) {
				x++
				continue
			}
			// One rectangle per horizontal run of dark modules.
			x0 := x
			for x < c.Size && c.Black(x, y) {
				x++
			}
			r := image.Rect((x0+qrQuiet)*mod, (y+qrQuiet)*mod, (x+qrQuiet)*mod, (y+qrQuiet+1)*mod)
			path.MoveTo(f32.Pt(float32(r.Min.X), float32(r.Min.Y)))
			path.LineTo(f32.Pt(float32(r.Max.X), float32(r.Min.Y)))
			path.LineTo(f32.Pt(float32(r.Max.X), float32(r.Max.Y)))
			path.LineTo(f32.Pt(float32(r.Min.X), float32(r.Max.Y)))
			path.Close()
		}
	}
	paint.FillShape(gtx.Ops, qrDark, clip.Outline{Path: path.End()}.Op())
	return D{Size: image.Pt(side, side)}
}
