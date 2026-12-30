package app

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/sys/windows/registry"
)

// The setup program (TechnlovSync-Setup-<version>.exe; entry point in
// setup_main.go). One page, as in Technlov's other installers: what this PC
// has, the folder, the icons, Install. An installed one makes the same file
// an update: its folder is shown and nothing is asked. It carries sttray.exe
// and syncthing.exe in a zip and installs them with the same install() as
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
	closeLog := openSetupLog(dir)
	defer closeLog()
	logSetup("setup %s: folder %s, options %+v", version, dir, opt)
	opt.at(stageUnpack)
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
	logSetup("setup: %s (err=%v)", strings.Join(lines, " | "), err)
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
	lang    setupLang
	logo    paint.ImageOp
	payload []byte
	fixed   bool // opened on an install: it is updated where it is

	mu           sync.Mutex
	win          *app.Window
	facts        setupFacts
	looked       bool   // facts are about the folder in the box
	asked        string // the folder that is being looked at
	step         setupStep
	stage        installStage
	warnings     []string
	err          error
	picked       string        // a folder from the dialog, for the box
	shownFailure bool          // the page has said that it failed
	done         chan struct{} // closed when an install finishes

	// The window's own goroutine only.
	dir                          widget.Editor
	shown                        string // the box's text the facts were asked for
	change, install, close, open widget.Clickable
	desk, startMenu, auto        widget.Bool
	list                         layout.List
}

func newSetupUI(l setupLang, payload []byte, dir string, fixed bool) *setupUI {
	u := &setupUI{th: newTheme(), lang: l, payload: payload, fixed: fixed}
	u.logo = paint.NewImageOp(appIcon(96))
	u.list.Axis = layout.Vertical
	u.dir.SingleLine = true
	u.dir.SetText(dir)
	// The ticks are for a new install only; an update keeps what it has.
	u.desk.Value, u.startMenu.Value, u.auto.Value = true, true, true
	return u
}

// look finds out about the folder in the box, off the window's goroutine: a
// drive that is asleep or gone takes its time.
func (u *setupUI) look(dir string) {
	u.mu.Lock()
	u.looked, u.asked = false, dir
	u.mu.Unlock()
	go func() { u.setFacts(lookAtSetup(u.payload, dir)) }()
}

