package main

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type conflictRow struct {
	sel widget.Bool
	clk widget.Clickable
}

type diffView struct {
	key       string
	loading   bool
	err       string
	binary    bool
	truncated bool
	noCurrent bool
	ops       []syncthing.DiffOp
	removed   int
	added     int
}

type conflictsPage struct {
	mu   sync.Mutex
	rows map[string]*conflictRow

	focus    string
	list     widget.List
	diffList widget.List
	search   widget.Editor
	selAll   widget.Bool
	lastAll  bool

	keepCur, useOther, keepBoth widget.Clickable
	openCur, openOther, reveal  widget.Clickable

	diff    diffView
	diffGen int
	status  string
	statErr bool
	busy    bool
}

func (p *conflictsPage) init() {
	p.rows = map[string]*conflictRow{}
	p.search.SingleLine = true
	p.list.Axis = layout.Vertical
	p.diffList.Axis = layout.Vertical
}

// reset drops per-window state when the window closes.
func (p *conflictsPage) reset() {
	p.mu.Lock()
	p.diff = diffView{}
	p.diffGen++
	p.mu.Unlock()
}

func ckey(c syncthing.Conflict) string { return c.Folder + "\x00" + c.Conflict }

func (p *conflictsPage) row(k string) *conflictRow {
	r := p.rows[k]
	if r == nil {
		r = &conflictRow{}
		p.rows[k] = r
	}
	return r
}

func (p *conflictsPage) visible(all []syncthing.Conflict) []syncthing.Conflict {
	q := strings.ToLower(strings.TrimSpace(p.search.Text()))
	if q == "" {
		return all
	}
	var out []syncthing.Conflict
	for _, c := range all {
		if strings.Contains(strings.ToLower(c.Original), q) || strings.Contains(strings.ToLower(c.FolderLabel), q) ||
			strings.Contains(strings.ToLower(c.DeviceName), q) {
			out = append(out, c)
		}
	}
	return out
}

func (p *conflictsPage) layout(gtx C, u *UI, snap Snapshot) D {
	th := u.th
	vis := p.visible(snap.Conflicts)

	// Drop widgets of resolved conflicts; keep the focus valid.
	live := map[string]bool{}
	for _, c := range snap.Conflicts {
		live[ckey(c)] = true
	}
	for k := range p.rows {
		if !live[k] {
			delete(p.rows, k)
		}
	}
	if !live[p.focus] {
		p.focus = ""
	}
	if p.focus == "" && len(vis) > 0 {
		p.setFocus(u, vis[0])
	}

	// Select all.
	if p.selAll.Value != p.lastAll {
		for _, c := range vis {
			p.row(ckey(c)).sel.Value = p.selAll.Value
		}
		p.lastAll = p.selAll.Value
	}
	for _, c := range vis {
		if p.row(ckey(c)).clk.Clicked(gtx) {
			p.setFocus(u, c)
		}
	}
	targets := p.targets(vis)
	focused, haveFocus := p.focused(snap.Conflicts)

	if p.keepCur.Clicked(gtx) {
		p.resolve(u, targets, "keep-original")
	}
	if p.useOther.Clicked(gtx) {
		p.resolve(u, targets, "keep-conflict")
	}
	if p.keepBoth.Clicked(gtx) {
		p.resolve(u, targets, "keep-both")
	}
	if haveFocus {
		root := folderPath(snap, focused.Folder)
		if p.openCur.Clicked(gtx) {
			go openPath(filepath.Join(root, filepath.FromSlash(focused.Original)))
		}
		if p.openOther.Clicked(gtx) {
			go openPath(filepath.Join(root, filepath.FromSlash(focused.Conflict)))
		}
		if p.reveal.Clicked(gtx) {
			go revealInExplorer(filepath.Join(root, filepath.FromSlash(focused.Conflict)))
		}
	}

	sub := "Both devices changed the same file. The other device's version was saved as a copy next to it."
	if len(snap.Conflicts) == 0 {
		sub = "Nothing to review."
	}
	p.mu.Lock()
	status, statErr := p.status, p.statErr
	p.mu.Unlock()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return header(th, gtx, fmt.Sprintf("Conflicts (%d)", len(snap.Conflicts)), sub)
		}),
		layout.Rigid(func(gtx C) D { return p.toolbar(gtx, u, vis, targets) }),
		layout.Rigid(func(gtx C) D {
			if status == "" {
				return D{}
			}
			col := cAccent
			if statErr {
				col = cRedText
			}
			return layout.Inset{Top: 10}.Layout(gtx, lbl(th, 13, status, col).Layout)
		}),
		layout.Rigid(layout.Spacer{Height: 14}.Layout),
		layout.Flexed(1, func(gtx C) D {
			if len(snap.Conflicts) == 0 {
				return p.empty(gtx, u)
			}
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(0.40, func(gtx C) D { return p.listView(gtx, u, vis) }),
				layout.Rigid(layout.Spacer{Width: 16}.Layout),
				layout.Flexed(0.60, func(gtx C) D {
					if !haveFocus {
						return D{}
					}
					return p.detail(gtx, u, snap, focused)
				}),
			)
		}),
	)
}

