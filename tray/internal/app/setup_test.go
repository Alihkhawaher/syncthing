package app

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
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

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractPayload(t *testing.T) {
	dir := t.TempDir()
	p := zipOf(t, map[string]string{
		"sttray.exe": "tray", "syncthing.exe": "st",
		"README.txt": "skipped", `..\evil.exe`: "never written", "sub/sttray.exe": "never written",
	})
	tray, st, err := extractPayload(p, dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(tray); string(b) != "tray" || filepath.Dir(tray) != dir {
		t.Errorf("sttray.exe: %q at %s", b, tray)
	}
	if b, _ := os.ReadFile(st); string(b) != "st" {
		t.Errorf("syncthing.exe: %q", b)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 2 {
		t.Errorf("only the two programs are written, got %d entries", len(ents))
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.exe")); err == nil {
		t.Error("a path in the zip escaped the folder")
	}

	if _, _, err := extractPayload(zipOf(t, map[string]string{"sttray.exe": "x"}), t.TempDir()); err == nil {
		t.Error("a payload without syncthing.exe must fail")
	}
	if _, _, err := extractPayload([]byte("not a zip"), t.TempDir()); err == nil {
		t.Error("a damaged payload must fail")
	}
}

func TestSetupDirFor(t *testing.T) {
	root := t.TempDir()
	if got := setupDirFor(root); got != filepath.Join(root, "Technlov Sync") {
		t.Errorf("a plain folder gets a Technlov Sync folder inside: %s", got)
	}
	named := filepath.Join(root, "syncthing tray")
	if got := setupDirFor(named); got != named {
		t.Errorf("a folder with the program's old name is used as is: %s", got)
	}
	inst := filepath.Join(root, "sync")
	os.MkdirAll(filepath.Join(inst, "bin"), 0o755)
	os.WriteFile(filepath.Join(inst, "bin", "sttray.exe"), nil, 0o644)
	if got := setupDirFor(inst); got != inst {
		t.Errorf("an existing install is updated in place: %s", got)
	}
}

func TestApplyInstallFlags(t *testing.T) {
	opt := installOptions{StartMenuIcon: true, Autostart: true, StartNow: true}
	applyInstallFlags(&opt, []string{"--desktop-icon", "--no-start-menu", "--no-autostart", "--no-start", "--to", "x"})
	if !opt.DesktopIcon || opt.StartMenuIcon || opt.Autostart || opt.StartNow {
		t.Errorf("%+v", opt)
	}
}

// The setup and uninstall pages drawn off-screen (made-up folders):
//
//	set STTRAY_SHOTS_OUT=%CD%\docs\screenshots          (in tray\: a full path)
//	go test -run SetupScreenshot ./internal/app
//
// setup.png is the README's; STTRAY_SHOTS_ALL=1 draws every state too, in
// both languages.
func TestSetupScreenshot(t *testing.T) {
	out := os.Getenv("STTRAY_SHOTS_OUT")
	if out == "" {
		t.Skip("STTRAY_SHOTS_OUT not set")
	}
	was := version
	version = "v2.2.0-win.2"
	defer func() { version = was; applyPalette(darkPalette) }()
	const dir = `C:\Users\Sam\AppData\Local\Programs\Technlov Sync` // this repository is public: made-up names only
	fresh := setupFacts{Dir: dir, Free: 312 << 30, Need: 52 << 20}
	there := fresh
	there.There, there.Version, there.Syncthing = true, "v2.2.0-win.1", true
	newer := there
	newer.Version = "v2.3.0-win.1"
	foreign := fresh
	foreign.Folder, foreign.SyncTrayzor = folderForeign, true
	setup := func(l setupLang, f setupFacts, change func(*setupUI)) func(gtx layout.Context) {
		u := newSetupUI(l, nil, dir, f.There)
		u.shown, u.asked = dir, dir
		u.setFacts(f)
		if change != nil {
			change(u)
		}
		return func(gtx layout.Context) { setThemePalette(u.th); u.layout(gtx, nil) }
	}
	remove := func(l setupLang, step removeStep) func(gtx layout.Context) {
		u := newRemoveUI(l, dir, false)
		u.local, u.home = dir+`\local\SAM-PC`, `C:\Users\Sam\AppData\Local\Syncthing`
		u.binSize, u.localSize, u.homeSize, u.step = 52<<20, 310<<10, 86<<20, step
		return func(gtx layout.Context) { setThemePalette(u.th); u.layout(gtx, nil) }
	}
	type shot struct {
		file  string
		light bool
		draw  func(gtx layout.Context)
	}
	shots := []shot{{"setup.png", false, setup(langEnglish, fresh, nil)}}
	if os.Getenv("STTRAY_SHOTS_ALL") != "" {
		for l, name := range map[setupLang]string{langEnglish: "en", langArabic: "ar"} {
			shots = append(shots,
				shot{"new-" + name + ".png", true, setup(l, fresh, nil)},
				shot{"update-" + name + ".png", true, setup(l, there, nil)},
				shot{"newer-" + name + ".png", false, setup(l, newer, nil)},
				shot{"foreign-" + name + ".png", true, setup(l, foreign, nil)},
				shot{"running-" + name + ".png", true, setup(l, fresh, func(u *setupUI) { u.step, u.stage = setupRunning, stageCopy })},
				shot{"done-" + name + ".png", true, setup(l, fresh, func(u *setupUI) { u.step = setupDone })},
				shot{"remove-" + name + ".png", true, remove(l, removeAsk)},
				shot{"removed-" + name + ".png", true, remove(l, removeDone)})
		}
	}
	const scale = 1.25
	size := image.Pt(int(640*scale), int(500*scale))
	w, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Release()
	for _, sh := range shots {
		applyPalette(darkPalette)
		if sh.light {
			applyPalette(lightPalette)
		}
		var ops op.Ops
		var router input.Router // without an input source every widget is drawn disabled
		for i := 0; i < 3; i++ {
			ops.Reset()
			sh.draw(layout.Context{Ops: &ops, Now: time.Now(), Source: router.Source(),
				Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(size)})
			if err := w.Frame(&ops); err != nil {
				t.Fatal(err)
			}
		}
		img := image.NewRGBA(image.Rectangle{Max: size})
		if err := w.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, sh.file), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v2.2.0-win.1", "v2.2.0-win.2", true},
		{"v2.2.0-win.2", "v2.2.0-win.1", false},
		{"v2.2.0-win.2", "v2.2.0-win.10", true}, // numbers, not letters
		{"v2.1.7-win.5", "v2.2.0-win.1", true},
		{"v2.2.0-win.1", "v2.2.0-win.1", false},
		{"dev", "v2.2.0-win.1", false},
		{"v2.2.0-win.1", "", false},
	} {
		if got := versionLess(c.a, c.b); got != c.want {
			t.Errorf("%s < %s: %v", c.a, c.b, got)
		}
	}
}

func TestSetupFolderAndRoom(t *testing.T) {
	root := t.TempDir()
	other := filepath.Join(root, "other")
	left := filepath.Join(root, "left") // what an uninstall leaves
	inst := filepath.Join(root, "inst")
	os.MkdirAll(other, 0o755)
	os.WriteFile(filepath.Join(other, "letter.txt"), nil, 0o644)
	os.MkdirAll(dataDirFor(left), 0o755)
	os.MkdirAll(filepath.Join(inst, "bin"), 0o755)
	os.WriteFile(filepath.Join(inst, "bin", "sttray.exe"), nil, 0o644)
	os.WriteFile(filepath.Join(inst, "README.md"), nil, 0o644)
	for dir, want := range map[string]folderFault{
		filepath.Join(root, "new", "deep"): folderFine,
		left:                               folderFine,
		inst:                               folderFine,
		other:                              folderForeign,
		filepath.Join(other, "letter.txt"): folderNoPath,
		`Apps\Sync`:                        folderNoPath,
		"":                                 folderNoPath,
	} {
		if got := checkSetupFolder(dir); got != want {
			t.Errorf("%q: %v, want %v", dir, got, want)
		}
	}
	if freeSpace(filepath.Join(root, "new", "deep")) <= 0 {
		t.Error("the free space of a folder that isn't there yet is its drive's")
	}
	f := setupFacts{Free: 100, Need: 60}
	if f.mayInstall() {
		t.Error("old and new programs don't fit together")
	}
	f.Free = 120
	if !f.mayInstall() {
		t.Error("they fit")
	}
	f.Free = -1
	if !f.mayInstall() {
		t.Error("an unknown free space doesn't stop the install")
	}
}

// A newer install is never replaced, and nothing is written into a folder
// with other things in it.
func TestSilentSetupRefuses(t *testing.T) {
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "letter.txt"), nil, 0o644)
	if code := silentSetup(nil, other, nil); code != 5 {
		t.Errorf("exit code %d", code)
	}
	if es, _ := os.ReadDir(other); len(es) != 1 {
		t.Error("something was written")
	}
	was := version
	version = "v2.2.0-win.1"
	defer func() { version = was }()
	if f := (setupFacts{There: true, Version: "v2.2.0-win.2", Free: -1}); f.mayInstall() || !f.newerThere() {
		t.Error("an older setup must not replace a newer install")
	}
}

