package main

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The Folders page: every folder with its state, size, devices and last
// scan; add, edit, share and stop syncing folders; each folder's ignore
// list; and folders other devices offer to share.

// uiQueue runs results of background work on the UI goroutine, so page
// state is only ever touched there.
type uiQueue struct {
	mu  sync.Mutex
	fns []func()
}

func (q *uiQueue) post(u *UI, f func()) {
	q.mu.Lock()
	q.fns = append(q.fns, f)
	q.mu.Unlock()
	u.Invalidate()
}

func (q *uiQueue) drain() {
	q.mu.Lock()
	fns := q.fns
	q.fns = nil
	q.mu.Unlock()
	for _, f := range fns {
		f()
	}
}

type folderRowW struct {
	open, rescan, pause, ignores, edit widget.Clickable
}

type pendingW struct {
	accept, later, ignore widget.Clickable
}

type foldersPage struct {
	q    uiQueue
	list widget.List
	add  widget.Clickable
	rows map[string]*folderRowW
	pend map[string]*pendingW

	stats        map[string]syncthing.FolderStats
	statsAt      time.Time
	statsLoading bool
	home         string // "~" in folder paths

	msg    string
	msgErr bool

	ed *folderEditor // the add/edit page, when open

	demoAPI   *demoFolders
	demoShown bool
	demoHook  func(e *folderEditor) // --edit-folder: fills in the editor once loaded

	// Accepting a share request.
	acc struct {
		open        bool
		p           syncthing.PendingFolder
		devName     string
		existing    *FolderView
		base        syncthing.FolderSettings
		ready, busy bool
		home        string
		path        widget.Editor
		browse      widget.Clickable
		ok, cancel  widget.Clickable
		dlg         dialog
		err         string
	}
	// Ignoring a share request for good.
	ign struct {
		open       bool
		p          syncthing.PendingFolder
		devName    string
		ok, cancel widget.Clickable
		dlg        dialog
	}
}

// badge is the number next to "Folders" in the sidebar: share requests.
func (p *foldersPage) badge(snap Snapshot) int { return len(snap.Pending) }

func (p *foldersPage) api(u *UI) folderAPI {
	if u.a.demo {
		if p.demoAPI == nil {
			p.demoAPI = newDemoFolders(u.a.st.Snapshot())
		}
		return p.demoAPI
	}
	return liveFolders{u.a}
}

func (p *foldersPage) setMsg(msg string, isErr bool) { p.msg, p.msgErr = msg, isErr }

func (p *foldersPage) row(id string) *folderRowW {
	if p.rows == nil {
		p.rows = map[string]*folderRowW{}
	}
	if p.rows[id] == nil {
		p.rows[id] = &folderRowW{}
	}
	return p.rows[id]
}

func (p *foldersPage) pw(pf syncthing.PendingFolder) *pendingW {
	if p.pend == nil {
		p.pend = map[string]*pendingW{}
	}
	k := pf.ID + "\x00" + pf.Device
	if p.pend[k] == nil {
		p.pend[k] = &pendingW{}
	}
	return p.pend[k]
}

func deviceName(snap Snapshot, id string) string {
	for _, d := range snap.Devices {
		if d.ID == id {
			return d.Name
		}
	}
	if len(id) > 7 {
		return id[:7]
	}
	return id
}

// run does f in the background and shows its error, if any.
func (p *foldersPage) run(u *UI, what string, f func(ctx context.Context, api folderAPI) error, done func()) {
	api := p.api(u)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := f(ctx, api)
		p.q.post(u, func() {
			if err != nil {
				p.setMsg(what+": "+err.Error(), true)
			} else if done != nil {
				done()
			}
		})
	}()
}

