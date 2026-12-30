package app

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The Toggles view of a folder's ignore list: a switch for each kind of
// thing people don't want synced, with how much it would skip, and a tick
// for each live database. What is on is kept in .stignore-shared, which
// syncs, so the folder's other devices can use the same choice (see
// syncthing/toggles.go).

type ignoreToggles struct {
	show     bool // the Toggles view, not List or Text
	off      bool // a new folder: no toggles until it exists
	inited   bool
	cur      syncthing.SharedIgnores
	loaded   syncthing.SharedIgnores
	readErr  string
	folderID string

	sw      []widget.Bool
	detail  []widget.Clickable
	open    []bool
	lines   [][]widget.Bool
	dbs     map[string]*widget.Bool
	useThem widget.Clickable
	recBtn  widget.Clickable
	allBtn  widget.Clickable
	allDBs  bool

	impact    *syncthing.IgnoreImpact
	impactErr bool
	counting  bool
	wanted    bool

	coverKey string
	covered  [][]bool
}

var errTogglesChanged = errors.New("the toggles were changed on another device meanwhile")

func readSharedIgnores(root string) (syncthing.SharedIgnores, error) {
	if root == "" {
		return syncthing.SharedIgnores{}, nil
	}
	bs, err := os.ReadFile(filepath.Join(root, syncthing.SharedIgnoreFile))
	if errors.Is(err, os.ErrNotExist) {
		return syncthing.SharedIgnores{}, nil
	}
	if err != nil {
		return syncthing.SharedIgnores{}, err
	}
	return syncthing.ParseSharedIgnores(string(bs)), nil
}