func TestIsInstallFlag(t *testing.T) {
	if !isInstallFlag("--no-start") || isInstallFlag("--nostart") || isInstallFlag("--to") {
		t.Error("the options of a silent setup")
	}
}

func TestAppIconICO(t *testing.T) {
	ico, err := AppIconICO()
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	if le.Uint16(ico[2:]) != 1 {
		t.Fatal("not an icon file")
	}
	n := int(le.Uint16(ico[4:]))
	for i := 0; i < n; i++ {
		e := ico[6+16*i:]
		size, off := int(le.Uint32(e[8:])), int(le.Uint32(e[12:]))
		img, err := png.Decode(bytes.NewReader(ico[off : off+size]))
		if err != nil {
			t.Fatalf("image %d: %v", i, err)
		}
		want := int(e[0])
		if want == 0 {
			want = 256
		}
		if img.Bounds().Dx() != want {
			t.Errorf("image %d is %d px, directory says %d", i, img.Bounds().Dx(), want)
		}
	}
}

// A real .lnk through the shell's COM objects, written to a temporary
// folder (never the desktop or Start menu).
func TestCreateShortcut(t *testing.T) {
	dir := t.TempDir()
	target, _ := os.Executable()
	icon, err := writeAppIcon(dir)
	if err != nil {
		t.Fatal(err)
	}
	lnk := filepath.Join(dir, "sub", "Test.lnk")
	if err := createShortcut(lnk, target, "--show=folders", "test", icon); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(lnk)
	if err != nil || len(b) < 76 || b[0] != 0x4C { // a shell link starts with its header size, 0x4C
		t.Fatalf("not a shortcut file: %d bytes, %v", len(b), err)
	}
	name := filepath.Base(target)
	if !bytes.Contains(b, []byte(name)) && !bytes.Contains(b, utf16le(name)) {
		t.Error("the shortcut does not name its target")
	}
}

