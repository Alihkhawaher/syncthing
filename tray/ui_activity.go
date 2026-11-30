package main

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The Activity page: recent file changes as one row per file, newest first,
// grouped by time, with filters. Repeated events for the same file within
// two minutes (e.g. "changed on the other device" then "downloaded") are one
// row.

type actKind int

const (
	actFromOther actKind = iota // changed on another device / downloaded
	actLocal                    // changed on this PC (will be sent)
	actProblem                  // could not sync
)

type actRow struct {
	time    time.Time
	folder  string
	path    string // as Syncthing reports it (native separators)
	kind    actKind
	deleted bool
	err     string
	count   int
}

type actFilter int

const (
	filterAll actFilter = iota
	filterFromOther
	filterLocal
	filterProblems
)

type activityPage struct {
	list    widget.List
	filter  actFilter
	filters [4]widget.Clickable
	rowClk  map[string]*widget.Clickable // per file: click opens it in Explorer
}

func (r actRow) key() string { return r.folder + "\x00" + r.path }

func (p *activityPage) clickable(k string) *widget.Clickable {
	if p.rowClk == nil {
		p.rowClk = map[string]*widget.Clickable{}
	}
	c := p.rowClk[k]
	if c == nil {
		c = &widget.Clickable{}
		p.rowClk[k] = c
	}
	return c
}

// fullPath is the row's file on disk: the folder's path (looked up by the
// folder name the event carried) plus the relative path.
func fullPath(snap Snapshot, r actRow) string {
	if root := activityRoot(snap, r.folder); root != "" {
		return filepath.Join(root, filepath.FromSlash(r.path))
	}
	return ""
}

// activityRoot is the folder's path on disk, looked up by the name or ID the
// event carried; "" if unknown.
func activityRoot(snap Snapshot, folder string) string {
	for _, f := range snap.Folders {
		if f.Name() == folder || f.ID == folder {
			return f.Path
		}
	}
	return ""
}

// reveal opens Explorer at the file, or at its folder if it is gone.
func reveal(p string) {
	if p == "" {
		return
	}
	if _, err := os.Stat(p); err == nil {
		_ = revealInExplorer(p)
		return
	}
	for d := filepath.Dir(p); d != filepath.Dir(d); d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			_ = openPath(d)
			return
		}
	}
}

func classify(a Activity) (actKind, bool) {
	deleted := strings.Contains(a.Kind, "deleted")
	switch {
	case a.Error != "":
		return actProblem, deleted
	case strings.HasPrefix(a.Kind, "changed here"):
		return actLocal, deleted
	}
	return actFromOther, deleted // "synced", "deleted", "changed remotely"
}

// activityRows merges and orders the raw events, newest first.
func activityRows(acts []Activity) []actRow {
	var rows []actRow
	last := map[string]int{} // folder+path -> index in rows
	for _, a := range acts { // oldest first
		kind, deleted := classify(a)
		key := a.Folder + "\x00" + a.Path
		if i, ok := last[key]; ok && a.Time.Sub(rows[i].time) < 2*time.Minute {
			r := &rows[i]
			r.time, r.count = a.Time, r.count+1
			r.deleted = deleted
			switch {
			case kind == actProblem:
				r.kind, r.err = actProblem, a.Error
			case r.kind == actProblem:
				// A later success clears an earlier failure.
				r.kind, r.err = kind, ""
			case kind == actFromOther:
				r.kind = actFromOther // a download wins over the local "change" it caused
			}
			continue
		}
		rows = append(rows, actRow{time: a.Time, folder: a.Folder, path: a.Path, kind: kind, deleted: deleted, err: a.Error, count: 1})
		last[key] = len(rows) - 1
	}
	// Newest first.
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows
}

