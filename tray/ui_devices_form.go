package main

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"fmt"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// deviceForm is the Add device / Edit device dialog. Adding a device and
// sharing folders with it happen only on its Add device / Save button.
type deviceForm struct {
	open   bool
	edit   bool   // editing an existing device (its ID can't change)
	editID string // the device being edited
	accept bool   // opened from a request to connect

	id, name, addrs, send, recv widget.Editor
	introducer, autoAccept      widget.Bool
	untrusted                   widget.Bool
	comp                        widget.Enum

	share    map[string]*widget.Bool // folder ID → ticked
	shareWas map[string]bool         // what was shared when the form opened
	folders  []syncthing.DevFolder

	advanced    bool
	advClk      widget.Clickable
	nearbyClk   map[string]*widget.Clickable
	save, close widget.Clickable
	list        widget.List
	dlg         dialog

	// base is what the fields started from: the device as it was (edit) or
	// Syncthing's defaults for a new device. Only fields that differ from
	// it are written, so a stale form never overwrites other changes.
	base syncthing.DeviceSettings

	busy     bool   // guarded by devicesPage.mu
	err      string // guarded by devicesPage.mu
	closeReq bool   // guarded by devicesPage.mu: saved, close on the next frame
	gen      int    // guarded by devicesPage.mu: which opening of the form a save belongs to
}

func (f *deviceForm) reset(p *devicesPage, data devData, base syncthing.DeviceSettings) {
	f.open, f.edit, f.editID, f.accept = true, false, "", false
	for _, e := range []*widget.Editor{&f.id, &f.name, &f.addrs, &f.send, &f.recv} {
		e.SingleLine = true
		e.SetText("")
	}
	f.base = base
	f.addrs.SetText(syncthing.AddressesText(base.Addresses))
	f.send.SetText(strconv.Itoa(base.MaxSendKbps))
	f.recv.SetText(strconv.Itoa(base.MaxRecvKbps))
	f.introducer.Value, f.autoAccept.Value, f.untrusted.Value = base.Introducer, base.AutoAcceptFolders, base.Untrusted
	f.comp.Value = base.Compression
	if f.comp.Value == "" {
		f.comp.Value = "metadata"
	}
	f.advanced = len(base.Addresses) > 1 || (len(base.Addresses) == 1 && base.Addresses[0] != "dynamic") ||
		base.Introducer || base.AutoAcceptFolders || base.Untrusted || base.MaxSendKbps > 0 || base.MaxRecvKbps > 0 ||
		(base.Compression != "" && base.Compression != "metadata")
	f.folders = data.folders
	f.share, f.shareWas = map[string]*widget.Bool{}, map[string]bool{}
	for _, fo := range data.folders {
		f.share[fo.ID] = &widget.Bool{}
	}
	p.mu.Lock()
	f.err, f.busy, f.closeReq = "", false, false
	f.gen++ // a save still running from an earlier opening no longer touches this one
	p.mu.Unlock()
}

// openAdd opens the form for a new device; from a request (req.DeviceID set)
// it is filled in with that device's ID and name.
func (f *deviceForm) openAdd(p *devicesPage, data devData, snap Snapshot, req syncthing.PendingDevice) {
	f.reset(p, data, data.defaults)
	if req.DeviceID != "" {
		f.accept = true
		f.id.SetText(req.DeviceID)
		f.name.SetText(req.Name)
	}
}

func (f *deviceForm) openEdit(p *devicesPage, data devData, snap Snapshot, d syncthing.DeviceSettings) {
	f.reset(p, data, d)
	f.edit, f.editID = true, d.DeviceID
	f.id.SetText(d.DeviceID)
	f.name.SetText(d.Name)
	for _, fo := range data.folders {
		on := fo.SharedWith(d.DeviceID)
		f.share[fo.ID].Value, f.shareWas[fo.ID] = on, on
	}
}

// untrustedDrops lists the folders Syncthing will stop sharing with the
// device when it is saved as untrusted: it shares folders with an untrusted
// device only with a password (lib/config ensureNoUntrustedTrustingSharing).
func (f *deviceForm) untrustedDrops() []string {
	if !f.untrusted.Value || f.base.Untrusted {
		return nil
	}
	var names []string
	for _, fo := range f.folders {
		if f.shareWas[fo.ID] {
			names = append(names, fo.Name())
		}
	}
	return names
}

