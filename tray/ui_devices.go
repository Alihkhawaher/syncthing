package main

import (
	"context"
	"fmt"
	"github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
	"image"
	"image/color"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The Devices page: this PC's ID (text and QR), how to connect a device,
// devices asking to connect, every device with its connection and shared
// folders, and the add/edit form (ui_devices_form.go).
//
// Nothing here pairs a device or shares a folder without the user's click
// on Add device / Save, and nothing deletes files: removing a device or a
// share only changes Syncthing's configuration.

// devData is what the page fetches itself (the event-driven State has the
// connections and the requests).
type devData struct {
	configs  map[string]syncthing.DeviceSettings // by device ID
	folders  []syncthing.DevFolder
	ignored  []syncthing.IgnoredDevice
	nearby   []syncthing.NearbyDevice
	stats    map[string]syncthing.DeviceStats
	defaults syncthing.DeviceSettings // what Syncthing gives a new device
}

type devRowW struct {
	edit, pause, remove widget.Clickable
}

type reqW struct {
	accept, ignore, dismiss widget.Clickable
}

type devicesPage struct {
	mu        sync.Mutex
	data      devData
	loaded    bool
	loading   bool
	lastLoad  time.Time
	loadErr   string
	again     bool // a refresh was asked for while one was running
	status    string
	statusErr bool
	statusAt  time.Time
	copiedAt  time.Time
	busy      map[string]bool // device IDs with an action running
	demoInit  bool
	demoDlg   string // demo: the dialog to open (demo_devices.go)

	list                widget.List
	add, copyID, showID widget.Clickable
	howClk              widget.Clickable
	howOpen             bool
	rows                map[string]*devRowW
	reqs                map[string]*reqW
	unignore            map[string]*widget.Clickable

	form deviceForm

	confirm struct {
		open       bool
		id, name   string
		dlg        dialog
		ok, cancel widget.Clickable
	}
	big struct {
		open        bool
		dlg         dialog
		copy, close widget.Clickable
	}
}

// badge is the number shown next to "Devices" in the sidebar: devices
// waiting for an answer to their request to connect.
func (p *devicesPage) badge(snap Snapshot) int { return len(snap.PendingDevices) }

// statusFor is how long an outcome stays on the page.
const statusFor = 20 * time.Second

func (p *devicesPage) setStatus(msg string, isErr bool) {
	p.mu.Lock()
	p.setStatusLocked(msg, isErr)
	p.mu.Unlock()
}

func (p *devicesPage) setStatusLocked(msg string, isErr bool) {
	p.status, p.statusErr, p.statusAt = msg, isErr, time.Now()
}

func (p *devicesPage) snapshotData() (devData, bool, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.data, p.loaded, p.loadErr
}

// refresh fetches the page's data in the background: when the page is
// shown, at most every 5 s while it stays open (the window redraws at least
// every 2 s with new transfer rates), and right after each change.
func (p *devicesPage) refresh(u *UI, snap Snapshot, force bool) {
	p.mu.Lock()
	if p.loading {
		// The running fetch may have started before a change: fetch again
		// when it ends.
		p.again = p.again || force
		p.mu.Unlock()
		return
	}
	if !force && time.Since(p.lastLoad) < 5*time.Second {
		p.mu.Unlock()
		return
	}
	p.loading = true
	p.mu.Unlock()
	if u.a.demo {
		d := demoDevData(snap)
		p.mu.Lock()
		if !p.loaded {
			p.data = d
		}
		p.loaded, p.loading, p.lastLoad = true, false, time.Now()
		p.mu.Unlock()
		return
	}
	myID := snap.MyID
	go func() {
		d, err := fetchDevData(u.a.getClient(), myID)
		p.mu.Lock()
		p.loading, p.lastLoad = false, time.Now()
		if err != nil {
			p.loadErr = err.Error()
		} else {
			p.data, p.loaded, p.loadErr = d, true, ""
		}
		again := p.again
		p.again = false
		p.mu.Unlock()
		if again {
			p.refresh(u, snap, true)
		}
		u.Invalidate()
	}()
}

func fetchDevData(c *syncthing.Client, myID string) (devData, error) {
	var d devData
	if c == nil {
		return d, fmt.Errorf("Syncthing is not running")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfgs, err := c.DeviceConfigs(ctx)
	if err != nil {
		return d, err
	}
	d.configs = map[string]syncthing.DeviceSettings{}
	for _, dc := range cfgs {
		d.configs[dc.DeviceID] = dc
	}
	if d.folders, err = c.DevFolders(ctx); err != nil {
		return d, err
	}
	sort.SliceStable(d.folders, func(i, j int) bool {
		return strings.ToLower(d.folders[i].Name()) < strings.ToLower(d.folders[j].Name())
	})
	if d.defaults, err = c.DefaultDevice(ctx); err != nil {
		return d, err
	}
	d.ignored, _ = c.IgnoredDevices(ctx)
	d.stats, _ = c.DeviceStats(ctx)
	if disc, err := c.Discovery(ctx); err == nil {
		d.nearby = nearbyFrom(disc, d.configs, d.ignored, myID)
	}
	return d, nil
}

// nearbyFrom keeps the discovered devices that aren't this PC, added or
// ignored: on a LAN these are the other Syncthings local discovery heard.
func nearbyFrom(disc map[string][]string, configs map[string]syncthing.DeviceSettings, ignored []syncthing.IgnoredDevice, myID string) []syncthing.NearbyDevice {
	var out []syncthing.NearbyDevice
	for id, addrs := range disc {
		if syncthing.SameDevice(id, myID) || len(addrs) == 0 {
			continue
		}
		known := false
		for cid := range configs {
			if syncthing.SameDevice(cid, id) {
				known = true
			}
		}
		for _, ig := range ignored {
			if syncthing.SameDevice(ig.DeviceID, id) {
				known = true
			}
		}
		if !known {
			out = append(out, syncthing.NearbyDevice{DeviceID: id, Addresses: addrs})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}

// run does a change in the background, shows its outcome and refetches.
func (p *devicesPage) run(u *UI, snap Snapshot, busyID, okMsg string, f func(ctx context.Context, c *syncthing.Client) error) {
	if u.a.demo {
		p.setStatus("Demo: nothing was changed.", false)
		return
	}
	p.mu.Lock()
	if p.busy == nil {
		p.busy = map[string]bool{}
	}
	if busyID != "" && p.busy[busyID] {
		p.mu.Unlock()
		return
	}
	p.busy[busyID] = true
	p.mu.Unlock()
	go func() {
		err := func() error {
			c := u.a.getClient()
			if c == nil {
				return fmt.Errorf("Syncthing is not running")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return f(ctx, c)
		}()
		p.mu.Lock()
		delete(p.busy, busyID)
		p.mu.Unlock()
		if err != nil {
			p.setStatus("Could not do that: "+err.Error(), true)
		} else {
			p.setStatus(okMsg, false)
		}
		u.a.RequestPendingDevices()
		p.refresh(u, snap, true)
		u.Invalidate()
	}()
}

func (p *devicesPage) isBusy(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.busy[id]
}

func (p *devicesPage) rowW(id string) *devRowW {
	if p.rows == nil {
		p.rows = map[string]*devRowW{}
	}
	if p.rows[id] == nil {
		p.rows[id] = &devRowW{}
	}
	return p.rows[id]
}

func (p *devicesPage) reqW(id string) *reqW {
	if p.reqs == nil {
		p.reqs = map[string]*reqW{}
	}
	if p.reqs[id] == nil {
		p.reqs[id] = &reqW{}
	}
	return p.reqs[id]
}

func (p *devicesPage) unignoreW(id string) *widget.Clickable {
	if p.unignore == nil {
		p.unignore = map[string]*widget.Clickable{}
	}
	if p.unignore[id] == nil {
		p.unignore[id] = &widget.Clickable{}
	}
	return p.unignore[id]
}

// myName is this PC's device name from the configuration.
func (d devData) myName(myID string) string {
	if c, ok := d.configs[myID]; ok && c.Name != "" {
		return c.Name
	}
	return "This PC"
}

func (d devData) sharedWith(id string) []string {
	var names []string
	for _, f := range d.folders {
		if f.SharedWith(id) {
			names = append(names, f.Name())
		}
	}
	return names
}

func copyText(gtx C, s string) {
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
}

func (p *devicesPage) layout(gtx C, u *UI, snap Snapshot) D {
	th := u.th
	p.refresh(u, snap, false)
	data, loaded, loadErr := p.snapshotData()
	if u.a.demo && !p.demoInit && loaded {
		p.demoInit = true
		p.demoDialog(u, snap, data)
	}

	// --- clicks ---
	if p.add.Clicked(gtx) && loadedOK(data) {
		p.form.openAdd(p, data, snap, syncthing.PendingDevice{})
	}
	if p.copyID.Clicked(gtx) || p.big.copy.Clicked(gtx) {
		copyText(gtx, snap.MyID)
		p.mu.Lock()
		p.copiedAt = time.Now()
		p.mu.Unlock()
		time.AfterFunc(3*time.Second, u.Invalidate)
	}
	if p.showID.Clicked(gtx) {
		p.big.open = true
	}
	if p.big.close.Clicked(gtx) {
		p.big.open = false
	}
	if p.howClk.Clicked(gtx) {
		p.howOpen = !p.howOpen
	}
	for _, r := range snap.PendingDevices {
		w := p.reqW(r.DeviceID)
		r := r
		if w.accept.Clicked(gtx) && loadedOK(data) {
			p.form.openAdd(p, data, snap, r)
		}
		if w.ignore.Clicked(gtx) {
			p.run(u, snap, r.DeviceID, pendingName(r)+" is ignored: it can't ask again. Un-ignore it at the bottom of this page.",
				func(ctx context.Context, c *syncthing.Client) error {
					return c.IgnoreDevice(ctx, syncthing.IgnoredDevice{DeviceID: r.DeviceID, Name: r.Name, Address: r.Address, Time: time.Now()})
				})
		}
		if w.dismiss.Clicked(gtx) {
			p.run(u, snap, r.DeviceID, "Dismissed. If "+pendingName(r)+" tries again, it shows here again.",
				func(ctx context.Context, c *syncthing.Client) error { return c.DismissPendingDevice(ctx, r.DeviceID) })
		}
	}
	for _, d := range snap.Devices {
		w := p.rowW(d.ID)
		d := d
		if w.edit.Clicked(gtx) {
			// Only from the device's real configuration: a form filled from
			// guesses would write them back on Save.
			if cfg, ok := data.configs[d.ID]; ok {
				p.form.openEdit(p, data, snap, cfg)
			}
		}
		if w.pause.Clicked(gtx) {
			msg := d.Name + " is paused: nothing syncs with it until you resume it."
			if d.Paused {
				msg = d.Name + " is resumed."
			}
			p.run(u, snap, d.ID, msg, func(ctx context.Context, c *syncthing.Client) error { return c.SetDevicePaused(ctx, d.ID, !d.Paused) })
		}
		if w.remove.Clicked(gtx) {
			p.confirm.open, p.confirm.id, p.confirm.name = true, d.ID, d.Name
		}
	}
	for _, ig := range data.ignored {
		ig := ig
		if p.unignoreW(ig.DeviceID).Clicked(gtx) {
			p.run(u, snap, ig.DeviceID, "Un-ignored. If it tries to connect again, it asks here.",
				func(ctx context.Context, c *syncthing.Client) error { return c.UnignoreDevice(ctx, ig.DeviceID) })
		}
	}
	if p.confirm.cancel.Clicked(gtx) {
		p.confirm.open = false
	}
	if p.confirm.ok.Clicked(gtx) {
		id, name := p.confirm.id, p.confirm.name
		p.confirm.open = false
		p.run(u, snap, id, name+" is removed. No files were deleted; its folders here stay as they are.",
			func(ctx context.Context, c *syncthing.Client) error { return c.RemoveDevice(ctx, id) })
	}
	p.form.handle(gtx, u, p, snap, data)

	// --- page ---
	connected := 0
	for _, d := range snap.Devices {
		if d.Connected {
			connected++
		}
	}
	sub := "No other devices yet: connect one below."
	switch n := len(snap.Devices); {
	case !snap.Running:
		sub = "Syncthing is not running: devices can't be shown or changed until it is."
	case n > 0:
		sub = fmt.Sprintf("%d %s · %d connected", n, plural(n, "device", "devices"), connected)
	case !loadedOK(data):
		sub = "Reading the devices from Syncthing…"
	}
	p.list.Axis = layout.Vertical
	sections := []layout.Widget{
		func(gtx C) D {
			return header(th, gtx, "Devices", sub,
				layout.Rigid(func(gtx C) D {
					return button(th, gtx, &p.add, btnPrimary, "Add device", loadedOK(data) && (snap.Running || u.a.demo))
				}))
		},
		func(gtx C) D { return p.statusLine(gtx, th, loadErr, snap.Running) },
	}
	for _, r := range snap.PendingDevices {
		r := r
		sections = append(sections, func(gtx C) D { return p.requestCard(gtx, th, r, loadedOK(data) && snap.Running) })
	}
	// With no other device yet, connecting one is the point of the page:
	// this PC's ID and the steps come first. Otherwise the devices do.
	pairing := []layout.Widget{
		func(gtx C) D { return p.thisPC(gtx, th, snap, data) },
		func(gtx C) D { return p.howTo(gtx, th, snap, data) },
	}
	firstTime := len(snap.Devices) == 0 && snap.Running && loadedOK(data)
	if firstTime {
		sections = append(sections, pairing...)
	}
	if len(snap.Devices) > 0 {
		sections = append(sections, func(gtx C) D {
			return sectionTitle(th, gtx, "Your devices", "Edit to change a device or the folders it shares")
		})
	}
	for _, d := range snap.Devices {
		d := d
		sections = append(sections, func(gtx C) D {
			return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D { return p.deviceCard(gtx, th, snap, data, d) })
		})
	}
	if !firstTime {
		sections = append(sections, func(gtx C) D {
			return sectionTitle(th, gtx, "This PC", "Its ID, for connecting another device")
		})
		sections = append(sections, pairing...)
	}
	if len(data.ignored) > 0 {
		sections = append(sections, func(gtx C) D {
			return sectionTitle(th, gtx, "Ignored devices", "They can't ask to connect. Un-ignore one to let it ask again.")
		})
		for _, ig := range data.ignored {
			ig := ig
			sections = append(sections, func(gtx C) D { return p.ignoredRow(gtx, th, ig) })
		}
	}
	dims := p.list.Layout(gtx, len(sections), func(gtx C, i int) D { return sections[i](gtx) })

	// --- dialogs, above the page ---
	switch {
	case p.form.open:
		p.form.layout(gtx, u, p, snap, data)
	case p.confirm.open:
		p.confirmDialog(gtx, th)
	case p.big.open:
		p.bigID(gtx, th, snap, data)
	}
	return dims
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// statusLine shows the outcome of the last action for a while, and a
// problem reading from Syncthing for as long as it lasts.
func (p *devicesPage) statusLine(gtx C, th *material.Theme, loadErr string, running bool) D {
	p.mu.Lock()
	msg, isErr, at := p.status, p.statusErr, p.statusAt
	p.mu.Unlock()
	if left := statusFor - time.Since(at); msg != "" && left > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(left)})
	} else {
		msg = ""
	}
	var lines []layout.FlexChild
	add := func(txt string, col color.NRGBA) {
		lines = append(lines, layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
				return boxFull(gtx, tint(col, cCard, 0.12), 10, 12, lbl(th, 13, txt, col).Layout)
			})
		}))
	}
	if msg != "" {
		col := cAccent
		if isErr {
			col = cRed
		}
		add(msg, col)
	}
	if loadErr != "" && running {
		add("Could not read the devices from Syncthing: "+loadErr, cRed)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
}

