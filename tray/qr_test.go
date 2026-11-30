package main

import (
	"image"
	"image/color"
	"testing"

	"github.com/makiuchi-d/gozxing"
	gzqr "github.com/makiuchi-d/gozxing/qrcode"
)

// The QR code of a device ID must read back as exactly that ID (what the
// Syncthing app on a phone scans).
func TestQRRoundTrip(t *testing.T) {
	for _, id := range []string{knownID, demoMyID} {
		c, err := qrFor(id)
		if err != nil {
			t.Fatal(err)
		}
		if c.Size < 21 || (c.Size-17)%4 != 0 {
			t.Fatalf("odd QR size %d", c.Size)
		}
		// Draw it as qrWidget does: dark modules on white, 4 modules of
		// quiet zone, 4 pixels per module.
		const mod = 4
		n := (c.Size + 2*qrQuiet) * mod
		img := image.NewGray(image.Rect(0, 0, n, n))
		for y := range n {
			for x := range n {
				mx, my := x/mod-qrQuiet, y/mod-qrQuiet
				v := uint8(0xFF)
				if c.Black(mx, my) {
					v = 0
				}
				img.SetGray(x, y, color.Gray{v})
			}
		}
		bmp, err := gozxing.NewBinaryBitmapFromImage(img)
		if err != nil {
			t.Fatal(err)
		}
		res, err := gzqr.NewQRCodeReader().Decode(bmp, nil)
		if err != nil {
			t.Fatalf("%s: QR does not decode: %v", id, err)
		}
		if res.GetText() != id {
			t.Fatalf("QR reads %q, want %q", res.GetText(), id)
		}
	}
	// Cached: the same code for the same text.
	a, _ := qrFor(knownID)
	b, _ := qrFor(knownID)
	if a != b {
		t.Error("qrFor did not cache")
	}
}