// writeSharedIgnores replaces the file in one step. Unless force is set it
// refuses when the file is no longer what was loaded.
func writeSharedIgnores(root string, loaded syncthing.SharedIgnores, text string, force bool) error {
	now, err := readSharedIgnores(root)
	if err != nil {
		return err
	}
	if !force && (now.Exists != loaded.Exists || now.Text != loaded.Text) && now.Text != text {
		return errTogglesChanged
	}
	if now.Exists && now.Text == text {
		return nil
	}
	tmp := filepath.Join(root, syncthing.SharedIgnoreTemp)
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(root, syncthing.SharedIgnoreFile)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// togglesToSave tells whether the shared file must be written before a list
// with these lines is saved: the toggles changed, or the list names the file
// and it isn't there (switched on and off again before the first save), which
// would make Syncthing stop the folder. A missing file is written without
// asking (over): there is no choice of another device to lose.
func togglesToSave(root string, lines []string, dirty bool) (need, over bool) {
	if dirty {
		return true, false
	}
	if !syncthing.UsesShared(syncthing.ParseIgnoreLines(lines)) {
		return false, false
	}
	_, err := os.Stat(filepath.Join(root, syncthing.SharedIgnoreFile))
	missing := errors.Is(err, os.ErrNotExist)
	return missing, missing
}

func (t *ignoreToggles) reset(root string) {
	s, err := readSharedIgnores(root)
	t.readErr = ""
	if err != nil {
		t.readErr = err.Error()
	}
	t.loaded, t.cur = s, s.Clone()
	t.coverKey = ""
	if !t.inited {
		t.inited = true
		t.show = !t.off
		n := len(syncthing.IgnoreToggles)
		t.sw, t.detail, t.open = make([]widget.Bool, n), make([]widget.Clickable, n), make([]bool, n)
		t.lines = make([][]widget.Bool, n)
		for i, x := range syncthing.IgnoreToggles {
			t.lines[i] = make([]widget.Bool, len(x.Lines))
		}
		t.dbs = map[string]*widget.Bool{}
	}
}

func (t *ignoreToggles) dirty() bool { return t.cur.Build() != t.loaded.Build() }

// foreign: another device chose toggles, and this one doesn't use them yet.
// Nothing here is switched until the user says so.
func (e *ignoreEditor) foreign() bool {
	return len(e.tg.loaded.Names()) > 0 && !syncthing.UsesShared(e.lines)
}

// refreshCover works out what the user's own lines already do, when they
// have changed.
func (e *ignoreEditor) refreshCover() {
	t := &e.tg
	key := strings.Join(syncthing.IgnoreLinesText(e.lines), "\n")
	if t.covered != nil && key == t.coverKey {
		return
	}
	root := e.root
	c := syncthing.NewIgnoreCover(e.lines, func(rel string) bool {
		_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
		return err == nil
	})
	t.coverKey, t.covered = key, make([][]bool, len(syncthing.IgnoreToggles))
	for i, x := range syncthing.IgnoreToggles {
		t.covered[i] = make([]bool, len(x.Lines))
		for j, l := range x.Lines {
			t.covered[i][j] = c.Covers(l.Line)
		}
	}
}

type toggleState struct {
	on      bool // through the shared file
	own     int  // usual lines the user's own list covers
	usual   int
	covered bool // all of them: nothing left to switch
}

func (e *ignoreEditor) toggleState(i int) toggleState {
	x := syncthing.IgnoreToggles[i]
	st := toggleState{on: syncthing.UsesShared(e.lines) && len(e.tg.cur.Lines(x.ID)) > 0}
	for j, l := range x.Lines {
		if l.Off {
			continue
		}
		st.usual++
		if e.tg.covered[i][j] {
			st.own++
		}
	}
	st.covered = st.own == st.usual
	return st
}

func (e *ignoreEditor) setToggle(i int, on bool) {
	x := syncthing.IgnoreToggles[i]
	var ls []string
	if on {
		for _, l := range x.Lines {
			if !l.Off {
				ls = append(ls, l.Line)
			}
		}
		e.lines = syncthing.WithShared(e.lines)
	}
	e.tg.cur.Set(x.ID, x.Name, ls)
}

func (e *ignoreEditor) updateToggles(gtx C, u *UI, post func(func())) {
	t := &e.tg
	if t.off || e.unreadable || !t.inited {
		return
	}
	if t.wanted && t.impact == nil && !t.counting && !t.impactErr {
		t.counting = true
		api, id := u.fo.api(u), t.folderID
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
			defer cancel()
			im, err := api.IgnoreImpact(ctx, id)
			post(func() {
				t.counting = false
				if err != nil {
					t.impactErr = true // an older Syncthing: the toggles work without the counts
					return
				}
				t.impact = &im
			})
		}()
	}
	if !t.show {
		return
	}
	e.refreshCover()
	if e.foreign() {
		if t.useThem.Clicked(gtx) {
			e.lines = syncthing.WithShared(e.lines)
			e.setMsg("This PC will use the same toggles. Save to apply.", false)
		}
		return
	}
	if t.recBtn.Clicked(gtx) {
		for i, x := range syncthing.IgnoreToggles {
			if st := e.toggleState(i); x.Recommended && !st.on && !st.covered {
				e.setToggle(i, true)
			}
		}
	}
	for i, x := range syncthing.IgnoreToggles {
		st := e.toggleState(i)
		t.sw[i].Value = st.on || st.covered
		if t.sw[i].Update(gtx) && (st.on || !st.covered) {
			e.setToggle(i, !st.on)
			e.setMsg("", false)
		}
		if t.detail[i].Clicked(gtx) {
			t.open[i] = !t.open[i]
		}
		for j, l := range x.Lines {
			b := &t.lines[i][j]
			has := t.cur.Has(x.ID, l.Line)
			b.Value = has || t.covered[i][j]
			if b.Update(gtx) && (has || !t.covered[i][j]) {
				if !has {
					e.lines = syncthing.WithShared(e.lines)
				}
				t.cur.SetLine(x.ID, x.Name, l.Line, !has)
			}
		}
	}
	if t.allBtn.Clicked(gtx) {
		t.allDBs = !t.allDBs
	}
	on := t.cur.Databases()
	for p, b := range t.dbs {
		is := slices.Contains(on, p)
		b.Value = is
		if b.Update(gtx) {
			if !is {
				e.lines = syncthing.WithShared(e.lines)
			}
			t.cur.SetDatabase(p, !is)
		}
	}
}

func countText(c syncthing.ImpactCount) string {
	s := thousands(c.Files) + " files"
	if c.Files == 1 {
		s = "1 file"
	}
	if c.Bytes == 0 { // the index keeps no size for files that are ignored already
		return s
	}
	return s + " (" + humanBytes(c.Bytes) + ")"
}