func folderPath(snap Snapshot, id string) string {
	for _, f := range snap.Folders {
		if f.ID == id {
			return f.Path
		}
	}
	return ""
}

func (p *conflictsPage) focused(all []syncthing.Conflict) (syncthing.Conflict, bool) {
	for _, c := range all {
		if ckey(c) == p.focus {
			return c, true
		}
	}
	return syncthing.Conflict{}, false
}

// targets: the ticked conflicts, or the one in view when none is ticked.
func (p *conflictsPage) targets(vis []syncthing.Conflict) []syncthing.Conflict {
	var out []syncthing.Conflict
	for _, c := range vis {
		if r := p.rows[ckey(c)]; r != nil && r.sel.Value {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		for _, c := range vis {
			if ckey(c) == p.focus {
				return []syncthing.Conflict{c}
			}
		}
	}
	return out
}

func (p *conflictsPage) toolbar(gtx C, u *UI, vis, targets []syncthing.Conflict) D {
	th := u.th
	n := len(targets)
	p.mu.Lock()
	enabled := n > 0 && !p.busy
	p.mu.Unlock()
	suffix := ""
	if n > 1 {
		suffix = fmt.Sprintf(" (%d)", n)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(260)
			gtx.Constraints.Max.X = gtx.Dp(260)
			return box(gtx, cCard, 8, 0, func(gtx C) D {
				return layout.Inset{Left: 12, Right: 12, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
					e := material.Editor(th, &p.search, "Search files, folders, devices")
					e.Color, e.HintColor, e.TextSize = cText, cFaint, unit.Sp(13)
					return e.Layout(gtx)
				})
			})
		}),
		layout.Rigid(layout.Spacer{Width: 14}.Layout),
		layout.Rigid(func(gtx C) D {
			cb := material.CheckBox(th, &p.selAll, fmt.Sprintf("Select all %d", len(vis)))
			cb.Color, cb.IconColor, cb.TextSize = cMuted, cAccent, unit.Sp(13)
			return cb.Layout(gtx)
		}),
		layout.Flexed(1, layout.Spacer{}.Layout),
		layout.Rigid(func(gtx C) D { return button(th, gtx, &p.keepCur, btnPrimary, "Keep current"+suffix, enabled) }),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(func(gtx C) D { return button(th, gtx, &p.useOther, btnGhost, "Use other version"+suffix, enabled) }),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(func(gtx C) D { return button(th, gtx, &p.keepBoth, btnGhost, "Keep both"+suffix, enabled) }),
	)
}

func (p *conflictsPage) empty(gtx C, u *UI) D {
	th := u.th
	return layout.Center.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return widget.Image{Src: u.logo, Fit: widget.Contain}.Layout(sized(gtx, gtx.Dp(64)))
			}),
			layout.Rigid(layout.Spacer{Height: 14}.Layout),
			layout.Rigid(bold(lbl(th, 18, "No conflicts", cText)).Layout),
			layout.Rigid(layout.Spacer{Height: 4}.Layout),
			layout.Rigid(lbl(th, 13, "When both devices change the same file, it shows up here.", cMuted).Layout),
		)
	})
}

type listEntry struct {
	header string
	c      syncthing.Conflict
}

func (p *conflictsPage) listView(gtx C, u *UI, vis []syncthing.Conflict) D {
	th := u.th
	var items []listEntry
	last := "\x00"
	for _, c := range vis {
		if c.FolderLabel != last {
			n := 0
			for _, d := range vis {
				if d.FolderLabel == c.FolderLabel {
					n++
				}
			}
			items = append(items, listEntry{header: fmt.Sprintf("%s · %d", c.FolderLabel, n)})
			last = c.FolderLabel
		}
		items = append(items, listEntry{c: c})
	}
	if len(items) == 0 {
		return lbl(th, 13, "No conflicts match the search.", cMuted).Layout(gtx)
	}
	return material.List(th, &p.list).Layout(gtx, len(items), func(gtx C, i int) D {
		it := items[i]
		if it.header != "" {
			return layout.Inset{Top: 6, Bottom: 6, Left: 4}.Layout(gtx, bold(lbl(th, 12, strings.ToUpper(it.header), cFaint)).Layout)
		}
		return layout.Inset{Bottom: 6, Right: 8}.Layout(gtx, func(gtx C) D { return p.rowView(gtx, u, it.c) })
	})
}