// idState explains the typed ID: ok to add, and a line of text with its colour.
func (f *deviceForm) idState(data devData, snap Snapshot) (chk syncthing.IDCheck, ok bool, msg string, col color.NRGBA) {
	if f.edit {
		return syncthing.IDCheck{ID: f.editID, OK: true}, true, "", cFaint
	}
	chk = syncthing.CheckDeviceID(f.id.Text())
	switch {
	case chk.Empty:
		return chk, false, "56 letters and digits, like the ID under This PC. Dashes and spaces don't matter.", cFaint
	case !chk.OK:
		col = cRed
		if strings.HasPrefix(chk.Msg, "Too short") {
			col = cAmber
		}
		return chk, false, chk.Msg, col
	case syncthing.SameDevice(chk.ID, snap.MyID):
		return chk, false, "That is this PC's own ID. Enter the other device's ID.", cRed
	}
	for id, c := range data.configs {
		if syncthing.SameDevice(id, chk.ID) {
			name := c.Name
			if name == "" {
				name = syncthing.ShortID(id)
			}
			return chk, false, "This device is already added, as " + name + ".", cRed
		}
	}
	for _, ig := range data.ignored {
		if syncthing.SameDevice(ig.DeviceID, chk.ID) {
			return chk, true, "✓ Valid. It is on your ignored list; adding it takes it off.", cAmber
		}
	}
	for _, r := range snap.PendingDevices {
		if syncthing.SameDevice(r.DeviceID, chk.ID) {
			from := ""
			if r.Address != "" {
				from = " from " + r.Address
			}
			return chk, true, "✓ Valid. This device asked to connect" + from + " " + ago(r.Time) + ".", cGreen
		}
	}
	return chk, true, "✓ Valid device ID.", cGreen
}