// --- requests ---

func (p *devicesPage) requestCard(gtx C, th *material.Theme, r syncthing.PendingDevice, ready bool) D {
	w := p.reqW(r.DeviceID)
	busy := p.isBusy(r.DeviceID)
	return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
		return boxFull(gtx, tint(cAmber, cCard, 0.12), 12, 16, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					where := ""
					if r.Address != "" {
						where = " · from " + r.Address
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(bold(lbl(th, 15, pendingName(r)+" wants to connect", cText)).Layout),
						layout.Rigid(layout.Spacer{Height: 3}.Layout),
						layout.Rigid(oneLine(lbl(th, 12, "Device "+syncthing.ShortID(r.DeviceID)+where+" · "+ago(r.Time), cMuted)).Layout),
						layout.Rigid(layout.Spacer{Height: 3}.Layout),
						layout.Rigid(lbl(th, 12, "Accept only if you know this device. Ignore: it can't ask again. Dismiss: hide this until it tries again.", cFaint).Layout),
					)
				}),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &w.accept, btnPrimary, "Accept…", !busy && ready) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &w.ignore, btnGhost, "Ignore", !busy && ready) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(func(gtx C) D { return button(th, gtx, &w.dismiss, btnSubtle, "Dismiss", !busy && ready) }),
			)
		})
	})
}

