package app

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/sys/windows/registry"
)

// The setup program (TechnlovSync-Setup-<version>.exe, built from this
// folder with -tags setup; entry point in setup_main.go). One window: choose
// the folder and the icons, Install, done. It carries sttray.exe and
// syncthing.exe in a zip and installs them with the same install() as
// "sttray.exe install", so both ways give the same result.

const setupAppName = appName

// setupDefaultDir is where setup installs: the folder of an existing install
// (its Settings > Apps entry, else its start-up entry), else the user's own
// programs folder.
func setupDefaultDir() (dir string, existing bool) {
	if p := installedProject(); p != "" {
		return p, true
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE); err == nil {
		v, _, _ := k.GetStringValue(autostartName)
		k.Close()
		if exe := exeFromCommandLine(v); exe != "" && strings.EqualFold(filepath.Base(filepath.Dir(exe)), "bin") {
			if _, err := os.Stat(exe); err == nil {
				return filepath.Dir(filepath.Dir(exe)), true
			}
		}
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", setupAppName), false
}

// isInstallDir reports whether dir already holds the program.
func isInstallDir(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "bin", "sttray.exe"))
	return err == nil
}

// setupDirFor is the install folder for a folder the user picked: the
// picked folder itself if it already holds the program or is named after it
// (old name too), else a "Technlov Sync" folder inside it (so picking D:\Apps does not
// scatter bin\ and local\ into D:\Apps).
func setupDirFor(picked string) string {
	picked = filepath.Clean(picked)
	if isInstallDir(picked) || strings.EqualFold(filepath.Base(picked), setupAppName) || strings.EqualFold(filepath.Base(picked), oldAppName) {
		return picked
	}
	return filepath.Join(picked, setupAppName)
}

// extractPayload writes the zip's sttray.exe and syncthing.exe into dir.
// Anything else in the zip is skipped; both must be there.
func extractPayload(payload []byte, dir string) (tray, syncthing string, err error) {
	zr, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return "", "", fmt.Errorf("setup is damaged (payload): %w", err)
	}
	found := map[string]string{}
	for _, f := range zr.File {
		name := f.Name
		if name != "sttray.exe" && name != "syncthing.exe" { // also refuses any path
			continue
		}
		dst := filepath.Join(dir, name)
		rc, err := f.Open()
		if err != nil {
			return "", "", err
		}
		out, err := os.Create(dst)
		if err != nil {
			rc.Close()
			return "", "", err
		}
		_, err = io.Copy(out, rc)
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return "", "", err
		}
		found[name] = dst
	}
	if found["sttray.exe"] == "" || found["syncthing.exe"] == "" {
		return "", "", errors.New("setup is damaged: the programs are missing from it")
	}
	return found["sttray.exe"], found["syncthing.exe"], nil
}