// handle processes the form's clicks (before the page is laid out).
func (f *deviceForm) handle(gtx C, u *UI, p *devicesPage, snap Snapshot, data devData) {
	p.mu.Lock()
	if f.closeReq {
		f.open, f.closeReq = false, false
	}
	p.mu.Unlock()
	if !f.open {
		return
	}
	if f.close.Clicked(gtx) {
		f.open = false
		// A save still running now reports on the page, not in this form.
		p.mu.Lock()
		f.gen++
		p.mu.Unlock()
		return
	}
	if f.advClk.Clicked(gtx) {
		f.advanced = !f.advanced
	}
	for _, n := range data.nearby {
		if c := f.nearbyClk[n.DeviceID]; c != nil && c.Clicked(gtx) {
			f.id.SetText(n.DeviceID)
			for _, r := range snap.PendingDevices {
				if syncthing.SameDevice(r.DeviceID, n.DeviceID) && f.name.Text() == "" {
					f.name.SetText(r.Name)
				}
			}
		}
	}
	if !f.save.Clicked(gtx) {
		return
	}
	chk, ok, _, _ := f.idState(data, snap)
	if !ok {
		return
	}
	setErr := func(msg string) {
		p.mu.Lock()
		f.err = msg
		p.mu.Unlock()
	}
	addrs, err := syncthing.ParseAddresses(f.addrs.Text())
	if err != nil {
		setErr(err.Error())
		f.advanced = true
		return
	}
	send, err1 := strconv.Atoi(strings.TrimSpace(f.send.Text()))
	recv, err2 := strconv.Atoi(strings.TrimSpace(f.recv.Text()))
	if err1 != nil || err2 != nil || send < 0 || recv < 0 {
		setErr("Speed limits: enter a whole number of KiB/s (0 = no limit).")
		f.advanced = true
		return
	}
	d := syncthing.DeviceSettings{
		DeviceID: chk.ID, Name: strings.TrimSpace(f.name.Text()), Addresses: addrs, Compression: f.comp.Value,
		Introducer: f.introducer.Value, AutoAcceptFolders: f.autoAccept.Value, Untrusted: f.untrusted.Value,
		MaxSendKbps: send, MaxRecvKbps: recv,
	}
	// Folder shares to change. An untrusted device gets folders only with a
	// per-folder password, which this form doesn't set: none are changed.
	var shareOn, shareOff []syncthing.DevFolder
	if !d.Untrusted {
		for _, fo := range f.folders {
			b := f.share[fo.ID]
			if b == nil {
				continue
			}
			if b.Value && !f.shareWas[fo.ID] {
				shareOn = append(shareOn, fo)
			} else if !b.Value && f.shareWas[fo.ID] {
				shareOff = append(shareOff, fo)
			}
		}
	}
	name := d.Name
	if name == "" {
		name = "Device " + syncthing.ShortID(d.DeviceID)
	}
	var msg string
	switch {
	case f.edit:
		msg = name + " is saved."
		if drops := f.untrustedDrops(); len(drops) > 0 {
			msg += " As an untrusted device it no longer gets " + strings.Join(drops, ", ") + " unless a folder has a password for it (no files were deleted)."
		}
	case f.accept:
		msg = name + " is accepted. It connects within a minute."
	default:
		msg = name + " is added. Now accept this PC on " + name + ": it asks there within a minute (step 2)."
	}
	if len(shareOn) > 0 {
		var names []string
		for _, fo := range shareOn {
			names = append(names, fo.Name())
		}
		msg += " " + name + " is asked to accept " + strings.Join(names, ", ") + "."
	}
	if u.a.demo {
		f.open = false
		p.setStatus("Demo: nothing was changed.", false)
		return
	}
	p.mu.Lock()
	if f.busy {
		p.mu.Unlock()
		return
	}
	f.busy, f.err = true, ""
	gen := f.gen
	p.mu.Unlock()
	edit, base := f.edit, f.base
	saved := false // the device itself is saved; only a share may have failed
	go func() {
		err := func() error {
			c := u.a.getClient()
			if c == nil {
				return fmt.Errorf("Syncthing is not running")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if edit {
				if err := c.UpdateDevice(ctx, d, base); err != nil {
					return err
				}
			} else if err := c.AddDevice(ctx, d, base); err != nil {
				return err
			}
			saved = true
			for _, fo := range shareOn {
				if err := c.ShareFolderWith(ctx, fo.ID, d.DeviceID, true); err != nil {
					return fmt.Errorf("%s is saved, but sharing %s failed (try again with Edit): %w", name, fo.Name(), err)
				}
			}
			for _, fo := range shareOff {
				if err := c.ShareFolderWith(ctx, fo.ID, d.DeviceID, false); err != nil {
					return fmt.Errorf("%s is saved, but stopping sharing %s failed (try again with Edit): %w", name, fo.Name(), err)
				}
			}
			return nil
		}()
		p.mu.Lock()
		current := f.gen == gen // the form still shows this save
		switch {
		case current && err != nil && !saved:
			f.busy, f.err = false, err.Error() // nothing changed: fix it in the form
		case err != nil:
			if current {
				f.busy, f.closeReq = false, true
			}
			p.setStatusLocked("Could not finish: "+err.Error(), true)
		default:
			if current {
				f.busy, f.closeReq = false, true
			}
			p.setStatusLocked(msg, false)
		}
		p.mu.Unlock()
		u.a.RequestPendingDevices()
		p.refresh(u, snap, true)
		u.Invalidate()
	}()
}

func (f *deviceForm) nearbyW(id string) *widget.Clickable {
	if f.nearbyClk == nil {
		f.nearbyClk = map[string]*widget.Clickable{}
	}
	if f.nearbyClk[id] == nil {
		f.nearbyClk[id] = &widget.Clickable{}
	}
	return f.nearbyClk[id]
}

func (f *deviceForm) layout(gtx C, u *UI, p *devicesPage, snap Snapshot, data devData) D {
	th := u.th
	chk, ok, idMsg, idCol := f.idState(data, snap)
	p.mu.Lock()
	busy, errMsg := f.busy, f.err
	p.mu.Unlock()

	title, saveTxt := "Add a device", "Add device"
	switch {
	case f.edit:
		title, saveTxt = "Edit "+strings.TrimSpace(f.name.Text()), "Save"
		if strings.TrimSpace(f.name.Text()) == "" {
			title = "Edit device " + syncthing.ShortID(f.editID)
		}
	case f.accept:
		title, saveTxt = "Accept a device", "Accept and add"
	}
	if busy {
		saveTxt = "Saving…"
	}

	var items []layout.Widget
	gap := func(h unit.Dp) { items = append(items, layout.Spacer{Height: h}.Layout) }

	// Device ID.
	items = append(items, lbl(th, 13, "Device ID", cText).Layout)
	gap(6)
	items = append(items, func(gtx C) D {
		return boxFull(gtx, cBg, 8, 10, func(gtx C) D {
			if f.edit || f.accept {
				return mono(lbl(th, 14, chk.ID, cMuted)).Layout(gtx)
			}
			e := material.Editor(th, &f.id, "e.g. ABCDEFG-HIJKLMN-… (paste the other device's ID)")
			e.Color, e.HintColor, e.TextSize = cText, cFaint, unit.Sp(14)
			e.Font.Typeface = monoFont
			return e.Layout(gtx)
		})
	})
	if !f.edit && idMsg != "" {
		gap(4)
		items = append(items, lbl(th, 12, idMsg, idCol).Layout)
		if ok && chk.ID != "" && syncthing.NormalizeIDText(f.id.Text()) != syncthing.NormalizeIDText(chk.ID) {
			items = append(items, oneLine(lbl(th, 11, "Will be saved as "+chk.ID, cFaint)).Layout)
		}
	}

	// Devices found on this network.
	if !f.edit && !f.accept {
		gap(14)
		items = append(items, lbl(th, 13, "Found on your network", cText).Layout)
		gap(4)
		if len(data.nearby) == 0 {
			items = append(items, lbl(th, 12, "No other Syncthing found on this network right now. That is normal for a device elsewhere: paste its ID above.", cFaint).Layout)
		}
		for _, n := range data.nearby {
			n := n
			clk := f.nearbyW(n.DeviceID)
			items = append(items, func(gtx C) D {
				return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
					return clk.Layout(gtx, func(gtx C) D {
						bg := cBg
						if clk.Hovered() || syncthing.SameDevice(n.DeviceID, chk.ID) {
							bg = cCardHi
						}
						name := "Syncthing device"
						for _, r := range snap.PendingDevices {
							if syncthing.SameDevice(r.DeviceID, n.DeviceID) && r.Name != "" {
								name = r.Name
							}
						}
						var hosts []string
						for _, a := range n.Addresses {
							if h := syncthing.HostOf(a); !slices.Contains(hosts, h) {
								hosts = append(hosts, h)
							}
						}
						return boxFull(gtx, bg, 8, 10, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return dot(gtx, cGreen, 8) }),
								layout.Rigid(layout.Spacer{Width: 10}.Layout),
								layout.Rigid(bold(lbl(th, 13, name, cText)).Layout),
								layout.Rigid(layout.Spacer{Width: 10}.Layout),
								layout.Flexed(1, oneLine(lbl(th, 12, "ID "+syncthing.ShortID(n.DeviceID)+"  ·  "+strings.Join(hosts, ", "), cMuted)).Layout),
								layout.Rigid(lbl(th, 12, "Use this", cAccent).Layout),
							)
						})
					})
				})
			})
		}
	}

	// Name.
	gap(14)
	items = append(items, func(gtx C) D {
		return field(th, gtx, "Name", "e.g. Office PC (empty: the name the device gives itself)", &f.name, false)
	})

	// Folders.
	gap(6)
	items = append(items, lbl(th, 13, "Share folders with this device", cText).Layout)
	gap(4)
	switch {
	case len(f.folders) == 0:
		items = append(items, lbl(th, 12, "This PC has no folders yet. Add one on the Folders page, then share it here with Edit.", cFaint).Layout)
	case f.untrusted.Value:
		txt := "An untrusted device only gets folders with a password, set per folder in Syncthing's web page; this form doesn't share folders with it."
		if drops := f.untrustedDrops(); len(drops) > 0 {
			txt = "Saving it as untrusted stops sharing " + strings.Join(drops, ", ") + " with it, unless a folder already has a password for it: Syncthing shares folders with an untrusted device only with a password (set per folder in Syncthing's web page). No files are deleted."
		}
		items = append(items, lbl(th, 12, txt, cAmber).Layout)
	default:
		items = append(items, lbl(th, 12, "The other device is asked to accept each folder and where to keep it. Unticking one stops sharing it; no files are deleted.", cFaint).Layout)
		for _, fo := range f.folders {
			fo := fo
			b := f.share[fo.ID]
			items = append(items, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						cb := material.CheckBox(th, b, fo.Name())
						cb.Color, cb.IconColor, cb.TextSize = cText, cAccent, unit.Sp(14)
						return cb.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(1, oneLine(lbl(th, 12, fo.Path, cFaint)).Layout),
				)
			})
		}
	}

	// Advanced.
	gap(12)
	items = append(items, func(gtx C) D {
		arrow := "▶"
		if f.advanced {
			arrow = "▼"
		}
		return f.advClk.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(lbl(th, 10, arrow, cMuted).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(bold(lbl(th, 13, "Advanced", cMuted)).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(lbl(th, 12, "addresses, introducer, compression, speed limits, untrusted", cFaint).Layout),
			)
		})
	})
	if f.advanced {
		gap(6)
		items = append(items,
			func(gtx C) D {
				return field(th, gtx, "Addresses", "dynamic", &f.addrs, false)
			},
			lbl(th, 12, "dynamic: found automatically (recommended). Or fixed addresses, e.g. tcp://192.0.2.10:22000, separated by commas.", cFaint).Layout,
			func(gtx C) D {
				return toggleRow(th, gtx, &f.introducer, "Introducer",
					"Also add the devices this one shares folders with. Only for a device you fully trust.", !f.untrusted.Value)
			},
			func(gtx C) D {
				return toggleRow(th, gtx, &f.autoAccept, "Accept its folders automatically",
					"Folders it shares are added without asking, in the default folder location.", !f.untrusted.Value)
			},
			func(gtx C) D {
				return toggleRow(th, gtx, &f.untrusted, "Untrusted (encrypted)",
					"It stores your files encrypted and can't read them. For a backup server you don't control.", true)
			},
			func(gtx C) D {
				return layout.Inset{Top: 8, Bottom: 4}.Layout(gtx, lbl(th, 14, "Compression", cText).Layout)
			},
			func(gtx C) D {
				radio := func(key, txt string) layout.FlexChild {
					return layout.Rigid(func(gtx C) D {
						r := material.RadioButton(th, &f.comp, key, txt)
						r.Color, r.IconColor, r.TextSize = cText, cAccent, unit.Sp(13)
						return layout.Inset{Right: 14}.Layout(gtx, r.Layout)
					})
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					radio("metadata", "File lists only (default)"),
					radio("always", "Everything (slow links)"),
					radio("never", "Nothing"),
				)
			},
			func(gtx C) D {
				return numberRow(th, gtx, &f.send, "Upload limit", "KiB/s", "0 = no limit.")
			},
			func(gtx C) D {
				return numberRow(th, gtx, &f.recv, "Download limit", "KiB/s", "0 = no limit.")
			},
		)
	}
	if errMsg != "" {
		gap(10)
		items = append(items, func(gtx C) D {
			return boxFull(gtx, tint(cRed, cCard, 0.12), 8, 10, lbl(th, 13, errMsg, cRed).Layout)
		})
	}

	f.list.Axis = layout.Vertical
	body := func(gtx C) D {
		gtx.Constraints.Max.Y = max(gtx.Dp(200), min(gtx.Constraints.Max.Y-gtx.Dp(150), gtx.Dp(620)))
		return material.List(th, &f.list).Layout(gtx, len(items), func(gtx C, i int) D {
			return layout.Inset{Right: 12}.Layout(gtx, items[i])
		})
	}
	return f.dlg.Layout(gtx, th, title, 680, body,
		func(gtx C) D { return button(th, gtx, &f.close, btnGhost, "Cancel", true) },
		func(gtx C) D { return button(th, gtx, &f.save, btnPrimary, saveTxt, ok && !busy) },
	)
}