func (p *foldersPage) layout(gtx C, u *UI, snap Snapshot) D {
	p.q.drain()
	if u.a.demo && !p.demoShown {
		p.demoShown = true
		p.demoOpen(u)
	}
	if p.ed != nil {
		return p.editorLayout(gtx, u, snap)
	}
	th := u.th

	// Last-scan times: fetched when the page is shown, at most every 30 s.
	if !p.statsLoading && time.Since(p.statsAt) > 30*time.Second && snap.Running {
		p.statsLoading = true
		api := p.api(u)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			st, err := api.Stats(ctx)
			home := ""
			if p.home == "" {
				_, _, home, _ = api.Defaults(ctx)
			}
			p.q.post(u, func() {
				p.statsLoading, p.statsAt = false, time.Now()
				if err == nil {
					p.stats = st
				}
				if home != "" {
					p.home = home
				}
			})
		}()
	}

	if p.add.Clicked(gtx) {
		p.msg = ""
		p.openNew(u)
		gtx.Execute(op.InvalidateCmd{})
		return D{}
	}
	for _, f := range snap.Folders {
		w := p.row(f.ID)
		id, path, paused, name := f.ID, f.Path, f.Paused, f.Name()
		if w.open.Clicked(gtx) {
			go openPath(expandTilde(path, p.home))
		}
		if w.rescan.Clicked(gtx) {
			p.run(u, "Rescan", func(ctx context.Context, api folderAPI) error { return api.Rescan(ctx, id) },
				func() { p.setMsg("Rescanning “"+name+"”.", false) })
		}
		if w.pause.Clicked(gtx) {
			p.run(u, "Pause", func(ctx context.Context, api folderAPI) error { return api.SetPaused(ctx, id, !paused) }, nil)
		}
		if w.edit.Clicked(gtx) {
			p.msg = ""
			p.openEditor(u, id, tabGeneral)
			gtx.Execute(op.InvalidateCmd{})
			return D{}
		}
		if w.ignores.Clicked(gtx) {
			p.msg = ""
			p.openEditor(u, id, tabIgnores)
			gtx.Execute(op.InvalidateCmd{})
			return D{}
		}
	}
	for _, pf := range snap.Pending {
		w := p.pw(pf)
		pf := pf
		if w.accept.Clicked(gtx) {
			p.openAccept(u, snap, pf)
		}
		if w.later.Clicked(gtx) {
			p.run(u, "Could not dismiss it", func(ctx context.Context, api folderAPI) error { return api.Dismiss(ctx, pf) },
				func() {
					p.setMsg("Dismissed for now. "+deviceName(snap, pf.Device)+" will ask again when it next connects.", false)
				})
		}
		if w.ignore.Clicked(gtx) {
			p.ign.open, p.ign.p, p.ign.devName = true, pf, deviceName(snap, pf.Device)
		}
	}

	p.list.Axis = layout.Vertical
	sub := fmt.Sprintf("%d folders", len(snap.Folders))
	if len(snap.Folders) == 1 {
		sub = "1 folder"
	}
	sections := []layout.Widget{
		func(gtx C) D {
			return header(th, gtx, "Folders", sub+" synced on this PC",
				layout.Rigid(func(gtx C) D { return button(th, gtx, &p.add, btnPrimary, "Add folder", snap.Running) }))
		},
	}
	if p.msg != "" {
		sections = append(sections, func(gtx C) D {
			col := cAccent
			if p.msgErr {
				col = cRed
			}
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D { return note(th, gtx, col, p.msg) })
		})
	}
	if len(snap.Pending) > 0 {
		sections = append(sections, func(gtx C) D {
			return sectionTitle(th, gtx, "Share requests", "other devices want to share these folders with this PC")
		})
		for _, pf := range snap.Pending {
			pf := pf
			sections = append(sections, func(gtx C) D {
				return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D { return p.pendingCard(gtx, u, snap, pf) })
			})
		}
		sections = append(sections, func(gtx C) D {
			return sectionTitle(th, gtx, "Your folders", "")
		})
	}
	if len(snap.Folders) == 0 && snap.Running {
		sections = append(sections, func(gtx C) D {
			return note(th, gtx, cMuted, "No folders yet. Click Add folder, pick a folder on this PC and the devices to share it with.")
		})
	}
	for _, f := range snap.Folders {
		f := f
		sections = append(sections, func(gtx C) D {
			return layout.Inset{Bottom: 10}.Layout(gtx, func(gtx C) D { return p.folderCard(gtx, u, snap, f) })
		})
	}
	if !snap.Running {
		sections = append(sections, func(gtx C) D {
			return layout.Inset{Top: 20}.Layout(gtx, lbl(th, 13, "Waiting for Syncthing to start…", cMuted).Layout)
		})
	}
	dims := p.list.Layout(gtx, len(sections), func(gtx C, i int) D { return sections[i](gtx) })
	if p.acc.open {
		p.acceptDialog(gtx, u, snap)
	}
	if p.ign.open {
		p.ignoreDialog(gtx, u)
	}
	return dims
}

func folderTypeTag(t string) (string, bool) {
	switch t {
	case "sendonly":
		return "Send only", true
	case "receiveonly":
		return "Receive only", true
	case "receiveencrypted":
		return "Encrypted copy", true
	}
	return "", false
}