// --- this PC ---

func (p *devicesPage) thisPC(gtx C, th *material.Theme, snap Snapshot, data devData) D {
	return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
		return boxFull(gtx, cCard, 12, 18, func(gtx C) D {
			if snap.MyID == "" {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(bold(lbl(th, 15, "This PC", cText)).Layout),
					layout.Rigid(layout.Spacer{Height: 4}.Layout),
					layout.Rigid(lbl(th, 13, "Syncthing is not running. This PC's device ID shows here when it is.", cMuted).Layout),
				)
			}
			l1, l2 := syncthing.IDLines(snap.MyID)
			p.mu.Lock()
			copied := time.Since(p.copiedAt) < 3*time.Second
			p.mu.Unlock()
			copyTxt := "Copy ID"
			if copied {
				copyTxt = "Copied ✓"
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(lbl(th, 12, "THIS PC", cMuted).Layout),
						layout.Rigid(layout.Spacer{Height: 2}.Layout),
						layout.Rigid(bold(lbl(th, 20, data.myName(snap.MyID), cText)).Layout),
						layout.Rigid(layout.Spacer{Height: 10}.Layout),
						layout.Rigid(lbl(th, 13, "Device ID: give it to the other device, or scan the code with the Syncthing app on a phone.", cMuted).Layout),
						layout.Rigid(layout.Spacer{Height: 8}.Layout),
						layout.Rigid(func(gtx C) D {
							return box(gtx, cBg, 8, 12, func(gtx C) D {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(mono(lbl(th, 17, l1, cText)).Layout),
									layout.Rigid(layout.Spacer{Height: 4}.Layout),
									layout.Rigid(mono(lbl(th, 17, l2, cText)).Layout),
								)
							})
						}),
						layout.Rigid(layout.Spacer{Height: 12}.Layout),
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return button(th, gtx, &p.copyID, btnGhost, copyTxt, true) }),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Rigid(func(gtx C) D { return button(th, gtx, &p.showID, btnGhost, "Show large", true) }),
							)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Width: 18}.Layout),
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return qrWidget(gtx, snap.MyID, gtx.Dp(150)) }),
						layout.Rigid(layout.Spacer{Height: 4}.Layout),
						layout.Rigid(lbl(th, 11, "Scan with the Syncthing app", cFaint).Layout),
					)
				}),
			)
		})
	})
}