func (p *conflictsPage) rowView(gtx C, u *UI, c syncthing.Conflict) D {
	th := u.th
	k := ckey(c)
	r := p.row(k)
	active := k == p.focus
	bg := cCard
	if active {
		bg = cCardHi
	} else if r.clk.Hovered() {
		bg = cHover
	}
	dir, base := path.Split(c.Original)
	return r.clk.Layout(gtx, func(gtx C) D {
		return boxFull(gtx, bg, 10, 0, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					w, h := gtx.Dp(3), gtx.Dp(58)
					if active {
						fillRect(gtx, cAccent, image.Pt(w, h), w/2)
					}
					return D{Size: image.Pt(w, h)}
				}),
				layout.Flexed(1, func(gtx C) D {
					return layout.Inset{Left: 6, Right: 12, Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								cb := material.CheckBox(th, &r.sel, "")
								cb.IconColor, cb.Size = cAccent, unit.Dp(20)
								return cb.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: 6}.Layout),
							layout.Flexed(1, func(gtx C) D {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(bold(oneLine(lbl(th, 14, base, cText))).Layout),
									layout.Rigid(oneLine(lbl(th, 12, strings.TrimSuffix(dir, "/"), cFaint)).Layout),
									layout.Rigid(oneLine(lbl(th, 12, fmt.Sprintf("from %s · %s", c.DeviceName, shortTime(c.Time)), cMuted)).Layout),
								)
							}),
						)
					})
				}),
			)
		})
	})
}

func (p *conflictsPage) detail(gtx C, u *UI, snap Snapshot, c syncthing.Conflict) D {
	th := u.th
	dir, base := path.Split(c.Original)
	p.mu.Lock()
	dv := p.diff
	p.mu.Unlock()

	curNewer := c.OriginalExists && c.OriginalModified.After(c.Modified)
	side := func(gtx C, title, who string, exists bool, size int64, mod time.Time, newer bool, accent bool) D {
		return boxFull(gtx, cCard, 12, 14, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(lbl(th, 11, strings.ToUpper(title), cMuted).Layout),
						layout.Flexed(1, layout.Spacer{}.Layout),
						layout.Rigid(func(gtx C) D {
							if !newer {
								return D{}
							}
							return pill(th, gtx, cAccent, "newer")
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Height: 6}.Layout),
				layout.Rigid(bold(oneLine(lbl(th, 14, who, cText))).Layout),
				layout.Rigid(layout.Spacer{Height: 4}.Layout),
				layout.Rigid(func(gtx C) D {
					if !exists {
						return lbl(th, 12, "deleted on this device", cAmber).Layout(gtx)
					}
					return lbl(th, 12, fmt.Sprintf("%s · modified %s", humanBytes(size), shortTime(mod)), cMuted).Layout(gtx)
				}),
			)
		})
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(bold(oneLine(lbl(th, 18, base, cText))).Layout),
				layout.Rigid(oneLine(lbl(th, 12, c.FolderLabel+" / "+strings.TrimSuffix(dir, "/"), cFaint)).Layout),
			)
		}),
		layout.Rigid(layout.Spacer{Height: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					who := "Last changed on " + nameOr(c.OriginalModifiedBy, "unknown device")
					return side(gtx, "Current file (kept)", who, c.OriginalExists, c.OriginalSize, c.OriginalModified, curNewer, false)
				}),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx C) D {
					who := "Changed on " + c.DeviceName + " · copy made " + shortTime(c.Time)
					return side(gtx, "Other version (copy)", who, true, c.Size, c.Modified, !curNewer, true)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: 10}.Layout),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return button(th, gtx, &p.openCur, btnGhost, "Open current", c.OriginalExists) }),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &p.openOther, btnGhost, "Open other version", true) }),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &p.reveal, btnSubtle, "Show in folder", true) }),
				layout.Flexed(1, layout.Spacer{}.Layout),
				layout.Rigid(func(gtx C) D {
					if dv.key != ckey(c) || dv.loading || len(dv.ops) == 0 {
						return D{}
					}
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(bold(lbl(th, 13, fmt.Sprintf("−%d", dv.removed), cRed)).Layout),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Rigid(bold(lbl(th, 13, fmt.Sprintf("+%d", dv.added), cGreen)).Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(lbl(th, 12, "lines", cFaint).Layout),
					)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: 12}.Layout),
		layout.Flexed(1, func(gtx C) D { return p.diffPane(gtx, u, c, dv) }),
	)
}