func (r actRow) status() (string, color.NRGBA) {
	switch {
	case r.kind == actProblem:
		return "Couldn't sync", cRed
	case r.kind == actLocal && r.deleted:
		return "Deleted on this PC", cAmber
	case r.kind == actLocal:
		return "Changed on this PC", cAccent
	case r.deleted:
		return "Deleted by another device", cAmber
	}
	return "Updated from another device", cBlue
}

func (f actFilter) keep(r actRow) bool {
	switch f {
	case filterFromOther:
		return r.kind == actFromOther
	case filterLocal:
		return r.kind == actLocal
	case filterProblems:
		return r.kind == actProblem
	}
	return true
}

func timeGroup(t, now time.Time) string {
	switch d := now.Sub(t); {
	case d < 5*time.Minute:
		return "Last 5 minutes"
	case d < time.Hour:
		return "Last hour"
	case t.YearDay() == now.YearDay() && t.Year() == now.Year():
		return "Earlier today"
	}
	return "Older"
}

func (p *activityPage) layout(gtx C, u *UI, snap Snapshot) D {
	th := u.th
	p.list.Axis = layout.Vertical
	for i := range p.filters {
		if p.filters[i].Clicked(gtx) {
			p.filter = actFilter(i)
		}
	}
	all := activityRows(snap.Activity)
	counts := [4]int{len(all)}
	for _, r := range all {
		switch r.kind {
		case actFromOther:
			counts[filterFromOther]++
		case actLocal:
			counts[filterLocal]++
		case actProblem:
			counts[filterProblems]++
		}
	}
	var rows []actRow
	live := map[string]bool{}
	for _, r := range all {
		live[r.key()] = true
		if p.filter.keep(r) {
			rows = append(rows, r)
		}
		if c := p.rowClk[r.key()]; c != nil && c.Clicked(gtx) {
			go reveal(fullPath(snap, r))
		}
	}
	for k := range p.rowClk {
		if !live[k] {
			delete(p.rowClk, k)
		}
	}

	// Items: group headers and rows.
	type item struct {
		header string
		row    actRow
	}
	var items []item
	now := time.Now()
	group := ""
	for _, r := range rows {
		if g := timeGroup(r.time, now); g != group {
			items = append(items, item{header: g})
			group = g
		}
		items = append(items, item{row: r})
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return header(th, gtx, "Activity", "Files that changed recently, on this PC and on your other devices")
		}),
		layout.Rigid(func(gtx C) D { return p.filterBar(gtx, u, counts) }),
		layout.Rigid(layout.Spacer{Height: 14}.Layout),
		layout.Flexed(1, func(gtx C) D {
			if len(rows) == 0 {
				msg := "Nothing yet. Files that change will appear here."
				if p.filter != filterAll {
					msg = "Nothing in this view."
				}
				return layout.Center.Layout(gtx, lbl(th, 13, msg, cMuted).Layout)
			}
			// A table: a fixed header row, then sections and rows in a
			// scrolling list, all using the same column widths.
			return box(gtx, cCard, 12, 0, func(gtx C) D {
				gtx.Constraints.Min = gtx.Constraints.Max
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return tableHeader(gtx, th) }),
					layout.Flexed(1, func(gtx C) D {
						return material.List(th, &p.list).Layout(gtx, len(items), func(gtx C, i int) D {
							it := items[i]
							if it.header != "" {
								return sectionRow(gtx, th, it.header)
							}
							r := it.row
							root := activityRoot(snap, r.folder)
							if root == "" {
								root = r.folder
							}
							return activityRow(gtx, th, r, i, p.clickable(r.key()), root, fullPath(snap, r))
						})
					}),
				)
			})
		}),
	)
}