func (p *foldersPage) folderCard(gtx C, u *UI, snap Snapshot, f FolderView) D {
	th := u.th
	w := p.row(f.ID)
	stTxt, stCol := folderStateText(f)
	pauseTxt := "Pause"
	if f.Paused {
		pauseTxt = "Resume"
	}
	running := snap.Running
	return boxFull(gtx, cCard, 12, 16, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(bold(oneLine(lbl(th, 16, f.Name(), cText))).Layout),
									layout.Rigid(layout.Spacer{Width: 10}.Layout),
									layout.Rigid(func(gtx C) D { return pill(th, gtx, stCol, stTxt) }),
									layout.Rigid(func(gtx C) D {
										t, ok := folderTypeTag(f.Type)
										if !ok {
											return D{}
										}
										return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D { return tag(th, gtx, cSky, t) })
									}),
								)
							}),
							layout.Rigid(layout.Spacer{Height: 3}.Layout),
							layout.Rigid(oneLine(lbl(th, 12, f.Path, cMuted)).Layout),
						)
					}),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &w.open, btnSubtle, "Open", true) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &w.rescan, btnGhost, "Rescan", running && !f.Paused) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &w.pause, btnGhost, pauseTxt, running) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D {
						return button(th, gtx, &w.ignores, btnGhost, "Ignore list", running && f.Type != "receiveencrypted")
					}),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &w.edit, btnGhost, "Edit", running) }),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 12}.Layout),
			layout.Rigid(func(gtx C) D { return p.facts(gtx, th, snap, f) }),
			layout.Rigid(func(gtx C) D {
				if f.Status.Error == "" {
					return D{}
				}
				return layout.Inset{Top: 8}.Layout(gtx, lbl(th, 12, f.Status.Error, cRed).Layout)
			}),
		)
	})
}

// facts is the row of small facts under a folder: size, devices, last scan.
func (p *foldersPage) facts(gtx C, th *material.Theme, snap Snapshot, f FolderView) D {
	s := f.Status
	fact := func(caption string, w layout.Widget, width int) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(unit.Dp(width))
			return layout.Inset{Right: 24}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(lbl(th, 11, strings.ToUpper(caption), cFaint).Layout),
					layout.Rigid(layout.Spacer{Height: 3}.Layout),
					layout.Rigid(w),
				)
			})
		})
	}
	size := fmt.Sprintf("%s files · %s", thousands(s.LocalFiles), humanBytes(s.LocalBytes))
	if f.Paused {
		size = "paused"
	}
	children := []layout.FlexChild{
		fact("Size", lbl(th, 13, size, cText).Layout, 190),
		fact("Shared with", func(gtx C) D { return sharedWith(gtx, th, snap, f) }, 250),
	}
	last := "-"
	if st, ok := p.stats[f.ID]; ok && !st.LastScan.IsZero() {
		last = ago(st.LastScan)
	}
	children = append(children, fact("Last scan", lbl(th, 13, last, cText).Layout, 120))
	if s.NeedFiles > 0 || s.NeedDeletes > 0 {
		children = append(children, fact("To sync", lbl(th, 13, fmt.Sprintf("%s (%s)", thousands(s.NeedFiles+s.NeedDeletes), humanBytes(s.NeedBytes)), cAmber).Layout, 0))
	}
	if s.Errors > 0 {
		children = append(children, fact("Problems", lbl(th, 13, fmt.Sprintf("%d files couldn't sync", s.Errors), cRed).Layout, 0))
	}
	return layout.Flex{}.Layout(gtx, children...)
}

// sharedWith lists the folder's other devices with a dot for connected.
func sharedWith(gtx C, th *material.Theme, snap Snapshot, f FolderView) D {
	type dv struct {
		name string
		on   bool
	}
	var ds []dv
	for _, id := range f.Devices {
		if id == snap.MyID {
			continue
		}
		d := dv{name: deviceName(snap, id)}
		for _, x := range snap.Devices {
			if x.ID == id {
				d.on = x.Connected && !x.Paused
			}
		}
		ds = append(ds, d)
	}
	if len(ds) == 0 {
		return lbl(th, 13, "only this PC", cAmber).Layout(gtx)
	}
	sort.SliceStable(ds, func(i, j int) bool { return ds[i].name < ds[j].name })
	var ch []layout.FlexChild
	for i, d := range ds {
		d := d
		if i > 0 {
			ch = append(ch, layout.Rigid(layout.Spacer{Width: 12}.Layout))
		}
		ch = append(ch,
			layout.Rigid(func(gtx C) D {
				col := cFaint
				if d.on {
					col = cGreen
				}
				return layout.Inset{Top: 5}.Layout(gtx, func(gtx C) D { return dot(gtx, col, 7) })
			}),
			layout.Rigid(layout.Spacer{Width: 5}.Layout),
			layout.Rigid(lbl(th, 13, d.name, cText).Layout),
		)
	}
	return layout.Flex{}.Layout(gtx, ch...)
}