func mono(l material.LabelStyle) material.LabelStyle {
	l.Font.Typeface = monoFont
	return l
}

// --- how to connect ---

func (p *devicesPage) howTo(gtx C, th *material.Theme, snap Snapshot, data devData) D {
	open := len(snap.Devices) == 0 || p.howOpen
	me := data.myName(snap.MyID)
	return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D {
		return boxFull(gtx, cCard, 12, 18, func(gtx C) D {
			titleRow := func(gtx C) D {
				arrow := "▶"
				if open {
					arrow = "▼"
				}
				t := func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(bold(lbl(th, 15, "How to connect a device", cText)).Layout),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(lbl(th, 12, "3 steps, about a minute", cFaint).Layout),
						layout.Flexed(1, layout.Spacer{}.Layout),
						layout.Rigid(lbl(th, 11, arrow, cMuted).Layout),
					)
				}
				if len(snap.Devices) == 0 {
					return t(gtx)
				}
				return p.howClk.Layout(gtx, t)
			}
			if !open {
				return titleRow(gtx)
			}
			step := func(n int, title, text string) layout.FlexChild {
				return layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								s := gtx.Dp(26)
								gtx.Constraints = layout.Exact(image.Pt(s, s))
								fillRect(gtx, tint(cAccent, cCard, 0.2), image.Pt(s, s), s/2)
								return layout.Center.Layout(gtx, bold(lbl(th, 13, fmt.Sprint(n), cAccent)).Layout)
							}),
							layout.Rigid(layout.Spacer{Width: 12}.Layout),
							layout.Flexed(1, func(gtx C) D {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(bold(lbl(th, 14, title, cText)).Layout),
									layout.Rigid(layout.Spacer{Height: 2}.Layout),
									layout.Rigid(lbl(th, 13, text, cMuted).Layout),
								)
							}),
						)
					})
				})
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(titleRow),
				step(1, "Add the other device here",
					"Click Add device and paste the other device's ID. On that device the ID is on Syncthing Tray's Devices page (or in Syncthing's web page: Actions › Show ID). On the same network it is listed in the form: just pick it."),
				step(2, "Accept on the other device",
					"Within a minute the other device shows \""+me+" wants to connect\". Accept it there. (Or add this PC's ID there the same way.) Both then show Connected."),
				step(3, "Share folders",
					"Tick the folders to share when you add the device, or later with Edit. The other device is asked to accept each folder and where to keep it. Then files sync both ways."),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 12, Left: 38}.Layout(gtx,
						lbl(th, 12, "Both devices need Syncthing running. They find each other on the same network or over the internet; there is nothing to set up on the router.", cFaint).Layout)
				}),
			)
		})
	})
}

