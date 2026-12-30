//go:build shots

package app

// Renders the demo window off-screen (Gio's headless GPU renderer), for the
// README screenshots when no window can be captured (e.g. the PC is locked):
//
//	set STTRAY_SHOTS_OUT=%CD%\docs\screenshots          (in tray\: a full path)
//	go test -tags shots -run Shots -v ./internal/app
//
// Writes every page but Folders and setup (made-up demo data only), at the
// window's default size and 125% scale, without the title bar.

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestShots(t *testing.T) {
	out := os.Getenv("STTRAY_SHOTS_OUT")
	if out == "" {
		t.Skip("STTRAY_SHOTS_OUT not set")
	}
	const scale = 1.25
	size := image.Pt(int(1160*scale), int(740*scale))
	shots := []struct {
		file   string
		page   page
		theme  string
		dialog string
	}{
		{"overview.png", pageOverview, themeDark, ""},
		{"overview-light.png", pageOverview, themeLight, ""},
		{"conflicts.png", pageConflicts, themeDark, ""},
		{"activity.png", pageActivity, themeDark, ""},
		{"settings.png", pageSettings, themeDark, ""},
		{"devices.png", pageDevices, themeDark, ""},
		{"add-device.png", pageDevices, themeDark, "add-device"},
	}
	for _, sh := range shots {
		s := defaultSettings()
		s.Theme = sh.theme
		a := newTrayApp(s)
		a.demo = true
		a.gate = newNotifyGate()
		a.st.loadDemo()
		u := a.ui
		u.page = sh.page
		u.dv.demoDlg = sh.dialog

		w, err := headless.NewWindow(size.X, size.Y)
		if err != nil {
			t.Fatal(err)
		}
		var ops op.Ops
		var router input.Router // a context without an input source draws every widget disabled
		// A few frames: the first loads the page's data, the next opens the
		// dialog and lets the layout settle.
		for range 4 {
			ops.Reset()
			gtx := layout.Context{
				Ops:         &ops,
				Now:         time.Now(),
				Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
				Constraints: layout.Exact(size),
				Source:      router.Source(),
			}
			u.layout(gtx)
			router.Frame(&ops)
			if err := w.Frame(&ops); err != nil {
				t.Fatal(err)
			}
		}
		img := image.NewRGBA(image.Rectangle{Max: size})
		if err := w.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		w.Release()
		f, err := os.Create(filepath.Join(out, sh.file))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		f.Close()
		t.Logf("wrote %s", filepath.Join(out, sh.file))
	}
}
