package main

import (
	"image"
	"image/color"
	"math"
)

// Icons are drawn in code (no image files): a round badge in the state's
// colour with two white sync arrows, or a symbol for paused/stopped/error,
// plus an optional conflict dot. Drawn with 4x4 supersampling.

var (
	colIdle     = color.NRGBA{0x22, 0xC5, 0x5E, 0xFF} // green
	colSyncing  = color.NRGBA{0x3B, 0x82, 0xF6, 0xFF} // blue
	colScanning = color.NRGBA{0x0E, 0xA5, 0xE9, 0xFF} // sky
	colPaused   = color.NRGBA{0x94, 0xA3, 0xB8, 0xFF} // slate
	colStopped  = color.NRGBA{0x64, 0x74, 0x8B, 0xFF} // dark slate
	colError    = color.NRGBA{0xEF, 0x44, 0x44, 0xFF} // red
	colConflict = color.NRGBA{0xF5, 0x9E, 0x0B, 0xFF} // amber
	white       = color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
)

func stateColor(o Overall) color.NRGBA {
	switch o {
	case OverallIdle:
		return colIdle
	case OverallSyncing:
		return colSyncing
	case OverallScanning:
		return colScanning
	case OverallPaused:
		return colPaused
	case OverallError:
		return colError
	}
	return colStopped
}

type shape func(x, y float64) (inside bool, c color.NRGBA)

// drawIcon renders size x size pixels. Coordinates in the shapes are in a
// unit square (0..1).
func drawIcon(size int, layers ...shape) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 4
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var r, g, b, a float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/ss) / float64(size)
					y := (float64(py) + (float64(sy)+0.5)/ss) / float64(size)
					for i := len(layers) - 1; i >= 0; i-- {
						if in, c := layers[i](x, y); in {
							af := float64(c.A) / 255
							r += float64(c.R) * af
							g += float64(c.G) * af
							b += float64(c.B) * af
							a += af
							break
						}
					}
				}
			}
			n := float64(ss * ss)
			if a > 0 {
				img.SetNRGBA(px, py, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(255 * a / n)})
			}
		}
	}
	return img
}

func disk(cx, cy, rad float64, c color.NRGBA) shape {
	return func(x, y float64) (bool, color.NRGBA) {
		return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= rad*rad, c
	}
}

// syncArrows: two arcs of a ring with arrowheads, rotating clockwise.
func syncArrows(c color.NRGBA) shape {
	const cx, cy, r, w = 0.5, 0.5, 0.245, 0.085
	inArc := func(x, y float64) bool {
		d := math.Hypot(x-cx, y-cy)
		if math.Abs(d-r) > w/2 {
			return false
		}
		a := math.Atan2(y-cy, x-cx) * 180 / math.Pi // -180..180, 0 = right, 90 = down
		if a < 0 {
			a += 360
		}
		// Two arcs: 200..340 deg (top) and 20..160 deg (bottom).
		return (a > 205 && a < 335) || (a > 25 && a < 155)
	}
	head := func(tipX, tipY, dirX, dirY float64) func(x, y float64) bool {
		// Triangle pointing along (dirX, dirY) with its tip at (tipX, tipY).
		const l, hw = 0.16, 0.12
		bx, by := tipX-dirX*l, tipY-dirY*l
		px, py := -dirY, dirX
		ax, ay := bx+px*hw, by+py*hw
		cx2, cy2 := bx-px*hw, by-py*hw
		return func(x, y float64) bool {
			s1 := (ax-x)*(tipY-y) - (tipX-x)*(ay-y)
			s2 := (tipX-x)*(cy2-y) - (cx2-x)*(tipY-y)
			s3 := (cx2-x)*(ay-y) - (ax-x)*(cy2-y)
			return (s1 >= 0 && s2 >= 0 && s3 >= 0) || (s1 <= 0 && s2 <= 0 && s3 <= 0)
		}
	}
	// Arrowheads at the clockwise ends: 335 deg (top-right) and 155 deg (bottom-left).
	end := func(deg float64) (float64, float64, float64, float64) {
		rad := deg * math.Pi / 180
		x, y := cx+r*math.Cos(rad), cy+r*math.Sin(rad)
		// Clockwise tangent (y grows downward) is (-sin, cos).
		return x - math.Sin(rad)*0.06, y + math.Cos(rad)*0.06, -math.Sin(rad), math.Cos(rad)
	}
	h1 := head(end(342))
	h2 := head(end(162))
	return func(x, y float64) (bool, color.NRGBA) {
		return inArc(x, y) || h1(x, y) || h2(x, y), c
	}
}

func pauseBars(c color.NRGBA) shape {
	return func(x, y float64) (bool, color.NRGBA) {
		in := y > 0.32 && y < 0.68 && ((x > 0.36 && x < 0.45) || (x > 0.55 && x < 0.64))
		return in, c
	}
}

func exclamation(c color.NRGBA) shape {
	return func(x, y float64) (bool, color.NRGBA) {
		bar := math.Abs(x-0.5) < 0.055 && y > 0.25 && y < 0.6
		dot := (x-0.5)*(x-0.5)+(y-0.72)*(y-0.72) < 0.065*0.065
		return bar || dot, c
	}
}

func stopSquare(c color.NRGBA) shape {
	return func(x, y float64) (bool, color.NRGBA) {
		return x > 0.37 && x < 0.63 && y > 0.37 && y < 0.63, c
	}
}

// trayIcon draws the icon for a state; conflicts adds an amber dot with a
// white rim at the top right.
func trayIcon(size int, o Overall, conflicts bool) *image.NRGBA {
	layers := []shape{disk(0.5, 0.5, 0.48, stateColor(o))}
	switch o {
	case OverallPaused:
		layers = append(layers, pauseBars(white))
	case OverallError:
		layers = append(layers, exclamation(white))
	case OverallStopped:
		layers = append(layers, stopSquare(white))
	default:
		layers = append(layers, syncArrows(white))
	}
	if conflicts {
		layers = append(layers, disk(0.79, 0.21, 0.22, white), disk(0.79, 0.21, 0.165, colConflict))
	}
	return drawIcon(size, layers...)
}