// --- devices ---

func deviceStatus(d DeviceView) (string, color.NRGBA) {
	switch {
	case d.Paused:
		return "Paused", cSlate
	case d.Connected:
		return "Connected", cGreen
	}
	return "Not connected", cFaint
}

func (p *devicesPage) deviceCard(gtx C, th *material.Theme, snap Snapshot, data devData, d DeviceView) D {
	w := p.rowW(d.ID)
	busy := p.isBusy(d.ID)
	stTxt, stCol := deviceStatus(d)
	cfg, hasCfg := data.configs[d.ID]
	pauseTxt := "Pause"
	if d.Paused {
		pauseTxt = "Resume"
	}
	shared := data.sharedWith(d.ID)
	return boxFull(gtx, cCard, 12, 16, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(bold(oneLine(lbl(th, 16, d.Name, cText))).Layout),
							layout.Rigid(layout.Spacer{Width: 10}.Layout),
							layout.Rigid(func(gtx C) D { return pill(th, gtx, stCol, stTxt) }),
						)
					}),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &w.edit, btnGhost, "Edit", !busy && hasCfg && snap.Running) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &w.pause, btnGhost, pauseTxt, !busy && snap.Running) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &w.remove, btnSubtle, "Remove", !busy && snap.Running) }),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			// How it is connected.
			layout.Rigid(func(gtx C) D {
				parts := []string{"ID " + syncthing.ShortID(d.ID)}
				if d.Connected {
					if k := syncthing.ConnKind(d.Type); k != "" {
						parts = append(parts, k)
					}
					if d.Address != "" {
						parts = append(parts, d.Address)
					}
					if d.Version != "" {
						parts = append(parts, "Syncthing "+d.Version)
					}
				} else if hasCfg {
					parts = append(parts, "Addresses: "+syncthing.AddressesText(cfg.Addresses))
				}
				return oneLine(lbl(th, 12, strings.Join(parts, "  ·  "), cMuted)).Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: 4}.Layout),
			// Traffic and progress, or when it was last here.
			layout.Rigid(func(gtx C) D {
				var txt string
				if d.Connected {
					txt = fmt.Sprintf("↓ %s   ↑ %s   ·   %.0f%% in sync", humanRate(d.InRate), humanRate(d.OutRate), d.Completion)
				} else {
					seen := time.Time{}
					if st, ok := data.stats[d.ID]; ok {
						seen = st.LastSeen
					}
					if seen.IsZero() || seen.Year() < 2000 {
						txt = "Never connected yet"
						if len(snap.PendingDevices) == 0 && !d.Paused {
							txt += ": it connects once that device has added or accepted this PC too."
						}
					} else {
						txt = "Last seen " + ago(seen)
					}
				}
				return lbl(th, 12, txt, cFaint).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				if !d.Connected || d.Completion >= 100 {
					return D{}
				}
				return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return progress(gtx, d.Completion/100, cBlue) })
			}),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			// Shared folders.
			layout.Rigid(func(gtx C) D {
				if !loadedOK(data) {
					return D{}
				}
				if len(shared) == 0 {
					return lbl(th, 12, "No folders shared with it yet: Edit to share some.", cAmber).Layout(gtx)
				}
				children := []layout.FlexChild{layout.Rigid(lbl(th, 12, "Shares", cMuted).Layout)}
				for _, n := range shared {
					n := n
					children = append(children,
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx C) D { return labelChip(gtx, th, n) }))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
			}),
			layout.Rigid(func(gtx C) D {
				if !hasCfg {
					return D{}
				}
				var flags []string
				if cfg.Introducer {
					flags = append(flags, "introducer")
				}
				if cfg.AutoAcceptFolders {
					flags = append(flags, "accepts folders automatically")
				}
				if cfg.Untrusted {
					flags = append(flags, "untrusted (encrypted)")
				}
				if cfg.MaxSendKbps > 0 || cfg.MaxRecvKbps > 0 {
					flags = append(flags, fmt.Sprintf("limits ↑ %s ↓ %s", kbpsText(cfg.MaxSendKbps), kbpsText(cfg.MaxRecvKbps)))
				}
				if cfg.IntroducedBy != "" {
					flags = append(flags, "added by introducer "+syncthing.ShortID(cfg.IntroducedBy))
				}
				if len(flags) == 0 {
					return D{}
				}
				return layout.Inset{Top: 6}.Layout(gtx, lbl(th, 12, strings.Join(flags, "  ·  "), cFaint).Layout)
			}),
		)
	})
}

