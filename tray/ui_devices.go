package main

import (
	"gioui.org/layout"
)

// The Devices page: this PC's ID, connecting (pairing) a new device, devices
// asking to connect, and editing or removing devices.

type devicesPage struct{}

// badge is the number shown next to "Devices" in the sidebar (e.g. devices
// waiting to be accepted); 0 shows none.
func (p *devicesPage) badge(snap Snapshot) int { return 0 }

func (p *devicesPage) layout(gtx C, u *UI, snap Snapshot) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(bold(lbl(u.th, 26, "Devices", cText)).Layout),
		layout.Rigid(lbl(u.th, 14, "Coming soon.", cMuted).Layout),
	)
}
