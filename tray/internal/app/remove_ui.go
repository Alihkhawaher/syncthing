package app

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The uninstall page ("sttray.exe uninstall", which Settings > Apps runs):
// what goes, what stays, and nothing is removed before Uninstall is clicked.

type removeStep int

const (
	removeAsk removeStep = iota
	removeRunning
	removeDone
	removeFailed
)

type removeUI struct {
	th      *material.Theme
	lang    setupLang
	logo    paint.ImageOp
	project string
	local   string // the app's settings and logs of this PC
	home    string // Syncthing's own folder

	mu                           sync.Mutex
	win                          *app.Window
	step                         removeStep
	binSize, localSize, homeSize int64
	warnings                     []string
	err                          error
	done                         chan struct{}
	uninstall, cancel, close     widget.Clickable
	settingsToo                  widget.Bool
	list                         layout.List
}

func newRemoveUI(l setupLang, project string, purge bool) *removeUI {
	u := &removeUI{th: newTheme(), lang: l, project: project, local: dataDirFor(project)}
	u.logo = paint.NewImageOp(appIcon(96))
	u.settingsToo.Value = purge
	u.list.Axis = layout.Vertical
	u.home = loadSettingsFrom(filepath.Join(u.local, "settings.json")).SyncthingHome
	if u.home == "" {
		u.home = filepath.Join(os.Getenv("LOCALAPPDATA"), "Syncthing")
	}
	return u
}

// measure fills in the sizes while the page is already there.
func (u *removeUI) measure() {
	b, l, h := folderSize(filepath.Join(u.project, "bin")), folderSize(u.local), folderSize(u.home)
	u.mu.Lock()
	u.binSize, u.localSize, u.homeSize = b, l, h
	w := u.win
	u.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (u *removeUI) start() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.step != removeAsk {
		return
	}
	u.step, u.done = removeRunning, make(chan struct{})
	purge, done := u.settingsToo.Value, u.done
	go func() {
		defer close(done)
		lines, err := loggedUninstall(u.project, purge)
		u.mu.Lock()
		u.step, u.err, u.warnings = removeDone, err, warningsIn(lines)
		if err != nil {
			u.step = removeFailed
		}
		w := u.win
		u.mu.Unlock()
		if w != nil {
			w.Invalidate()
		}
	}()
}

func (u *removeUI) run() {
	startSetupTheme(u.th)
	go u.measure()
	runSetupWindow(u.lang.say("Uninstall "+appName, "إزالة "+appName),
		func(w *app.Window) { u.mu.Lock(); u.win = w; u.mu.Unlock() },
		u.layout,
		func() chan struct{} { u.mu.Lock(); defer u.mu.Unlock(); return u.done })
}