func (p *foldersPage) pendingCard(gtx C, u *UI, snap Snapshot, pf syncthing.PendingFolder) D {
	th := u.th
	w := p.pw(pf)
	dev := deviceName(snap, pf.Device)
	var have *FolderView
	for i := range snap.Folders {
		if snap.Folders[i].ID == pf.ID {
			have = &snap.Folders[i]
		}
	}
	return boxFull(gtx, tint(cAmber, cCard, 0.08), 12, 16, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(bold(lbl(th, 15, dev+" wants to share “"+pf.Name()+"”", cText)).Layout),
					layout.Rigid(layout.Spacer{Height: 3}.Layout),
					layout.Rigid(func(gtx C) D {
						sub := "Folder ID " + pf.ID + " · asked " + ago(pf.Time)
						if have != nil {
							sub += " · you already sync this folder as “" + have.Name() + "”: accepting shares it with " + dev + " too"
						}
						return lbl(th, 12, sub, cMuted).Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						if !pf.ReceiveEncrypted {
							return D{}
						}
						return layout.Inset{Top: 3}.Layout(gtx, lbl(th, 12, dev+" shares it encrypted: this PC would keep an encrypted copy it can't open.", tintText(cAmber)).Layout)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D { return button(th, gtx, &w.ignore, btnSubtle, "Ignore", true) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(func(gtx C) D { return button(th, gtx, &w.later, btnGhost, "Later", true) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(func(gtx C) D { return button(th, gtx, &w.accept, btnPrimary, "Accept…", snap.Running) }),
		)
	})
}

func (p *foldersPage) openAccept(u *UI, snap Snapshot, pf syncthing.PendingFolder) {
	a := &p.acc
	a.open, a.p, a.devName, a.ready, a.busy, a.err = true, pf, deviceName(snap, pf.Device), false, false, ""
	a.existing = nil
	for i := range snap.Folders {
		if snap.Folders[i].ID == pf.ID {
			f := snap.Folders[i]
			a.existing = &f
		}
	}
	a.path.SingleLine = true
	a.path.SetText("")
	var paths []string
	for _, f := range snap.Folders {
		paths = append(paths, f.Path)
	}
	api := p.api(u)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		def, _, home, err := api.Defaults(ctx)
		p.q.post(u, func() {
			if !a.open || a.p != pf {
				return
			}
			if err != nil {
				a.err = "Could not read Syncthing's folder defaults: " + err.Error()
				return
			}
			a.base = withSensibleDefaults(def)
			a.home = home
			for i := range paths {
				paths[i] = expandTilde(paths[i], home)
			}
			a.path.SetText(suggestPath(def, home, pf.Name(), paths))
			a.ready = true
		})
	}()
}

func (p *foldersPage) acceptDialog(gtx C, u *UI, snap Snapshot) {
	th := u.th
	a := &p.acc
	post := func(f func()) { p.q.post(u, f) }
	if a.cancel.Clicked(gtx) {
		a.open = false
		return
	}
	if a.browse.Clicked(gtx) {
		start := expandTilde(strings.TrimSpace(a.path.Text()), a.home)
		title := "Where should “" + a.p.Name() + "” go?"
		go func() {
			path, err := pickPath(title, "Choose folder", parentDir(start), true)
			post(func() {
				if err == nil {
					a.path.SetText(path)
				} else if err != errPickCancelled {
					a.err = "Could not open the folder dialog: " + err.Error()
				}
			})
		}()
	}
	path := expandTilde(strings.TrimSpace(a.path.Text()), a.home)
	var clash, warn string
	if a.existing == nil && path != "" {
		if !filepath.IsAbs(path) {
			clash = `Use a full path, like D:\Shared\` + safeName(a.p.Name()) + "."
		}
		for _, f := range snap.Folders {
			fp := expandTilde(f.Path, a.home)
			switch {
			case cleanPath(fp) == cleanPath(path):
				clash = "That location is already synced as “" + f.Name() + "”."
			case pathInside(path, fp):
				warn = "It is inside the synced folder “" + f.Name() + "”, so those files would be synced twice."
			case pathInside(fp, path):
				warn = "The synced folder “" + f.Name() + "” is inside it, so those files would be synced twice."
			}
		}
	}
	canOK := !a.busy && (a.existing != nil || (a.ready && clash == "" && path != ""))
	if a.ok.Clicked(gtx) && canOK {
		a.busy = true
		// For a folder already synced here no path is used; if it vanished
		// meanwhile, Accept refuses rather than make one somewhere unseen.
		acceptPath := path
		if a.existing != nil {
			acceptPath = ""
		}
		pf, base, name, dev := a.p, a.base, a.p.Name(), a.devName
		api := p.api(u)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			wasExisting, err := api.Accept(ctx, pf, acceptPath, base)
			post(func() {
				a.busy = false
				if err != nil {
					a.err = "Could not accept it: " + err.Error()
					return
				}
				a.open = false
				if wasExisting {
					p.setMsg("“"+name+"” is now shared with "+dev+" too.", false)
				} else {
					p.setMsg("Accepted “"+name+"” from "+dev+". It is being synced into "+path+".", false)
				}
			})
		}()
	}
	title := "Accept “" + a.p.Name() + "” from " + a.devName
	a.dlg.Layout(gtx, th, title, 600, func(gtx C) D {
		if a.existing != nil {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(lbl(th, 14, "You already sync a folder with this ID: “"+a.existing.Name()+"” in "+a.existing.Path+".", cText).Layout),
				rowGap(8),
				layout.Rigid(lbl(th, 13, "Accepting shares that folder with "+a.devName+" too. Nothing is moved or deleted.", cMuted).Layout),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return labelled(th, gtx, "Where should it go on this PC?", "", func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							hint := "Working out a good place…"
							return textInput(th, gtx, &a.path, hint, 0, false)
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx C) D { return button(th, gtx, &a.browse, btnGhost, "Browse…", a.ready) }),
					)
				})
			}),
			layout.Rigid(lbl(th, 12, "The folder is created if it doesn't exist. If it already has files, they are kept and synced with "+a.devName+"'s.", cFaint).Layout),
			rowGap(6),
			layout.Rigid(func(gtx C) D {
				v := "Old versions of files changed or deleted by other devices are kept for 30 days (you can change this in Edit)."
				switch a.base.Versioning.Type {
				case "":
					v = "File versioning is off (you can turn it on in Edit)."
				case "trashcan":
					if a.base.Versioning.Params["cleanoutDays"] != "30" {
						v = "Old versions are kept in the trash can (as in Syncthing's defaults)."
					}
				default:
					v = "File versioning follows Syncthing's defaults (" + a.base.Versioning.Type + ")."
				}
				if a.p.ReceiveEncrypted {
					v = a.devName + " shares this folder encrypted: this PC keeps an encrypted copy it can't open."
				}
				return lbl(th, 12, v, cFaint).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				msg, col := clash, cRed
				if msg == "" {
					msg = a.err
				}
				if msg == "" {
					msg, col = warn, cAmber
				}
				if msg == "" {
					return D{}
				}
				return layout.Inset{Top: 8}.Layout(gtx, lbl(th, 13, msg, col).Layout)
			}),
		)
	},
		func(gtx C) D { return button(th, gtx, &a.cancel, btnGhost, "Cancel", true) },
		func(gtx C) D { return button(th, gtx, &a.ok, btnPrimary, "Accept", canOK) },
	)
}

func (p *foldersPage) ignoreDialog(gtx C, u *UI) {
	th := u.th
	g := &p.ign
	if g.cancel.Clicked(gtx) {
		g.open = false
		return
	}
	if g.ok.Clicked(gtx) {
		g.open = false
		pf, dev := g.p, g.devName
		p.run(u, "Could not ignore it", func(ctx context.Context, api folderAPI) error { return api.IgnorePending(ctx, pf) },
			func() { p.setMsg("Ignored “"+pf.Name()+"” from "+dev+". It won't ask again.", false) })
	}
	g.dlg.Layout(gtx, th, "Ignore “"+g.p.Name()+"” from "+g.devName+"?", 520, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(lbl(th, 14, "This PC won't show "+g.devName+"'s request for this folder again, and the folder won't be synced to this PC.", cText).Layout),
			rowGap(8),
			layout.Rigid(lbl(th, 13, "Nothing is deleted on "+g.devName+". To take it back, remove it from the device's ignored folders in Syncthing's web settings. Use Later instead to be asked again next time.", cMuted).Layout),
		)
	},
		func(gtx C) D { return button(th, gtx, &g.cancel, btnGhost, "Cancel", true) },
		func(gtx C) D { return button(th, gtx, &g.ok, btnDanger, "Ignore", true) },
	)
}

// parentDir is the folder above p, for starting a folder dialog.
func parentDir(p string) string {
	p = strings.TrimRight(p, `\/`)
	if i := strings.LastIndexAny(p, `\/`); i > 0 {
		return p[:i]
	}
	return p
}