func (p *activityPage) filterBar(gtx C, u *UI, counts [4]int) D {
	th := u.th
	names := [4]string{"All", "From other devices", "Changed on this PC", "Problems"}
	cols := [4]color.NRGBA{cText, cBlue, cAccent, cRed}
	var children []layout.FlexChild
	for i := range names {
		i := i
		if i > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout))
		}
		children = append(children, layout.Rigid(func(gtx C) D {
			active := p.filter == actFilter(i)
			return p.filters[i].Layout(gtx, func(gtx C) D {
				bg := cCard
				if active {
					bg = tint(cols[i], cCard, 0.22)
				} else if p.filters[i].Hovered() {
					bg = cCardHi
				}
				return box(gtx, bg, 16, 0, func(gtx C) D {
					return layout.Inset{Left: 14, Right: 14, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
						txtCol := cMuted
						if active {
							txtCol = cText
						}
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(lbl(th, 13, names[i], txtCol).Layout),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(func(gtx C) D {
								c := cFaint
								if active {
									c = cMuted // on the chip's tint
								}
								if i == int(filterProblems) && counts[i] > 0 {
									c = cRed
									if active {
										c = hueText(cRedText)
									}
								}
								return bold(lbl(th, 12, fmt.Sprint(counts[i]), c)).Layout(gtx)
							}),
						)
					})
				})
			})
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// Table columns: Time and the status icon fixed, File and Location share the
// rest.
const (
	colTimeDp   = 60
	colStatusDp = 18
	colFileFlex = 0.45
	colLocFlex  = 0.55
	rowPadX     = 14
	cellText    = 12 // sp; a dense table: many rows fit
)

// shortFolder is a folder's short name: its label, or, when the label is the
// folder's path, the drive and the last element (D:\Developments,
// D:\…\Clients).
func shortFolder(name string) string {
	if !strings.ContainsAny(name, `:\/`) {
		return name
	}
	p := strings.TrimRight(name, `\/`)
	vol := filepath.VolumeName(p)
	b := filepath.Base(p)
	if b == "" || b == "." || b == `\` || b == vol {
		return name
	}
	if vol == "" {
		return b
	}
	if rest := strings.Trim(p[len(vol):], `\/`); rest == b {
		return vol + `\` + b
	}
	return vol + `\…\` + b
}

// shortLocation keeps the useful end of a path: the folder's short name and
// at most the last three directory levels.
func shortLocation(folder, dir string) string {
	loc := shortFolder(folder)
	d := strings.Trim(dir, `\/`)
	if d == "" {
		return loc
	}
	parts := strings.FieldsFunc(d, func(r rune) bool { return r == '\\' || r == '/' })
	if len(parts) > 3 {
		parts = append([]string{"…"}, parts[len(parts)-3:]...)
	}
	return loc + "  ›  " + strings.Join(parts, `\`)
}

// tableCells lays out the four cells of a row (header or data) with the
// shared column widths, so every row lines up.
func tableCells(gtx C, timeW, statusW, fileW, locW layout.Widget) D {
	fixed := func(dp int, w layout.Widget) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(unit.Dp(dp)), gtx.Dp(unit.Dp(dp))
			return w(gtx)
		})
	}
	gap := layout.Rigid(layout.Spacer{Width: 12}.Layout)
	return layout.Inset{Left: rowPadX, Right: rowPadX}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			fixed(colTimeDp, timeW),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			fixed(colStatusDp, statusW),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(colFileFlex, fileW),
			gap,
			layout.Flexed(colLocFlex, locW),
		)
	})
}

func tableHeader(gtx C, th *material.Theme) D {
	h := func(t string) layout.Widget { return bold(lbl(th, 10.5, t, cFaint)).Layout }
	dims := layout.Inset{Top: 10, Bottom: 8}.Layout(gtx, func(gtx C) D {
		return tableCells(gtx, h("TIME"), h(""), h("FILE"), h("LOCATION"))
	})
	fillRect(gtx, cBorder, image.Pt(gtx.Constraints.Max.X, gtx.Dp(1)), 0)
	return D{Size: image.Pt(dims.Size.X, dims.Size.Y+gtx.Dp(1))}
}

func sectionRow(gtx C, th *material.Theme, title string) D {
	return layout.Inset{Top: 10, Bottom: 4, Left: rowPadX}.Layout(gtx,
		bold(lbl(th, 11, title, cMuted)).Layout)
}

// glyph is the status icon's symbol.
func (r actRow) glyph() string {
	switch {
	case r.kind == actProblem:
		return "!"
	case r.deleted:
		return "×"
	case r.kind == actLocal:
		return "↑"
	}
	return "↓"
}

// statusIcon is a small tinted disc with the status glyph.
func statusIcon(gtx C, th *material.Theme, r actRow, col color.NRGBA) D {
	s := gtx.Dp(colStatusDp)
	fillRect(gtx, col, image.Pt(s, s), s/2)
	gtx.Constraints = layout.Exact(image.Pt(s, s))
	layout.Center.Layout(gtx, bold(lbl(th, 12, r.glyph(), cCard)).Layout)
	return D{Size: image.Pt(s, s)}
}

// activityRow is one table row. Clicking it shows the file in Explorer;
// hovering shows the full path, the status in words and any error. root is
// the folder's path on disk (its label if unknown), so Location starts with
// the drive.
func activityRow(gtx C, th *material.Theme, r actRow, i int, clk *widget.Clickable, root, full string) D {
	status, col := r.status()
	dir, base := filepath.Split(r.path)
	loc := shortLocation(root, dir)
	if r.count > 1 {
		base += fmt.Sprintf("   ×%d", r.count)
	}
	bg := cCard
	switch {
	case r.kind == actProblem:
		bg = tint(cRed, cCard, 0.08)
	case i%2 == 0:
		bg = tint(cCardHi, cCard, 0.5)
	}
	if clk.Hovered() {
		bg = tint(cCardHi, cCard, 0.9)
	}
	dims := clk.Layout(gtx, func(gtx C) D {
		return boxFull(gtx, bg, 0, 0, func(gtx C) D {
			return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
				return tableCells(gtx,
					lbl(th, cellText, r.time.Local().Format("15:04:05"), cFaint).Layout,
					func(gtx C) D { return statusIcon(gtx, th, r, col) },
					func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(oneLine(lbl(th, cellText, base, cText)).Layout),
							layout.Rigid(func(gtx C) D {
								if r.err == "" {
									return D{}
								}
								return oneLine(lbl(th, 11, r.err, cRedText)).Layout(gtx)
							}),
						)
					},
					oneLine(lbl(th, cellText, loc, cMuted)).Layout,
				)
			})
		})
	})
	if clk.Hovered() {
		rowTooltip(gtx, th, dims.Size, status, col, full, r.err)
	}
	return dims
}

// rowTooltip draws, above everything else, a box under the row with the full
// path, the status in words and any error.
func rowTooltip(gtx C, th *material.Theme, row image.Point, status string, col color.NRGBA, full, errText string) {
	if full == "" {
		return
	}
	macro := op.Record(gtx.Ops)
	tgtx := gtx
	tgtx.Constraints.Min = image.Point{}
	tgtx.Constraints.Max.X = row.X - 2*gtx.Dp(rowPadX)
	// A 1px border, so that the box stands out from the rows under it in
	// the light theme too.
	box(tgtx, cBorder, 7, 1, func(gtx C) D {
		return box(gtx, cSidebar, 6, 8, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(lbl(th, cellText, full, cText).Layout),
				layout.Rigid(layout.Spacer{Height: 3}.Layout),
				layout.Rigid(lbl(th, 11, status+"  ·  click to show in Explorer", hueText(col)).Layout),
				layout.Rigid(func(gtx C) D {
					if errText == "" {
						return D{}
					}
					return lbl(th, 11, errText, cRedText).Layout(gtx)
				}),
			)
		})
	})
	call := macro.Stop()
	m := op.Record(gtx.Ops)
	op.Offset(image.Pt(gtx.Dp(rowPadX+colTimeDp+6), row.Y)).Add(gtx.Ops)
	call.Add(gtx.Ops)
	op.Defer(gtx.Ops, m.Stop())
}