func (e *ignoreEditor) toggleItems(u *UI) []layout.Widget {
	th, t := u.th, &e.tg
	if !t.wanted {
		t.wanted = true
		u.Invalidate()
	}
	e.refreshCover()
	if t.readErr != "" {
		return []layout.Widget{func(gtx C) D {
			return note(th, gtx, cRed, "The shared toggles ("+syncthing.SharedIgnoreFile+") could not be read, so they can't be changed here: "+t.readErr)
		}}
	}
	var items []layout.Widget
	foreign := e.foreign()
	if foreign {
		items = append(items, func(gtx C) D {
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
				return boxFull(gtx, tint(cAccent, cCard, 0.12), 10, 14, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, lbl(th, 14, "Another device of this folder switched on: "+strings.Join(t.loaded.Names(), ", ")+". This PC doesn't use these yet.", cText).Layout),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Rigid(func(gtx C) D { return button(th, gtx, &t.useThem, btnPrimary, "Use them here too", true) }),
					)
				})
			})
		})
	}
	anyRec := false
	for i, x := range syncthing.IgnoreToggles {
		st := e.toggleState(i)
		anyRec = anyRec || x.Recommended && !st.on && !st.covered
	}
	if anyRec && !foreign {
		items = append(items, func(gtx C) D {
			return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D {
				return layout.Flex{}.Layout(gtx, layout.Rigid(func(gtx C) D {
					return button(th, gtx, &t.recBtn, btnGhost, "Switch on the recommended ones", true)
				}))
			})
		})
	}
	for i := range syncthing.IgnoreToggles {
		items = append(items, func(gtx C) D {
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return e.toggleCard(th, gtx, i, foreign) })
		})
	}
	return append(items, func(gtx C) D { return e.databaseCard(th, gtx, foreign) })
}

func (e *ignoreEditor) toggleCard(th *material.Theme, gtx C, i int, locked bool) D {
	t, x, st := &e.tg, syncthing.IgnoreToggles[i], e.toggleState(i)
	status, col := "", cMuted
	switch {
	case locked:
	case st.covered && !st.on:
		status, col = "On through your own lines in the list. Change it there.", cGreen
	default:
		if t.impact != nil {
			if c, ok := t.impact.Of(x); ok && c.Files > 0 {
				if st.on {
					status = "Skips " + countText(c) + ". Nothing is deleted."
				} else {
					status = "Would skip " + countText(c) + "."
				}
			} else if ok && !st.on {
				status = "Nothing like this is synced now."
			}
		} else if t.counting {
			status = "Counting files…"
		}
		if st.own > 0 && !st.on {
			status = strings.TrimSpace(fmt.Sprintf("Your own lines already cover %d of %d. ", st.own, st.usual) + status)
		}
	}
	return boxFull(gtx, cCard, 12, 14, func(gtx C) D {
		ch := []layout.FlexChild{layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(bold(lbl(th, 15, x.Name, cText)).Layout),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Rigid(func(gtx C) D {
									if !x.Recommended {
										return D{}
									}
									return tag(th, gtx, cGreen, "Recommended")
								}),
							)
						}),
						rowGap(3),
						layout.Rigid(lbl(th, 13, x.About, cMuted).Layout),
						layout.Rigid(func(gtx C) D {
							if x.Caution == "" {
								return D{}
							}
							return layout.Inset{Top: 3}.Layout(gtx, lbl(th, 13, x.Caution, tintText(cAmber)).Layout)
						}),
						layout.Rigid(func(gtx C) D {
							if status == "" {
								return D{}
							}
							return layout.Inset{Top: 3}.Layout(gtx, lbl(th, 13, status, tintText(col)).Layout)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(func(gtx C) D {
					txt := "Details"
					if t.open[i] {
						txt = "Hide"
					}
					return button(th, gtx, &t.detail[i], btnSubtle, txt, !locked)
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D {
					t.sw[i].Value = st.on || st.covered
					if locked || st.covered && !st.on {
						gtx = gtx.Disabled()
					}
					s := material.Switch(th, &t.sw[i], x.Name)
					s.Color.Enabled, s.Color.Disabled, s.Color.Track = cAccent, cFaint, cBorder
					return s.Layout(gtx)
				}),
			)
		})}
		if t.open[i] && !locked {
			ch = append(ch, rowGap(6))
			for j, l := range x.Lines {
				ch = append(ch, layout.Rigid(func(gtx C) D {
					sub := syncthing.DescribeIgnoreLine(syncthing.ParseIgnoreLine(l.Line))
					own := t.covered[i][j]
					if own {
						sub += " · your own lines already cover it"
					} else if l.Note != "" {
						sub += " · careful: " + l.Note
					}
					has := t.cur.Has(x.ID, l.Line)
					t.lines[i][j].Value = has || own
					if own && !has {
						gtx = gtx.Disabled()
					}
					return checkRow(th, gtx, &t.lines[i][j], syncthing.ParseIgnoreLine(l.Line).Pattern, sub)
				}))
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
	})
}

