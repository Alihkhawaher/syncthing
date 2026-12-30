package app

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"gioui.org/widget"
)

// ignoreEditor edits one folder's ignore list (.stignore): a row per line
// with a plain-language description and the flags as switches, a box to
// add patterns (typed, or picked from the folder), ready-made lists, a path
// tester, and a text mode for experts. It lives inside the folder editor,
// which loads and saves it. All its state is touched only on the UI
// goroutine.
type ignoreEditor struct {
	root   string   // the folder's path, for picking
	loaded []string // the list as last loaded or saved (normalised)

	unreadable bool   // the file exists but Syncthing could not read it: never overwrite
	loadErr    string // Syncthing's error about the list

	lines    []syncthing.IgnoreLine
	textMode bool
	text     widget.Editor
	mode     [3]widget.Clickable // toggles, list, text
	tg       ignoreToggles       // ui_toggles.go

	addEd                                 widget.Editor
	addBtn, pickFile, pickFolder, presets widget.Clickable
	helpBtn, openFile                     widget.Clickable
	showHelp                              bool
	testEd                                widget.Editor
	rows                                  []ignRowW
	msg                                   string
	msgErr                                bool

	pick struct {
		open     bool
		rel      string
		dir      bool
		sel      syncthing.PickChoice
		choices  [3]widget.Clickable
		ok, back widget.Clickable
		dlg      dialog
	}
	preset struct {
		open   bool
		checks [][]widget.Bool
		add    []widget.Clickable
		close  widget.Clickable
		dlg    dialog
		list   widget.List
	}
}

type ignRowW struct {
	up, down, remove widget.Clickable
	excl, fold, del  widget.Bool
}