// runInstallFromPayload extracts the programs to a temporary folder and
// installs them into dir.
func runInstallFromPayload(payload []byte, dir string, opt installOptions) ([]string, error) {
	logDir := filepath.Join(dataDirFor(dir), "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, err
	}
	if f, err := os.OpenFile(filepath.Join(logDir, "setup.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		defer f.Close()
		log.SetOutput(f)
	}
	log.Printf("setup %s: folder %s, options %+v", version, dir, opt)
	tmp, err := os.MkdirTemp("", "sttray-setup-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	tray, st, err := extractPayload(payload, tmp)
	if err != nil {
		return nil, err
	}
	opt.TraySrc = tray
	lines, err := install(dir, st, opt)
	log.Printf("setup: %s (err=%v)", strings.Join(lines, " | "), err)
	return lines, err
}

type setupStep int

const (
	setupForm setupStep = iota
	setupRunning
	setupDone
	setupFailed
)

type setupUI struct {
	th      *material.Theme
	logo    paint.ImageOp
	payload []byte
	pcName  string // shown in the note; a made-up one in screenshots

	mu       sync.Mutex
	win      *app.Window
	dir      string
	existing bool
	step     setupStep
	lines    []string
	err      error
	started  bool            // the tray was started at the end
	picked   *installOptions // choices of a newly picked folder, for the switches
	done     chan struct{}   // closed when an install finishes

	change, install, cancel, close, open widget.Clickable
	desk, startMenu, auto, runNow        widget.Bool
}

func newSetupUI(payload []byte, dir string, existing bool) *setupUI {
	u := &setupUI{th: newTheme(), payload: payload, dir: dir, existing: existing, pcName: computerName()}
	u.logo = paint.NewImageOp(appIcon(96))
	u.loadChoices(dir)
	return u
}

// loadChoices sets the switches to the folder's current choices (an
// existing install's icons and start-up), or the defaults for a new one.
func (u *setupUI) loadChoices(dir string) { u.setChoices(defaultInstallOptions(dir)) }

func (u *setupUI) setChoices(opt installOptions) {
	u.desk.Value, u.startMenu.Value, u.auto.Value, u.runNow.Value = opt.DesktopIcon, opt.StartMenuIcon, opt.Autostart, opt.StartNow
}

func (u *setupUI) options() installOptions {
	return installOptions{DesktopIcon: u.desk.Value, StartMenuIcon: u.startMenu.Value, Autostart: u.auto.Value, StartNow: u.runNow.Value}
}

func (u *setupUI) startInstall() {
	u.mu.Lock()
	if u.step == setupRunning {
		u.mu.Unlock()
		return
	}
	u.step = setupRunning
	u.done = make(chan struct{})
	dir, opt, done := u.dir, u.options(), u.done
	u.mu.Unlock()
	go func() {
		defer close(done)
		lines, err := runInstallFromPayload(u.payload, dir, opt)
		u.mu.Lock()
		u.lines, u.err, u.started = lines, err, err == nil && opt.StartNow
		u.step = setupDone
		if err != nil {
			u.step = setupFailed
		}
		w := u.win
		u.mu.Unlock()
		if w != nil {
			w.Invalidate()
		}
	}()
}

// run shows the window until it is closed; an install in progress is
// finished first.
func (u *setupUI) run() {
	w := new(app.Window)
	u.mu.Lock()
	u.win = w
	u.mu.Unlock()
	w.Option(app.Title(setupAppName+" setup"), app.Size(unit.Dp(640), unit.Dp(600)), app.MinSize(unit.Dp(520), unit.Dp(520)))
	w.Perform(system.ActionCenter)
	var ops op.Ops
	styled := false
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			u.mu.Lock()
			done := u.done
			u.win = nil
			u.mu.Unlock()
			if done != nil {
				<-done // never leave a half-finished install behind
				u.mu.Lock()
				failed, ferr, flines := u.step == setupFailed, u.err, u.lines
				u.mu.Unlock()
				if failed && ferr != nil { // the window is gone: say so in a message box
					messageBox(setupAppName+" setup", strings.Join(append(flines, "", "Setup could not finish: "+ferr.Error()), "\n"), true)
				}
			}
			return
		case app.Win32ViewEvent:
			if e.HWND != 0 {
				go styleNativeWindow(e.HWND)
			}
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			u.layout(gtx, w)
			e.Frame(gtx.Ops)
			if !styled {
				styled = true
				go func() {
					if h := ownVisibleWindow(); h != 0 {
						styleNativeWindow(h)
					}
				}()
			}
		}
	}
}

func (u *setupUI) layout(gtx C, w *app.Window) D {
	th := u.th
	u.mu.Lock()
	step, dir, existing, lines, err, started := u.step, u.dir, u.existing, u.lines, u.err, u.started
	if u.picked != nil {
		u.setChoices(*u.picked)
		u.picked = nil
	}
	u.mu.Unlock()

	if u.change.Clicked(gtx) && step == setupForm {
		go func() {
			p, err := pickPath("Install "+appName+" in", "Choose", filepath.Dir(dir), true)
			if err != nil {
				return
			}
			// The dialog does not block the window: if Install was clicked
			// meanwhile, the pick is too late and is ignored.
			u.mu.Lock()
			if u.step != setupForm {
				u.mu.Unlock()
				return
			}
			u.dir = setupDirFor(p)
			u.existing = isInstallDir(u.dir)
			opt := defaultInstallOptions(u.dir)
			u.picked = &opt // applied to the switches by the window's goroutine (layout)
			u.mu.Unlock()
			if w != nil {
				w.Invalidate()
			}
		}()
	}
	if u.install.Clicked(gtx) && step == setupForm {
		u.startInstall()
		step = setupRunning
	}
	if (u.cancel.Clicked(gtx) || u.close.Clicked(gtx)) && step != setupRunning && w != nil {
		w.Perform(system.ActionClose)
	}
	if u.open.Clicked(gtx) && step == setupDone {
		_ = launchDetached(filepath.Join(dir, "bin", "sttray.exe"))
		if w != nil {
			w.Perform(system.ActionClose)
		}
	}

	paint.Fill(gtx.Ops, cBg)
	return layout.UniformInset(28).Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.header(gtx) }),
			layout.Rigid(layout.Spacer{Height: 22}.Layout),
			layout.Flexed(1, func(gtx C) D {
				switch step {
				case setupRunning:
					return u.message(gtx, "Installing…", []string{
						"Copying the programs into " + filepath.Join(dir, "bin") + ".",
						"If " + appName + " or SyncTrayzor is running, it is stopped first; that can take up to a minute.",
					}, cMuted)
				case setupDone:
					return u.message(gtx, "Done", lines, cMuted)
				case setupFailed:
					return u.message(gtx, "Setup could not finish", append(lines, "", err.Error()), cRed)
				}
				return u.form(gtx, dir, existing)
			}),
			layout.Rigid(layout.Spacer{Height: 16}.Layout),
			layout.Rigid(func(gtx C) D {
				var btns []layout.FlexChild
				btns = append(btns, layout.Flexed(1, layout.Spacer{}.Layout))
				add := func(clk *widget.Clickable, kind btnKind, txt string, enabled bool) {
					if len(btns) > 1 {
						btns = append(btns, layout.Rigid(layout.Spacer{Width: 8}.Layout))
					}
					btns = append(btns, layout.Rigid(func(gtx C) D { return button(th, gtx, clk, kind, txt, enabled) }))
				}
				switch step {
				case setupForm:
					add(&u.cancel, btnGhost, "Cancel", true)
					label := "Install"
					if existing {
						label = "Update"
					}
					add(&u.install, btnPrimary, label, true)
				case setupRunning:
					add(&u.close, btnGhost, "Close", false)
				case setupDone:
					if !started {
						add(&u.open, btnGhost, "Open "+appName, true)
					}
					add(&u.close, btnPrimary, "Close", true)
				case setupFailed:
					add(&u.close, btnPrimary, "Close", true)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, btns...)
			}),
		)
	})
}