func (u *removeUI) layout(gtx C, w *app.Window) D {
	gtx = u.lang.apply(gtx)
	if u.uninstall.Clicked(gtx) {
		u.start()
	}
	if (u.cancel.Clicked(gtx) || u.close.Clicked(gtx)) && w != nil {
		w.Perform(system.ActionClose)
	}
	u.mu.Lock()
	step, err, warnings := u.step, u.err, u.warnings
	bin, local, home := u.binSize, u.localSize, u.homeSize
	u.mu.Unlock()

	th, l := u.th, u.lang
	var cards []layout.FlexChild
	switch step {
	case removeAsk:
		cards = append(cards,
			setupCard(column(
				u.section(l.say("REMOVED", "يُحذف")),
				u.place(l.say("Program", "البرنامج"), filepath.Join(u.project, "bin"), bin),
			)),
			setupCard(column(
				u.section(l.say("STAYS", "يبقى")),
				layout.Rigid(lbl(th, 14, l.say("Your synced files, where they are", "ملفاتك التي تُزامَن، في أماكنها"), cText).Layout),
				gapY(4),
				u.place(l.say("Folders and devices", "المجلدات والأجهزة"), u.home, home),
				u.place(l.say("App settings", "إعدادات التطبيق"), u.local, local),
			)),
			layout.Rigid(func(gtx C) D {
				return l.start(gtx, layout.Rigid(setupTick(th, l, &u.settingsToo, l.say("Delete the app settings and logs too", "حذف إعدادات التطبيق وسجلاته أيضاً"))))
			}),
			gapY(12),
			layout.Rigid(func(gtx C) D {
				return l.start(gtx,
					layout.Rigid(func(gtx C) D {
						return button(th, gtx, &u.uninstall, btnDanger, l.say("Uninstall", "إزالة التثبيت"), true)
					}),
					gapX(8),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &u.cancel, btnGhost, l.say("Cancel", "إلغاء"), true) }),
				)
			}),
		)
	case removeRunning:
		cards = append(cards, setupCard(column(
			layout.Rigid(lbl(th, 14, l.say("Uninstalling… Syncthing is stopped first; that can take up to a minute.",
				"جارٍ إزالة التثبيت… يُوقَف Syncthing أولاً، وقد يستغرق ذلك دقيقة."), cText).Layout),
		)))
	case removeDone:
		rows := []layout.FlexChild{
			layout.Rigid(bold(lbl(th, 17, l.say(appName+" is uninstalled", "أُزيل "+appName), cText)).Layout),
			gapY(6),
			layout.Rigid(lbl(th, 14, l.say("Your synced files are where they were.", "ملفاتك التي كانت تُزامَن باقية في أماكنها."), cMuted).Layout),
		}
		cards = append(cards, setupCard(column(append(rows, warningRows(th, warnings)...)...)), u.closeButton())
	case removeFailed:
		cards = append(cards, setupCard(column(
			layout.Rigid(bold(lbl(th, 17, l.say("Uninstalling could not finish", "لم تكتمل إزالة التثبيت"), cText)).Layout),
			gapY(6),
			layout.Rigid(latin(lbl(th, 13, err.Error(), cRedText).Layout)),
		)), u.closeButton())
	}
	paint.Fill(gtx.Ops, cBg)
	return layout.UniformInset(22).Layout(gtx, func(gtx C) D {
		return u.list.Layout(gtx, 1, func(gtx C, _ int) D {
			title := l.say("Uninstall "+appName, "إزالة "+appName)
			head := []layout.FlexChild{layout.Rigid(setupHead(th, l, u.logo, title, l.say("by "+appMaker, "من "+appMaker), version)), gapY(16)}
			return column(append(head, cards...)...)(gtx)
		})
	})
}

func (u *removeUI) section(words string) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		return layout.Inset{Bottom: 6}.Layout(gtx, bold(lbl(u.th, 11.5, words, cFaint)).Layout)
	})
}

// place is one line: what it is, where, how large.
func (u *removeUI) place(name, dir string, size int64) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
			sizeText := ""
			if size > 0 {
				sizeText = sizeWords(size)
			}
			return u.lang.row(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(140)
					return lbl(u.th, 14, name, cText).Layout(gtx)
				}),
				layout.Flexed(1, latin(oneLine(lbl(u.th, 12.5, dir, cMuted)).Layout)),
				gapX(10),
				layout.Rigid(latin(lbl(u.th, 12.5, sizeText, cFaint).Layout)),
			)
		})
	})
}

func (u *removeUI) closeButton() layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		return u.lang.start(gtx, layout.Rigid(func(gtx C) D {
			return button(u.th, gtx, &u.close, btnPrimary, u.lang.say("Close", "إغلاق"), true)
		}))
	})
}

// warningsIn picks what the user has to know out of install's or uninstall's
// report; the whole of it is in setup.log.
func warningsIn(lines []string) []string {
	var out []string
	for _, s := range lines {
		if w, ok := strings.CutPrefix(s, "Warning: "); ok {
			out = append(out, w)
		}
	}
	return out
}

func warningRows(th *material.Theme, warnings []string) []layout.FlexChild {
	var out []layout.FlexChild
	for _, s := range warnings {
		out = append(out, gapY(6), layout.Rigid(latin(lbl(th, 13, s, hueText(cAmber)).Layout)))
	}
	return out
}