func (p *conflictsPage) diffPane(gtx C, u *UI, c syncthing.Conflict, dv diffView) D {
	th := u.th
	center := func(txt string) D {
		return boxFull(gtx, cCard, 12, 20, func(gtx C) D {
			gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
			return layout.Center.Layout(gtx, lbl(th, 13, txt, cMuted).Layout)
		})
	}
	switch {
	case dv.key != ckey(c) || dv.loading:
		return center("Comparing the two versions…")
	case dv.err != "":
		return center("Could not read the files: " + dv.err)
	case dv.binary:
		return center("Not a text file. Open both versions to compare them.")
	case len(dv.ops) == 0:
		return center("The two versions have the same text.")
	}
	mono := font.Font{Typeface: monoFont}
	return box(gtx, cCard, 12, 0, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
			return material.List(th, &p.diffList).Layout(gtx, len(dv.ops)+boolInt(dv.truncated), func(gtx C, i int) D {
				if i == len(dv.ops) {
					return layout.Inset{Left: 14, Top: 6}.Layout(gtx, lbl(th, 12, "Only the first 4 MB were compared.", cAmber).Layout)
				}
				op := dv.ops[i]
				if op.Kind == '~' {
					return layout.Inset{Left: 14, Top: 4, Bottom: 4}.Layout(gtx,
						lbl(th, 12, fmt.Sprintf("⋯  %d unchanged lines", op.LineA), cFaint).Layout)
				}
				bg, fg, sign := cCard, cMuted, " "
				switch op.Kind {
				case '-':
					bg, fg, sign = cDelBg, cRedText, "−"
				case '+':
					bg, fg, sign = cAddBg, cGreenText, "+"
				}
				num := func(n int) string {
					if n == 0 {
						return ""
					}
					return fmt.Sprint(n)
				}
				return boxFull(gtx, bg, 0, 0, func(gtx C) D {
					return layout.Inset{Left: 8, Right: 10, Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return monoCell(th, gtx, num(op.LineA), 44, cFaint, mono) }),
							layout.Rigid(func(gtx C) D { return monoCell(th, gtx, num(op.LineB), 44, cFaint, mono) }),
							layout.Rigid(func(gtx C) D { return monoCell(th, gtx, sign, 18, fg, mono) }),
							layout.Flexed(1, func(gtx C) D {
								l := lbl(th, 12, strings.ReplaceAll(op.Text, "\t", "    "), fg)
								l.Font = mono
								l.MaxLines = 1
								return l.Layout(gtx)
							}),
						)
					})
				})
			})
		})
	})
}

// monoCell is a fixed-width cell of monospace text (line numbers, +/-).
func monoCell(th *material.Theme, gtx C, txt string, w unit.Dp, col color.NRGBA, f font.Font) D {
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(w), gtx.Dp(w)
	l := lbl(th, 12, txt, col)
	l.Font = f
	l.MaxLines = 1
	return l.Layout(gtx)
}

func nameOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// setFocus shows a conflict and loads its comparison in the background.
func (p *conflictsPage) setFocus(u *UI, c syncthing.Conflict) {
	k := ckey(c)
	if p.focus == k {
		return
	}
	p.focus = k
	p.mu.Lock()
	p.diffGen++
	gen := p.diffGen
	p.diff = diffView{key: k, loading: true}
	p.mu.Unlock()
	go func() {
		dv := loadDiff(u.a, c)
		dv.key = k
		p.mu.Lock()
		if p.diffGen == gen {
			p.diff = dv
		}
		p.mu.Unlock()
		u.Invalidate()
	}()
}