func loadedOK(d devData) bool { return d.configs != nil }

func kbpsText(k int) string {
	if k <= 0 {
		return "no limit"
	}
	return fmt.Sprintf("%d KiB/s", k)
}

// labelChip is a small neutral label (a shared folder's name).
func labelChip(gtx C, th *material.Theme, txt string) D {
	gtx.Constraints.Min = image.Point{}
	return box(gtx, cCardHi, 8, 0, func(gtx C) D {
		return layout.Inset{Left: 8, Right: 8, Top: 2, Bottom: 2}.Layout(gtx, lbl(th, 12, txt, cText).Layout)
	})
}

func (p *devicesPage) ignoredRow(gtx C, th *material.Theme, ig syncthing.IgnoredDevice) D {
	clk := p.unignoreW(ig.DeviceID)
	busy := p.isBusy(ig.DeviceID)
	name := ig.Name
	if name == "" {
		name = "Device " + syncthing.ShortID(ig.DeviceID)
	}
	parts := []string{"ID " + syncthing.ShortID(ig.DeviceID)}
	if ig.Address != "" {
		parts = append(parts, ig.Address)
	}
	if !ig.Time.IsZero() {
		parts = append(parts, "ignored "+ago(ig.Time))
	}
	return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
		return boxFull(gtx, cCard, 12, 14, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(bold(lbl(th, 14, name, cText)).Layout),
						layout.Rigid(oneLine(lbl(th, 12, strings.Join(parts, "  ·  "), cFaint)).Layout),
					)
				}),
				layout.Rigid(func(gtx C) D { return button(th, gtx, clk, btnGhost, "Un-ignore", !busy) }),
			)
		})
	})
}

