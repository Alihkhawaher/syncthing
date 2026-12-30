package app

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

// TestFolderScreenshots draws the Folders page and a folder's ignore list
// with the demo data, off screen (no window, so it works even when the
// desktop isn't being drawn). With STTRAY_SHOTS_OUT set to a folder it
// writes folders.png and ignores.png there (the README screenshots).
func TestFolderScreenshots(t *testing.T) {
	out := os.Getenv("STTRAY_SHOTS_OUT")
	if out == "" {
		t.Skip("set STTRAY_SHOTS_OUT to a folder to write the screenshots")
	}
	shots := []struct {
		name string
		args []string
	}{
		{"folders.png", nil},
		{"ignores.png", []string{"--edit-folder=projects:ignores"}},
		{"toggles.png", []string{"--edit-folder=projects:ignores:toggles"}},
	}
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	for _, s := range shots {
		os.Args = append([]string{"sttray.exe", "--demo", "--show=folders"}, s.args...)
		img := renderDemoPage(t, pageFolders)
		f, err := os.Create(filepath.Join(out, s.name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}

// renderDemoPage lays out the window at 125% (1160 x 740 dp) a few times,
// letting the page's background loads finish, and returns the last frame.
func renderDemoPage(t *testing.T, pg page) *image.RGBA {
	t.Helper()
	const scale = 1.25
	size := image.Pt(int(1160*scale), int(740*scale))
	w, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Release()

	a := newTrayApp(defaultSettings())
	a.demo = true
	a.gate = newNotifyGate()
	a.st.loadDemo()
	u := a.ui
	u.page = pg

	var ops op.Ops
	var router input.Router // without an input source every widget is drawn disabled
	for i := 0; i < 8; i++ {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
			Constraints: layout.Exact(size),
			Now:         time.Now(),
			Source:      router.Source(),
		}
		u.layout(gtx)
		if err := w.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond) // background loads post their results
	}
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := w.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	return img
}