func loadDiff(a *trayApp, c syncthing.Conflict) diffView {
	if a.demo {
		cur, okA := demoContent[c.Original]
		other, okB := demoContent[c.Conflict]
		if !okA || !okB {
			return diffView{binary: true}
		}
		ops, _ := syncthing.LineDiff(syncthing.SplitLines(cur), syncthing.SplitLines(other))
		removed, added := syncthing.DiffStats(ops)
		return diffView{ops: syncthing.Collapse(ops, 3), removed: removed, added: added}
	}
	cl := a.getClient()
	if cl == nil {
		return diffView{err: "Syncthing is not running"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	other, err := cl.ConflictContent(ctx, c.Folder, c.Conflict)
	if err != nil {
		return diffView{err: err.Error()}
	}
	var cur []byte
	if c.OriginalExists {
		if cur, err = cl.ConflictContent(ctx, c.Folder, c.Original); err != nil {
			return diffView{err: err.Error()}
		}
	}
	cur, other = decodeText(cur), decodeText(other)
	if !syncthing.IsText(cur) || !syncthing.IsText(other) {
		return diffView{binary: true}
	}
	ops, ok := syncthing.LineDiff(syncthing.SplitLines(string(cur)), syncthing.SplitLines(string(other)))
	if !ok {
		return diffView{err: "the files are too large or too different to compare here"}
	}
	removed, added := syncthing.DiffStats(ops)
	if removed == 0 && added == 0 {
		return diffView{}
	}
	return diffView{
		ops: syncthing.Collapse(ops, 3), removed: removed, added: added,
		truncated: len(cur) >= conflictPreviewMax || len(other) >= conflictPreviewMax,
		noCurrent: !c.OriginalExists,
	}
}

const conflictPreviewMax = 4 << 20

// decodeText turns UTF-16 (with BOM) into UTF-8 and drops a UTF-8 BOM.
func decodeText(b []byte) []byte {
	switch {
	case len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF:
		return b[3:]
	case len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF):
		var order binary.ByteOrder = binary.LittleEndian
		if b[0] == 0xFE {
			order = binary.BigEndian
		}
		u := make([]uint16, (len(b)-2)/2)
		for i := range u {
			u[i] = order.Uint16(b[2+2*i:])
		}
		return []byte(string(utf16.Decode(u)))
	}
	return b
}

var actionDone = map[string]string{
	"keep-original": "Kept the current file; the other version was set aside in .stversions\\.stconflicts",
	"keep-conflict": "Used the other version; the previous file was set aside in .stversions\\.stconflicts",
	"keep-both":     "Kept both; the other version was renamed",
}

func (p *conflictsPage) resolve(u *UI, targets []syncthing.Conflict, action string) {
	p.mu.Lock()
	if len(targets) == 0 || p.busy {
		p.mu.Unlock()
		return
	}
	p.busy = true
	p.status, p.statErr = "Working…", false
	p.mu.Unlock()
	go func() {
		ok, failed, firstErr := 0, 0, ""
		resolved := map[string]bool{}
		byFolder := map[string][]syncthing.Conflict{}
		var folders []string
		for _, c := range targets {
			if _, seen := byFolder[c.Folder]; !seen {
				folders = append(folders, c.Folder)
			}
			byFolder[c.Folder] = append(byFolder[c.Folder], c)
		}
		sort.Strings(folders)
		cl := u.a.getClient()
		for _, f := range folders {
			if u.a.demo {
				for _, c := range byFolder[f] {
					ok++
					resolved[ckey(c)] = true
				}
				continue
			}
			if cl == nil {
				failed += len(byFolder[f])
				firstErr = "Syncthing is not running"
				continue
			}
			var items []syncthing.ResolveItem
			for _, c := range byFolder[f] {
				items = append(items, syncthing.ResolveItemFor(c, action))
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			res, err := cl.Resolve(ctx, f, items)
			cancel()
			if err != nil {
				failed += len(items)
				firstErr = err.Error()
				continue
			}
			for _, r := range res {
				if r.OK {
					ok++
					resolved[f+"\x00"+r.Conflict] = true
				} else {
					failed++
					if firstErr == "" {
						firstErr = r.Error
					}
				}
			}
		}
		// Drop them from the list right away; the refresh confirms it.
		var rest []syncthing.Conflict
		for _, c := range u.a.st.Snapshot().Conflicts {
			if !resolved[ckey(c)] {
				rest = append(rest, c)
			}
		}
		u.a.st.SetConflicts(rest)
		u.a.RequestConflictRefresh()

		msg := fmt.Sprintf("%s (%d file", actionDone[action], ok)
		if ok != 1 {
			msg += "s"
		}
		msg += ")."
		if failed > 0 {
			msg = fmt.Sprintf("%d done, %d failed: %s", ok, failed, firstErr)
		}
		p.mu.Lock()
		p.status, p.statErr, p.busy = msg, failed > 0, false
		p.mu.Unlock()
		u.Invalidate()
	}()
}