func (u *setupUI) header(gtx C) D {
	th := u.th
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return widget.Image{Src: u.logo, Fit: widget.Contain, Scale: 1}.Layout(sized(gtx, gtx.Dp(44)))
		}),
		layout.Rigid(layout.Spacer{Width: 14}.Layout),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(bold(lbl(th, 22, setupAppName, cText)).Layout),
				layout.Rigid(lbl(th, 12.5, "Setup · "+version+" · by "+appMaker, cFaint).Layout),
			)
		}),
	)
}

func (u *setupUI) form(gtx C, dir string, existing bool) D {
	th := u.th
	note := `Programs go in bin\, this PC's settings in local\` + u.pcName + `\. No admin rights needed.`
	if existing {
		note = "The program is installed here: setup updates it and keeps your settings."
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(bold(lbl(th, 13, "Install folder", cText)).Layout),
		layout.Rigid(layout.Spacer{Height: 6}.Layout),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return boxFull(gtx, cCard, 8, 10, oneLine(lbl(th, 13, dir, cText)).Layout)
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &u.change, btnSubtle, "Change…", true) }),
			)
		}),
		layout.Rigid(layout.Spacer{Height: 6}.Layout),
		layout.Rigid(lbl(th, 12, note, cFaint).Layout),
		layout.Rigid(layout.Spacer{Height: 18}.Layout),
		layout.Rigid(func(gtx C) D {
			return boxFull(gtx, cCard, 12, 16, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return toggleRow(th, gtx, &u.startMenu, "Icon in the Start menu", "Find it by typing \""+appName+"\" in Start", true)
					}),
					layout.Rigid(func(gtx C) D {
						return toggleRow(th, gtx, &u.desk, "Icon on the desktop", "A shortcut that opens the window", true)
					}),
					layout.Rigid(func(gtx C) D {
						return toggleRow(th, gtx, &u.auto, "Start with Windows", "Keeps your folders in sync from sign-in", true)
					}),
					layout.Rigid(func(gtx C) D {
						return toggleRow(th, gtx, &u.runNow, "Start "+appName+" when setup finishes", "Its icon appears in the notification area", true)
					}),
				)
			})
		}),
		layout.Rigid(layout.Spacer{Height: 14}.Layout),
		layout.Rigid(lbl(th, 12, "If SyncTrayzor is running, it is closed and stops starting with Windows (uninstalling "+appName+" puts that back). "+
			"Syncthing's own settings and data are kept. Uninstall from Settings > Apps.", cFaint).Layout),
	)
}

func (u *setupUI) message(gtx C, title string, lines []string, textCol color.NRGBA) D {
	th := u.th
	children := []layout.FlexChild{
		layout.Rigid(bold(lbl(th, 17, title, cText)).Layout),
		layout.Rigid(layout.Spacer{Height: 10}.Layout),
	}
	for _, l := range lines {
		l := l
		children = append(children, layout.Rigid(func(gtx C) D {
			if l == "" {
				return layout.Spacer{Height: 6}.Layout(gtx)
			}
			return layout.Inset{Bottom: 4}.Layout(gtx, lbl(th, 13, l, textCol).Layout)
		}))
	}
	gtx.Constraints.Min = image.Point{}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}