func (u *setupUI) setFacts(f setupFacts) {
	u.mu.Lock()
	if f.Dir != u.asked { // typed over since: too late
		u.mu.Unlock()
		return
	}
	u.facts, u.looked = f, true
	w := u.win
	u.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (u *setupUI) startInstall(dir string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.step == setupRunning {
		return
	}
	u.step, u.stage, u.done = setupRunning, stageUnpack, make(chan struct{})
	opt := defaultInstallOptions(dir) // an update keeps the choices it has
	if !u.facts.There {
		opt.DesktopIcon, opt.StartMenuIcon, opt.Autostart = u.desk.Value, u.startMenu.Value, u.auto.Value
	}
	opt.Stage = func(s installStage) {
		u.mu.Lock()
		u.stage = s
		w := u.win
		u.mu.Unlock()
		if w != nil {
			w.Invalidate()
		}
	}
	done := u.done
	go func() {
		defer close(done)
		lines, err := runInstallFromPayload(u.payload, dir, opt)
		u.mu.Lock()
		u.step, u.err, u.warnings = setupDone, err, warningsIn(lines)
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
// finished first, and a failure nobody could see is said in a message box.
func (u *setupUI) run() {
	startSetupTheme(u.th)
	runSetupWindow(u.lang.say(setupAppName+" setup", "تثبيت "+setupAppName),
		func(w *app.Window) { u.mu.Lock(); u.win = w; u.mu.Unlock() },
		u.layout,
		func() chan struct{} { u.mu.Lock(); defer u.mu.Unlock(); return u.done })
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.step == setupFailed && !u.shownFailure {
		messageBox(setupAppName+" setup", "Setup could not finish: "+u.err.Error(), true)
	}
}

func (u *setupUI) layout(gtx C, w *app.Window) D {
	gtx = u.lang.apply(gtx)
	u.mu.Lock()
	if u.picked != "" {
		u.dir.SetText(u.picked)
		u.picked = ""
	}
	u.mu.Unlock()
	dir := strings.TrimSpace(u.dir.Text())
	if dir != u.shown {
		u.shown = dir
		u.look(dir)
	}
	u.mu.Lock()
	step, stage, facts, looked, warnings, err := u.step, u.stage, u.facts, u.looked && u.facts.Dir == dir, u.warnings, u.err
	u.mu.Unlock()

	if u.change.Clicked(gtx) && step == setupForm {
		go u.pick(dir)
	}
	if u.install.Clicked(gtx) && step == setupForm && looked && facts.mayInstall() {
		u.startInstall(dir)
		step = setupRunning
	}
	if u.close.Clicked(gtx) && step != setupRunning && w != nil {
		w.Perform(system.ActionClose)
	}
	if u.open.Clicked(gtx) && step == setupDone {
		_ = launchDetached(filepath.Join(dir, "bin", "sttray.exe")) // a running one shows its window
		if w != nil {
			w.Perform(system.ActionClose)
		}
	}

	th, l := u.th, u.lang
	head := []layout.FlexChild{
		layout.Rigid(setupHead(th, l, u.logo, setupAppName, l.say("by "+appMaker, "من "+appMaker), version)),
		gapY(16),
	}
	var cards []layout.FlexChild
	foot := func(gtx C) D { return D{} }
	switch step {
	case setupForm:
		cards = append(cards, u.pcCard(facts, looked), u.folderCard(facts, looked))
		if !looked || !facts.There {
			cards = append(cards, u.choicesCard())
		}
		foot = u.foot(facts, looked)
	case setupRunning:
		cards = append(cards, setupCard(column(
			layout.Rigid(lbl(th, 14, stage.words(l), cText).Layout),
			gapY(10),
			layout.Rigid(func(gtx C) D { return progress(gtx, stage.part(), cAccent) }),
		)))
	case setupDone:
		title := l.say(setupAppName+" is installed", "تم تثبيت "+setupAppName)
		says := l.say("It runs already: its round icon is in the notification area, next to the clock.",
			"بدأ عمله، وأيقونته الدائرية في منطقة الإعلام بجانب الساعة.")
		if facts.There {
			title = l.say(setupAppName+" is up to date", "تم تحديث "+setupAppName)
			says = l.say("Your folders, devices and settings are as they were.", "مجلداتك وأجهزتك وإعداداتك كما كانت.")
		}
		rows := []layout.FlexChild{
			layout.Rigid(bold(lbl(th, 17, title, cText)).Layout),
			gapY(6),
			layout.Rigid(lbl(th, 14, says, cMuted).Layout),
		}
		rows = append(rows, warningRows(th, warnings)...)
		cards = append(cards, setupCard(column(rows...)), u.buttons(
			func(gtx C) D {
				return button(th, gtx, &u.open, btnPrimary, l.say("Open "+setupAppName, "فتح "+setupAppName), true)
			},
			func(gtx C) D { return button(th, gtx, &u.close, btnGhost, l.say("Close", "إغلاق"), true) }))
	case setupFailed:
		u.mu.Lock()
		u.shownFailure = true
		u.mu.Unlock()
		cards = append(cards, setupCard(column(
			layout.Rigid(bold(lbl(th, 17, l.say("Setup could not finish", "لم يكتمل التثبيت"), cText)).Layout),
			gapY(6),
			layout.Rigid(latin(lbl(th, 13, err.Error(), cRedText).Layout)),
		)), u.buttons(func(gtx C) D { return button(th, gtx, &u.close, btnPrimary, l.say("Close", "إغلاق"), true) }))
	}

	paint.Fill(gtx.Ops, cBg)
	return layout.UniformInset(22).Layout(gtx, column(
		layout.Flexed(1, func(gtx C) D {
			return u.list.Layout(gtx, 1, func(gtx C, _ int) D { return column(append(head, cards...)...)(gtx) })
		}),
		layout.Rigid(foot),
	))
}

func (u *setupUI) buttons(all ...layout.Widget) layout.FlexChild {
	var row []layout.FlexChild
	for i, b := range all {
		if i > 0 {
			row = append(row, gapX(8))
		}
		row = append(row, layout.Rigid(b))
	}
	return layout.Rigid(func(gtx C) D { return u.lang.start(gtx, row...) })
}

// pick asks for a folder. The dialog doesn't block the window: a pick that
// comes after Install was clicked is too late and is ignored.
func (u *setupUI) pick(dir string) {
	p, err := pickPath(u.lang.say("Install "+appName+" in", "مجلد تثبيت "+appName), u.lang.say("Choose", "اختيار"), filepath.Dir(dir), true)
	if err != nil {
		return
	}
	u.mu.Lock()
	if u.step == setupForm {
		u.picked = setupDirFor(p)
	}
	w := u.win
	u.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (u *setupUI) pcCard(f setupFacts, looked bool) layout.FlexChild {
	if !looked {
		return setupCard(lbl(u.th, 13.5, u.lang.say("Looking at this PC…", "جارٍ فحص هذا الجهاز…"), cFaint).Layout)
	}
	var rows []layout.FlexChild
	for _, line := range f.lines(u.lang) {
		rows = append(rows, checkLine(u.th, u.lang, line.col, line.words))
	}
	if len(rows) == 0 {
		return layout.Rigid(func(gtx C) D { return D{} })
	}
	return setupCard(column(rows...))
}

func (u *setupUI) folderCard(f setupFacts, looked bool) layout.FlexChild {
	th, l := u.th, u.lang
	rows := []layout.FlexChild{
		layout.Rigid(bold(lbl(th, 11.5, l.say("FOLDER", "المجلد"), cFaint)).Layout),
		gapY(8),
	}
	if u.fixed {
		return setupCard(column(append(rows, layout.Rigid(func(gtx C) D {
			return l.start(gtx, layout.Rigid(latin(lbl(th, 13.5, u.dir.Text(), cText).Layout)))
		}))...))
	}
	rows = append(rows, layout.Rigid(func(gtx C) D {
		return l.row(gtx,
			layout.Flexed(1, latin(func(gtx C) D {
				return boxFull(gtx, cBg, 8, 10, func(gtx C) D {
					e := material.Editor(th, &u.dir, "")
					e.Color, e.HintColor, e.TextSize = cText, cFaint, unit.Sp(13)
					return e.Layout(gtx)
				})
			})),
			gapX(8),
			layout.Rigid(func(gtx C) D { return button(th, gtx, &u.change, btnGhost, l.say("Change…", "تغيير…"), true) }),
		)
	}))
	if !looked || !f.There {
		rows = append(rows, gapY(8), layout.Rigid(lbl(th, 12, l.say(
			"Holds the program and its own settings. You choose the folders to sync later, in the app.",
			"فيه البرنامج وإعداداته. أما المجلدات التي تُزامَن فتختارها لاحقاً من التطبيق."), cFaint).Layout))
	}
	return setupCard(column(rows...))
}

func (u *setupUI) choicesCard() layout.FlexChild {
	th, l := u.th, u.lang
	return setupCard(column(
		layout.Rigid(func(gtx C) D {
			return l.start(gtx,
				layout.Rigid(lbl(th, 14, l.say("Shortcuts", "الاختصارات"), cText).Layout),
				gapX(20),
				layout.Rigid(setupTick(th, l, &u.startMenu, l.say("Start menu", "قائمة ابدأ"))),
				gapX(20),
				layout.Rigid(setupTick(th, l, &u.desk, l.say("Desktop", "سطح المكتب"))),
			)
		}),
		gapY(4),
		layout.Rigid(func(gtx C) D {
			return l.row(gtx,
				layout.Rigid(setupTick(th, l, &u.auto, l.say("Start with Windows", "التشغيل مع بدء Windows"))),
				gapX(10),
				layout.Flexed(1, lbl(th, 12, l.say("so your folders stay in sync", "لتبقى مجلداتك متزامنة"), cFaint).Layout),
			)
		}),
	))
}

func (u *setupUI) foot(f setupFacts, looked bool) layout.Widget {
	th, l := u.th, u.lang
	does := l.say("Install", "تثبيت")
	says := ""
	if f.Need > 0 {
		says = l.say("Needs "+sizeWords(f.Need)+". ", "يحتاج إلى "+arabicBytes(f.Need)+". ")
	}
	says += l.say("No administrator is asked for.", "لا يتطلب صلاحيات المسؤول.")
	if looked && f.There {
		stay := l.say("Your folders, devices and settings stay.", "ستبقى مجلداتك وأجهزتك وإعداداتك.")
		switch {
		case f.newerThere():
			return func(gtx C) D {
				return l.row(gtx,
					layout.Flexed(1, lbl(th, 13, l.say("A newer version is installed: "+f.Version+".", "الإصدار المثبّت أحدث: "+ltrText(f.Version)+"."), cText).Layout),
					gapX(12),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &u.close, btnPrimary, l.say("Close", "إغلاق"), true) }),
				)
			}
		case f.Version == version:
			does, says = l.say("Install again", "إعادة التثبيت"), l.say("This version is installed. ", "هذا الإصدار مثبّت. ")+stay
		case f.Version == "":
			does, says = l.say("Update", "تحديث"), stay
		default:
			does, says = l.say("Update", "تحديث"), l.say(f.Version+" is installed. ", "الإصدار المثبّت "+ltrText(f.Version)+". ")+stay
		}
	}
	return func(gtx C) D {
		return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
			return l.row(gtx,
				layout.Flexed(1, lbl(th, 12.5, says, cFaint).Layout),
				gapX(12),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &u.install, btnPrimary, does, looked && f.mayInstall()) }),
			)
		})
	}
}

// words and part: what the page says while it installs.
func (s installStage) words(l setupLang) string {
	switch s {
	case stageClose:
		return l.say("Closing the running program… that can take up to a minute.", "جارٍ إغلاق البرنامج المفتوح… قد يستغرق ذلك دقيقة.")
	case stageCopy:
		return l.say("Copying the programs…", "جارٍ نسخ البرنامج…")
	case stageIcons, stageStart:
		return l.say("Almost done…", "على وشك الانتهاء…")
	}
	return l.say("Unpacking…", "جارٍ فك الملفات…")
}

func (s installStage) part() float64 { return float64(s+1) / float64(stageStart+2) }
