package main

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// A mouse over a row marks that row hovered (which shows its tooltip) and
// the row knows its file's full path, with the drive.
func TestActivityRowHover(t *testing.T) {
	s := newState(func() {})
	s.loadDemo()
	snap := s.Snapshot()
	u := &UI{th: newTheme()}
	var p activityPage
	var r input.Router
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         ops,
			Now:         time.Now(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1100, 900)),
			Source:      r.Source(),
		}
		p.layout(gtx, u, snap)
		r.Frame(ops)
	}
	frame()
	frame()
	for y := 0; y < 900; y += 6 {
		r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(500, float32(y))})
		frame()
		for _, row := range activityRows(snap.Activity) {
			if c := p.rowClk[row.key()]; c != nil && c.Hovered() {
				full := fullPath(snap, row)
				if len(full) < 3 || full[1] != ':' {
					t.Fatalf("hovered %s: full path %q has no drive", row.path, full)
				}
				return
			}
		}
	}
	t.Fatal("no row became hovered under the mouse")
}