func utf16le(s string) []byte {
	var b []byte
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	return b
}

// An update keeps the icon choices the install has (including "no Start
// menu icon"); an install from before icons existed gets the Start menu icon.
func TestDefaultInstallOptionsRemembers(t *testing.T) {
	dir := t.TempDir()
	if o := defaultInstallOptions(dir); !o.StartMenuIcon || !o.DesktopIcon || !o.Autostart || !o.StartNow {
		t.Errorf("new install: %+v", o)
	}
	os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
	os.WriteFile(filepath.Join(dir, "bin", "sttray.exe"), nil, 0o644)
	os.MkdirAll(dataDirFor(dir), 0o755)
	if o := defaultInstallOptions(dir); !o.StartMenuIcon || o.DesktopIcon {
		t.Errorf("older install without a recorded choice: %+v", o)
	}
	if o := defaultInstallOptions(dir); o.Autostart {
		t.Errorf("start-up points elsewhere, so it is off for this folder: %+v", o)
	}
	saveInstallState(dir, installState{IconsChosen: true, Shortcuts: map[string]string{shortcutKindDesktop: "x"}})
	if o := defaultInstallOptions(dir); o.StartMenuIcon || !o.DesktopIcon {
		t.Errorf("recorded: desktop yes, Start menu no; got %+v", o)
	}
}
