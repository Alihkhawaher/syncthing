package main

import (
	"gioui.org/layout"
)

// The Folders page: add, edit, share and remove synced folders, and manage
// each folder's ignore list.

type foldersPage struct{}

func (p *foldersPage) layout(gtx C, u *UI, snap Snapshot) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(bold(lbl(u.th, 26, "Folders", cText)).Layout),
		layout.Rigid(lbl(u.th, 14, "Coming soon.", cMuted).Layout),
	)
}