// normIgnore is a list as compared for "changed": blank lines at the end
// don't count, and only blank lines is an empty list.
func normIgnore(lines []string) []string {
	out := syncthing.IgnoreLinesText(syncthing.ParseIgnoreLines(lines))
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func (e *ignoreEditor) reset(root string, f syncthing.IgnoreFile) {
	e.root = root
	e.unreadable = f.Unreadable()
	e.loadErr = f.Error
	e.loaded = normIgnore(f.Lines)
	e.lines = syncthing.ParseIgnoreLines(f.Lines)
	e.textMode = false
	e.msg, e.msgErr = "", false
	e.pick.open, e.preset.open = false, false
	e.tg.reset(root)
}

// current is the list as it would be saved.
func (e *ignoreEditor) current() []string {
	if e.textMode {
		return normIgnore(syncthing.SplitIgnoreText(e.text.Text()))
	}
	return normIgnore(syncthing.IgnoreLinesText(e.lines))
}

func (e *ignoreEditor) dirty() bool {
	return !e.unreadable && (!slices.Equal(e.current(), e.loaded) || e.tg.dirty())
}

// effLines is the list as it stands: the text box in text mode.
func (e *ignoreEditor) effLines() []syncthing.IgnoreLine {
	if e.textMode {
		return syncthing.ParseIgnoreLines(syncthing.SplitIgnoreText(e.text.Text()))
	}
	return e.lines
}

// problems lists the lines Syncthing would not accept.
func (e *ignoreEditor) problems() []string {
	ls := e.effLines()
	probs := syncthing.ListProblems(ls)
	var out []string
	if e.tg.dirty() {
		if p := e.tg.cur.Problem(); p != "" {
			out = append(out, "toggles: "+p)
		}
	}
	for i := range ls {
		if p, ok := probs[i]; ok {
			out = append(out, fmt.Sprintf("line %d: %s", i+1, p))
		}
	}
	return out
}

func (e *ignoreEditor) setMsg(msg string, isErr bool) { e.msg, e.msgErr = msg, isErr }

// count is the number of patterns (not comments or blank lines).
func (e *ignoreEditor) count() int {
	n := 0
	for _, l := range e.effLines() {
		if l.Kind == syncthing.IgnPattern || l.Kind == syncthing.IgnInclude {
			n++
		}
	}
	return n
}

func (e *ignoreEditor) toText() {
	e.text.SetText(strings.Join(syncthing.IgnoreLinesText(e.lines), "\n"))
	e.textMode = true
}

func (e *ignoreEditor) toList() {
	e.lines = syncthing.ParseIgnoreLines(syncthing.SplitIgnoreText(e.text.Text()))
	e.textMode = false
}

func (e *ignoreEditor) addLine(s string) bool {
	if e.textMode {
		e.toList()
	}
	l := syncthing.ParseIgnoreLine(s)
	if l.Kind == syncthing.IgnBlank {
		return false
	}
	for i, x := range e.lines {
		if syncthing.SamePattern(x, l) {
			e.setMsg(fmt.Sprintf("“%s” is already in the list (line %d).", s, i+1), true)
			return false
		}
	}
	e.lines = append(e.lines, l)
	e.setMsg(fmt.Sprintf("Added “%s”. Save to apply it.", l.Raw), false)
	return true
}

// visible are the indexes of the lines shown as rows (blank lines are kept
// in the file, in place, but not shown).
func (e *ignoreEditor) visible() []int {
	var v []int
	for i, l := range e.lines {
		if l.Kind != syncthing.IgnBlank {
			v = append(v, i)
		}
	}
	return v
}

// update handles clicks before anything is drawn, so the rows drawn in this
// frame match the list.
func (e *ignoreEditor) update(gtx C, u *UI, post func(func())) {
	e.addEd.SingleLine, e.addEd.Submit = true, true
	e.testEd.SingleLine = true
	if e.mode[0].Clicked(gtx) && !e.tg.off {
		if e.textMode {
			e.toList()
		}
		e.tg.show = true
	}
	if e.mode[1].Clicked(gtx) {
		if e.textMode {
			e.toList()
		}
		e.tg.show = false
	}
	if e.mode[2].Clicked(gtx) {
		if !e.textMode {
			e.toText()
		}
		e.tg.show = false
	}
	e.updateToggles(gtx, u, post)
	if e.helpBtn.Clicked(gtx) {
		e.showHelp = !e.showHelp
	}
	if e.openFile.Clicked(gtx) && e.root != "" {
		p := filepath.Join(e.root, ".stignore")
		go func() { _ = hiddenCmdVisible("notepad.exe", p) }()
	}
	if (submitted(gtx, &e.addEd) || e.addBtn.Clicked(gtx)) && !e.unreadable {
		s := strings.TrimSpace(e.addEd.Text())
		if s != "" {
			if p := syncthing.LineProblem(syncthing.ParseIgnoreLine(s), syncthing.EscapeCharOf(e.effLines())); p != "" {
				e.setMsg("Not added: "+p, true)
			} else if e.addLine(s) {
				e.addEd.SetText("")
			}
		}
	}
	for _, dir := range []bool{false, true} {
		clk := &e.pickFile
		if dir {
			clk = &e.pickFolder
		}
		if clk.Clicked(gtx) && !e.unreadable {
			dir := dir
			root := e.root
			go func() {
				title := "Choose a file to ignore"
				if dir {
					title = "Choose a folder to ignore"
				}
				p, err := pickPath(title, "Ignore this", root, dir)
				post(func() {
					switch {
					case err == errPickCancelled:
					case err != nil:
						e.setMsg("Could not open the file dialog: "+err.Error(), true)
					case root == "" || !pathInside(p, root) || cleanPath(p) == cleanPath(root):
						e.setMsg("Pick something inside this folder ("+root+").", true)
					default:
						rel, _ := filepath.Rel(root, p)
						e.pick.open, e.pick.rel, e.pick.dir, e.pick.sel = true, rel, dir, syncthing.PickExact
					}
				})
			}()
		}
	}
	if e.presets.Clicked(gtx) && !e.unreadable {
		if e.textMode {
			e.toList()
		}
		e.openPresets()
	}

	if e.textMode {
		return
	}
	if len(e.rows) < len(e.lines) {
		e.rows = append(e.rows, make([]ignRowW, len(e.lines)-len(e.rows))...)
	}
	vis := e.visible()
	for k, i := range vis {
		r := &e.rows[i]
		l := e.lines[i]
		switch {
		case r.up.Clicked(gtx) && k > 0:
			j := vis[k-1]
			e.lines[i], e.lines[j] = e.lines[j], e.lines[i]
			return
		case r.down.Clicked(gtx) && k < len(vis)-1:
			j := vis[k+1]
			e.lines[i], e.lines[j] = e.lines[j], e.lines[i]
			return
		case r.remove.Clicked(gtx):
			e.lines = append(e.lines[:i], e.lines[i+1:]...)
			e.setMsg("Removed “"+l.Raw+"”. Save to apply.", false)
			return
		}
		if l.FlagsEditable() {
			r.excl.Value, r.fold.Value, r.del.Value = l.Exclude, l.Fold, l.Delete
			// Update reports a click and flips Value.
			c1, c2, c3 := r.excl.Update(gtx), r.fold.Update(gtx), r.del.Update(gtx)
			if c1 || c2 || c3 {
				e.lines[i] = l.WithFlags(r.excl.Value, r.fold.Value, r.del.Value)
			}
		}
	}
}

func (e *ignoreEditor) openPresets() {
	e.preset.open = true
	e.preset.checks = make([][]widget.Bool, len(syncthing.IgnorePresets))
	e.preset.add = make([]widget.Clickable, len(syncthing.IgnorePresets))
	for i, p := range syncthing.IgnorePresets {
		e.preset.checks[i] = make([]widget.Bool, len(p.Lines))
		for j, l := range p.Lines {
			e.preset.checks[i][j].Value = !l.Off && !syncthing.HasIgnoreLine(e.lines, syncthing.ParseIgnoreLine(l.Line))
		}
	}
}
