package app

import (
	"image"
	"image/color"
	"math"
)

// The program's name and maker, in one place. The program was called
// "Syncthing Tray" up to v2.1.7-win.5. Names nobody reads keep the old form,
// so an update finds the install it replaces: the exe (sttray.exe), the
// Settings > Apps key (uninstallKey), the start-up entry (autostartName) and
// the tray's window class. Syncthing's own folder and device identity
// (%LOCALAPPDATA%\Syncthing) are never touched.
const (
	appName    = "Technlov Sync"
	oldAppName = "Syncthing Tray"
	appMaker   = "Technlov"
	appSite    = "https://technlov.com"
	appSource  = "https://github.com/Alihkhawaher/syncthing"
	appCredit  = "Built on Syncthing, the open source file synchronization program by the Syncthing Authors, " +
		"and shared under the same licence (MPL-2.0). An independent program: not made or endorsed by the Syncthing project."
)

// ProductInfo is what the file details of the released programs say
// (tools/resources).
func ProductInfo() (name, maker, copyright string) {
	return appName, appMaker, "Technlov; Syncthing: the Syncthing Authors (MPL-2.0)"
}

var (
	colBrandFrom = color.NRGBA{0x43, 0x38, 0xCA, 0xFF} // technlov.com's gradient: indigo
	colBrandTo   = color.NRGBA{0x0E, 0x74, 0x90, 0xFF} // to teal
)

func roundRect(x0, y0, x1, y1, r float64) func(x, y float64) bool {
	return func(x, y float64) bool {
		dx := math.Max(math.Max(x0+r-x, x-(x1-r)), 0)
		dy := math.Max(math.Max(y0+r-y, y-(y1-r)), 0)
		return x >= x0 && x <= x1 && y >= y0 && y <= y1 && dx*dx+dy*dy <= r*r
	}
}

// brandTile is the rounded square behind the app icon.
func brandTile() shape {
	in := roundRect(0.03, 0.03, 0.97, 0.97, 0.21)
	mix := func(a, b uint8, t float64) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*t + 0.5) }
	return func(x, y float64) (bool, color.NRGBA) {
		t := (x + y) / 2
		return in(x, y), color.NRGBA{
			mix(colBrandFrom.R, colBrandTo.R, t), mix(colBrandFrom.G, colBrandTo.G, t), mix(colBrandFrom.B, colBrandTo.B, t), 0xFF}
	}
}

func folderShape(c color.NRGBA) shape {
	body, tab := roundRect(0.17, 0.32, 0.83, 0.80, 0.06), roundRect(0.17, 0.22, 0.47, 0.50, 0.06)
	return func(x, y float64) (bool, color.NRGBA) { return body(x, y) || tab(x, y), c }
}

// at draws s k times as large, with its middle at (cx, cy).
func at(s shape, cx, cy, k float64) shape {
	return func(x, y float64) (bool, color.NRGBA) { return s((x-cx)/k+0.5, (y-cy)/k+0.5) }
}

// appIcon is the program's own icon: a folder with the sync arrows. The
// notification area keeps the round badges (trayIcon), whose colour tells
// the state. Small sizes have the arrows only, which would blur otherwise.
func appIcon(size int) *image.NRGBA {
	if size < 32 {
		return drawIcon(size, brandTile(), at(syncArrows(white), 0.5, 0.5, 1.15))
	}
	return drawIcon(size, brandTile(), folderShape(white), at(syncArrows(colBrandFrom), 0.5, 0.56, 0.74))
}