const (
	fewDatabases   = 6
	liveWithinDays = 7
)

// shownDatabases are the ones switched off for syncing, then the live ones:
// changed in the last week, the newest first (all of them on request).
func (t *ignoreToggles) shownDatabases() (rows []syncthing.ImpactDatabase, more int) {
	on := t.cur.Databases()
	for _, p := range on {
		row := syncthing.ImpactDatabase{Path: p}
		if t.impact != nil {
			for _, d := range t.impact.Databases {
				if d.Path == p {
					row = d
				}
			}
		}
		rows = append(rows, row)
	}
	if t.impact == nil {
		return rows, 0
	}
	n := 0
	for _, d := range t.impact.Databases {
		if slices.Contains(on, d.Path) {
			continue
		}
		at, _ := time.Parse(time.RFC3339, d.Modified)
		if !t.allDBs && (n >= fewDatabases || time.Since(at) > liveWithinDays*24*time.Hour) {
			more++
			continue
		}
		n++
		rows = append(rows, d)
	}
	return rows, more
}

func (e *ignoreEditor) databaseCard(th *material.Theme, gtx C, locked bool) D {
	t := &e.tg
	rows, more := t.shownDatabases()
	return boxFull(gtx, cCard, 12, 14, func(gtx C) D {
		ch := []layout.FlexChild{
			layout.Rigid(bold(lbl(th, 15, "Live databases", cText)).Layout),
			rowGap(3),
			layout.Rigid(lbl(th, 13, "A database a program keeps open changes while it is copied, so the copy can be broken, and it fails and retries all day. Tick the ones that should stay on the PC that uses them.", cMuted).Layout),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 3}.Layout(gtx, lbl(th, 13, "A ticked database no longer has a copy on your other devices. Make sure it is backed up another way.", tintText(cAmber)).Layout)
			}),
			rowGap(6),
		}
		if len(rows) == 0 && more == 0 {
			s := "No open databases found in this folder."
			switch {
			case t.impactErr:
				s = "The databases can't be listed: this needs the Syncthing that comes with this app."
			case t.impact == nil:
				s = "Looking for databases…"
			}
			ch = append(ch, layout.Rigid(lbl(th, 13, s, cFaint).Layout))
		}
		on := t.cur.Databases()
		for _, d := range rows {
			b := t.dbs[d.Path]
			if b == nil {
				b = new(widget.Bool)
				t.dbs[d.Path] = b
			}
			ch = append(ch, layout.Rigid(func(gtx C) D {
				b.Value = slices.Contains(on, d.Path)
				if locked {
					gtx = gtx.Disabled()
				}
				name, dir := syncthing.DatabaseName(d.Path)
				sub := strings.ReplaceAll(dir, "/", `\`)
				if d.Bytes > 0 {
					sub += " · " + humanBytes(d.Bytes)
				}
				if at, err := time.Parse(time.RFC3339, d.Modified); err == nil {
					sub += " · changed " + ago(at)
				}
				return checkRow(th, gtx, b, name, strings.TrimPrefix(sub, " · "))
			}))
		}
		if more > 0 || t.allDBs {
			ch = append(ch, rowGap(6), layout.Rigid(func(gtx C) D {
				txt := fmt.Sprintf("Show %d more", more)
				if t.allDBs {
					txt = "Show fewer"
				}
				return button(th, gtx, &t.allBtn, btnSubtle, txt, true)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
	})
}

// applyToggles rescans a folder after another device changed the shared
// toggles, if this PC uses them: Syncthing reads the new patterns by itself,
// but only a full scan drops what they now ignore.
func (a *trayApp) applyToggles(folder string) {
	c := a.getClient()
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ig, err := c.Ignores(ctx, folder)
	if err != nil || !syncthing.UsesShared(syncthing.ParseIgnoreLines(ig.Lines)) {
		return
	}
	_ = c.Rescan(ctx, folder)
}