// --- dialogs ---

func (p *devicesPage) confirmDialog(gtx C, th *material.Theme) D {
	name := p.confirm.name
	return p.confirm.dlg.Layout(gtx, th, "Remove "+name+"?", 520, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(lbl(th, 14, "This PC stops syncing with "+name+".", cText).Layout),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(lbl(th, 13, "No files are deleted, here or on "+name+". The folders stay where they are with everything in them; they just no longer sync with this device.", cMuted).Layout),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(lbl(th, 13, "If "+name+" still has this PC added, it will ask to connect again; ignore it there or here. You can add it back any time with its ID.", cMuted).Layout),
		)
	},
		func(gtx C) D { return button(th, gtx, &p.confirm.cancel, btnGhost, "Cancel", true) },
		func(gtx C) D { return button(th, gtx, &p.confirm.ok, btnDanger, "Remove device", true) },
	)
}

func (p *devicesPage) bigID(gtx C, th *material.Theme, snap Snapshot, data devData) D {
	p.mu.Lock()
	copied := time.Since(p.copiedAt) < 3*time.Second
	p.mu.Unlock()
	copyTxt := "Copy ID"
	if copied {
		copyTxt = "Copied ✓"
	}
	groups := strings.Split(snap.MyID, "-")
	row := func(gs []string, first int) layout.Widget {
		return func(gtx C) D {
			gtx.Constraints.Min.X = 0 // as wide as the groups, so the column centres it
			var ch []layout.FlexChild
			for i, g := range gs {
				g, n := g, first+i
				if i > 0 {
					ch = append(ch, layout.Rigid(layout.Spacer{Width: 14}.Layout))
				}
				ch = append(ch, layout.Rigid(func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(lbl(th, 11, fmt.Sprint(n), cFaint).Layout),
						layout.Rigid(func(gtx C) D {
							return box(gtx, cBg, 8, 8, mono(bold(lbl(th, 24, g, cText))).Layout)
						}),
					)
				}))
			}
			return layout.Flex{}.Layout(gtx, ch...)
		}
	}
	return p.big.dlg.Layout(gtx, th, data.myName(snap.MyID)+": device ID", 760, func(gtx C) D {
		if len(groups) != 8 {
			return lbl(th, 14, snap.MyID, cText).Layout(gtx)
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(row(groups[:4], 1)),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(row(groups[4:], 5)),
			layout.Rigid(layout.Spacer{Height: 16}.Layout),
			layout.Rigid(func(gtx C) D { return qrWidget(gtx, snap.MyID, gtx.Dp(210)) }),
			layout.Rigid(layout.Spacer{Height: 12}.Layout),
			layout.Rigid(lbl(th, 13, "Read it out group by group. It has only letters A-Z and digits 2-7: there is no 0, 1 or 8 (if typed, they count as O, I and B). Dashes don't matter.", cMuted).Layout),
		)
	},
		func(gtx C) D { return button(th, gtx, &p.big.copy, btnGhost, copyTxt, true) },
		func(gtx C) D { return button(th, gtx, &p.big.close, btnPrimary, "Close", true) },
	)
}
