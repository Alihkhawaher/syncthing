package app

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
)

// folderEditor adds or edits one folder: a page with tabs (General,
// Sharing, File versioning, Ignore list, Options). Edits are sent as a PATCH
// of only what changed; the ignore list is saved after a check that nobody
// changed it meanwhile.

const (
	tabGeneral = iota
	tabSharing
	tabVersions
	tabIgnores
	tabOptions
	tabCount
)

var folderTypes = []struct{ key, title, sub string }{
	{"sendreceive", "Send & receive", "Changes made here go to the other devices, and their changes come here. The usual choice."},
	{"sendonly", "Send only", "This PC is the master copy: its changes go out, changes made elsewhere are not applied here."},
	{"receiveonly", "Receive only", "This PC only takes changes from the others. Anything changed here stays here and is flagged as a local change."},
	{"receiveencrypted", "Receive encrypted", "Keep an encrypted copy for a device that shares it with a password. Files here can't be opened. Only when adding a folder."},
}

var versioningTypes = []struct{ key, title, sub string }{
	{"", "No file versioning", "A file deleted or replaced by another device is gone from this PC (it can still be on the others)."},
	{"trashcan", "Trash can", "Like the Recycle Bin: the last version of a file deleted or replaced by another device is kept in .stversions."},
	{"simple", "Simple", "Keeps the last few versions of each file."},
	{"staggered", "Staggered", "Keeps more versions of recent changes and fewer of old ones: one per 30 s for the first hour, one per hour for a day, one per day for a month, then one per week."},
}

var pullOrders = []struct{ key, title string }{
	{"random", "Random (default)"}, {"alphabetic", "A to Z"}, {"smallestFirst", "Smallest first"},
	{"largestFirst", "Largest first"}, {"oldestFirst", "Oldest first"}, {"newestFirst", "Newest first"},
}

var diskUnits = []string{"%", "MB", "GB", "TB"}

// numField is a number box that remembers what it was set to, so an
// untouched box never changes the setting it shows.
type numField struct {
	ed      widget.Editor
	initial string
}

func (n *numField) set(s string) {
	n.ed.SingleLine = true
	n.ed.SetText(s)
	n.initial = s
}

func (n *numField) text() string  { return strings.TrimSpace(n.ed.Text()) }
func (n *numField) changed() bool { return n.text() != n.initial }

func fmtNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

type folderEditor struct {
	isNew   bool
	loading bool
	loadErr string
	orig    syncthing.FolderSettings
	home    string

	tab  int
	tabs [tabCount]widget.Clickable
	list widget.List

	label, path, id widget.Editor
	autoLabel       string
	browse          widget.Clickable

	typ    string
	typClk [4]widget.Clickable

	devs map[string]*widget.Bool

	vType                                              string
	vClk                                               [4]widget.Clickable
	trashDays, simpleKeep, simpleDays, stagDays, vPath numField

	watch, perms                            widget.Bool
	initWatch, initPerms                    bool
	rescanMin, watchDelay, maxConf, minFree numField
	unit, initUnit                          string
	unitClk                                 [4]widget.Clickable
	order                                   string
	orderClk                                [6]widget.Clickable
	showMore                                bool
	moreBtn                                 widget.Clickable

	ign ignoreEditor

	back, save, remove, openDir widget.Clickable
	saving                      bool
	msg                         string
	msgErr                      bool

	removeOpen                               bool
	removeDlg                                dialog
	removeOK, removeNo                       widget.Clickable
	discardOpen                              bool
	discardDlg                               dialog
	discardOK, discardNo                     widget.Clickable
	conflictOpen                             bool
	conflictDlg                              dialog
	conflictReload, conflictKeep, conflictNo widget.Clickable
}

// fill sets every box from f (the folder as saved, or the defaults for a
// new one).
func (e *folderEditor) fill(f syncthing.FolderSettings, ignores syncthing.IgnoreFile) {
	e.orig = f.Clone()
	e.loading, e.loadErr = false, ""
	e.label.SingleLine, e.path.SingleLine, e.id.SingleLine = true, true, true
	e.label.SetText(f.Label)
	e.path.SetText(f.Path)
	e.id.SetText(f.ID)
	e.path.ReadOnly = !e.isNew
	e.id.ReadOnly = !e.isNew
	e.autoLabel = f.Label
	e.typ = f.Type
	if e.typ == "" {
		e.typ = "sendreceive"
	}
	e.devs = map[string]*widget.Bool{}
	for _, d := range f.Devices {
		e.devs[d.DeviceID] = &widget.Bool{Value: true}
	}

	v := f.Versioning
	e.vType = v.Type
	params := func(key, typ, own, other string) string {
		if v.Type == typ {
			if x, ok := v.Params[key]; ok && x != "" {
				return x
			}
			return own // Syncthing's own default for a missing value
		}
		return other // our suggestion when switching to this type
	}
	e.trashDays.set(params("cleanoutDays", "trashcan", "0", "30"))
	e.simpleKeep.set(params("keep", "simple", "5", "5"))
	e.simpleDays.set(params("cleanoutDays", "simple", "0", "0"))
	stag := params("maxAge", "staggered", "31536000", "31536000")
	if secs, err := strconv.ParseFloat(stag, 64); err == nil {
		stag = fmtNum(math.Round(secs/86400*100) / 100)
	}
	e.stagDays.set(stag)
	e.vPath.set(v.FSPath)

	e.watch.Value, e.initWatch = f.FSWatcherEnabled, f.FSWatcherEnabled
	e.perms.Value, e.initPerms = f.IgnorePerms, f.IgnorePerms
	e.rescanMin.set(fmtNum(float64(f.RescanIntervalS) / 60))
	e.watchDelay.set(fmtNum(f.FSWatcherDelayS))
	e.maxConf.set(strconv.Itoa(f.MaxConflicts))
	e.minFree.set(fmtNum(f.MinDiskFree.Value))
	e.unit, e.initUnit = f.MinDiskFree.Unit, f.MinDiskFree.Unit
	if e.unit == "" {
		e.unit, e.initUnit = "%", "%"
	}
	e.order = f.Order
	if e.order == "" {
		e.order = "random"
	}
	e.ign.tg.off, e.ign.tg.folderID = e.isNew, f.ID
	e.ign.reset(expandTilde(f.Path, e.home), ignores)
}

// build returns the folder as the form now describes it, and what stops it
// being saved.
func (e *folderEditor) build(snap Snapshot) (syncthing.FolderSettings, []string) {
	f := e.orig.Clone()
	var probs []string
	f.Label = strings.TrimSpace(e.label.Text())
	if e.isNew {
		f.Path = strings.TrimSpace(e.path.Text())
		f.ID = strings.TrimSpace(e.id.Text())
		switch {
		case f.Path == "":
			probs = append(probs, "Choose where the folder is (General).")
		case !filepath.IsAbs(f.Path) && !strings.HasPrefix(f.Path, "~"):
			probs = append(probs, `Use a full path, like D:\Documents (General).`)
		}
		for _, x := range snap.Folders {
			if f.Path != "" && cleanPath(expandTilde(f.Path, e.home)) == cleanPath(expandTilde(x.Path, e.home)) {
				probs = append(probs, "This path is already synced as “"+x.Name()+"”.")
			}
			if x.ID == f.ID {
				probs = append(probs, "The folder ID “"+f.ID+"” is already used by “"+x.Name()+"” (Options).")
			}
		}
		if f.ID == "" {
			probs = append(probs, "The folder ID can't be empty (Options).")
		}
	}
	f.Type = e.typ

	// Devices: keep every entry as it was (encryption passwords included),
	// drop the unticked ones, add the newly ticked ones.
	var devs []syncthing.FolderDevice
	for _, d := range e.orig.Devices {
		if b, ok := e.devs[d.DeviceID]; ok && !b.Value && d.DeviceID != snap.MyID {
			continue
		}
		devs = append(devs, d)
	}
	var added []string
	for id, b := range e.devs {
		if b.Value && !e.orig.SharedWith(id) {
			added = append(added, id)
		}
	}
	sort.Strings(added)
	for _, id := range added {
		devs = append(devs, syncthing.FolderDevice{DeviceID: id})
	}
	f.Devices = devs

	// Versioning.
	v := e.orig.Versioning
	v.Params = map[string]string{}
	for k, x := range e.orig.Versioning.Params {
		v.Params[k] = x
	}
	sameType := e.vType == e.orig.Versioning.Type
	setP := func(key string, n *numField, ok func(float64) bool, name string, conv func(float64) string) {
		if sameType && !n.changed() {
			return
		}
		x, err := strconv.ParseFloat(n.text(), 64)
		if err != nil || !ok(x) {
			probs = append(probs, name+": enter a number (File versioning).")
			return
		}
		v.Params[key] = conv(x)
	}
	whole := func(x float64) string { return strconv.Itoa(int(math.Round(x))) }
	nonNeg := func(x float64) bool { return x >= 0 }
	if !sameType {
		v.Type = e.vType
		v.Params = map[string]string{}
	}
	switch e.vType {
	case "trashcan":
		setP("cleanoutDays", &e.trashDays, nonNeg, "Days to keep", whole)
	case "simple":
		setP("keep", &e.simpleKeep, func(x float64) bool { return x >= 1 }, "Versions to keep", whole)
		setP("cleanoutDays", &e.simpleDays, nonNeg, "Days to keep", whole)
	case "staggered":
		setP("maxAge", &e.stagDays, nonNeg, "Longest time to keep", func(x float64) string { return strconv.Itoa(int(math.Round(x * 86400))) })
	}
	if e.vPath.changed() {
		v.FSPath = e.vPath.text()
	}
	f.Versioning = v

	f.FSWatcherEnabled = e.watch.Value
	f.IgnorePerms = e.perms.Value
	if e.rescanMin.changed() {
		if x, err := strconv.ParseFloat(e.rescanMin.text(), 64); err == nil && x >= 0 {
			f.RescanIntervalS = int(math.Round(x * 60))
		} else {
			probs = append(probs, "Full rescan every: enter minutes, 0 for never (Options).")
		}
	}
	if e.watchDelay.changed() {
		if x, err := strconv.ParseFloat(e.watchDelay.text(), 64); err == nil && x > 0 {
			f.FSWatcherDelayS = x
		} else {
			probs = append(probs, "Wait after a change: enter seconds (Options).")
		}
	}
	if e.maxConf.changed() {
		if x, err := strconv.Atoi(e.maxConf.text()); err == nil && x >= -1 {
			f.MaxConflicts = x
		} else {
			probs = append(probs, "Conflict copies: enter a number, -1 for no limit (Options).")
		}
	}
	if e.minFree.changed() || e.unit != e.initUnit {
		if x, err := strconv.ParseFloat(e.minFree.text(), 64); err == nil && x >= 0 && (e.unit != "%" || x <= 100) {
			f.MinDiskFree = syncthing.DiskSize{Value: x, Unit: e.unit}
		} else {
			probs = append(probs, "Minimum free disk space: enter a number (Options).")
		}
	}
	f.Order = e.order
	if e.orig.Order == "" && e.order == "random" {
		f.Order = ""
	}
	if e.ign.dirty() && e.typ != "receiveencrypted" {
		for _, p := range e.ign.problems() {
			probs = append(probs, "Ignore list "+p+".")
		}
	}
	return f, probs
}

func (e *folderEditor) dirty(snap Snapshot) bool {
	if e.loading || e.loadErr != "" {
		return false
	}
	f, _ := e.build(snap)
	if e.isNew {
		return f.Path != "" || len(f.Devices) > 1
	}
	return len(syncthing.FolderPatch(e.orig, f)) > 0 || e.ign.dirty()
}

// --- layout ---

func (p *foldersPage) editorLayout(gtx C, u *UI, snap Snapshot) D {
	e := p.ed
	th := u.th
	post := func(f func()) { p.q.post(u, f) }

	if e.back.Clicked(gtx) {
		if e.dirty(snap) {
			e.discardOpen = true
		} else {
			p.ed = nil
			gtx.Execute(op.InvalidateCmd{})
			return D{}
		}
	}
	if e.discardNo.Clicked(gtx) {
		e.discardOpen = false
	}
	if e.discardOK.Clicked(gtx) {
		p.ed = nil
		gtx.Execute(op.InvalidateCmd{})
		return D{}
	}
	for i := range e.tabs {
		if e.tabs[i].Clicked(gtx) {
			e.tab = i
		}
	}
	if e.loading || e.loadErr != "" {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return header(th, gtx, map[bool]string{true: "Add a folder", false: "Folder"}[e.isNew], "",
					layout.Rigid(func(gtx C) D { return button(th, gtx, &e.back, btnGhost, "Back", true) }))
			}),
			layout.Rigid(func(gtx C) D {
				if e.loadErr != "" {
					return note(th, gtx, cRed, "Could not load the folder: "+e.loadErr)
				}
				return lbl(th, 13, "Loading…", cMuted).Layout(gtx)
			}),
		)
	}

	if p.demoHook != nil {
		p.demoHook(e)
		p.demoHook = nil
	}
	e.update(gtx, u, snap, post)
	if p.ed != e {
		gtx.Execute(op.InvalidateCmd{})
		return D{}
	}
	f, probs := e.build(snap)

	title := f.Label
	if title == "" {
		title = f.ID
	}
	sub := f.Path
	if e.isNew {
		title, sub = "Add a folder", "Pick a folder and the devices to share it with; the rest has sensible defaults."
	}
	saveTxt := "Save"
	if e.isNew {
		saveTxt = "Add folder"
	}
	dirty := e.dirty(snap)
	canSave := !e.saving && len(probs) == 0 && (e.isNew || dirty)

	items := []layout.Widget{
		func(gtx C) D {
			acts := []layout.FlexChild{
				layout.Rigid(func(gtx C) D { return button(th, gtx, &e.back, btnGhost, "Back", true) }),
			}
			if !e.isNew {
				acts = append(acts,
					layout.Rigid(func(gtx C) D { return button(th, gtx, &e.openDir, btnSubtle, "Open in Explorer", true) }),
					layout.Rigid(func(gtx C) D { return button(th, gtx, &e.remove, btnDanger, "Stop syncing…", !e.saving) }))
			}
			acts = append(acts, layout.Rigid(func(gtx C) D { return button(th, gtx, &e.save, btnPrimary, saveTxt, canSave) }))
			return header(th, gtx, title, sub, acts...)
		},
		func(gtx C) D {
			badges := make([]string, tabCount)
			if n := e.ign.count(); n > 0 {
				badges[tabIgnores] = strconv.Itoa(n)
			}
			if n := len(f.Devices) - 1; n > 0 {
				badges[tabSharing] = strconv.Itoa(n)
			}
			return layout.Inset{Bottom: 14}.Layout(gtx, func(gtx C) D {
				return tabBar(th, gtx, e.tabs[:], []string{"General", "Sharing", "File versioning", "Ignore list", "Options"}, e.tab, badges)
			})
		},
	}
	if e.msg != "" || len(probs) > 0 && (e.isNew && f.Path != "" || !e.isNew) {
		items = append(items, func(gtx C) D {
			msg, col := e.msg, cAccent
			if e.msgErr {
				col = cRed
			}
			if msg == "" {
				msg, col = strings.Join(probs, "  "), cAmber
			}
			return layout.Inset{Bottom: 12}.Layout(gtx, func(gtx C) D { return note(th, gtx, col, msg) })
		})
	}
	switch e.tab {
	case tabGeneral:
		items = append(items, e.generalTab(u, snap)...)
	case tabSharing:
		items = append(items, e.sharingTab(u, snap, f)...)
	case tabVersions:
		items = append(items, e.versionsTab(u)...)
	case tabIgnores:
		if e.typ == "receiveencrypted" {
			items = append(items, func(gtx C) D {
				return note(th, gtx, cMuted, "An encrypted copy has no ignore list: it keeps everything the other device sends, and can't see the names of the files.")
			})
		} else {
			items = append(items, e.ign.items(u)...)
		}
	case tabOptions:
		items = append(items, e.optionsTab(u)...)
	}
	e.list.Axis = layout.Vertical
	dims := e.list.Layout(gtx, len(items), func(gtx C, i int) D { return items[i](gtx) })

	// Dialogs, last so they are drawn on top.
	if e.typ != "receiveencrypted" {
		e.ign.dialogs(gtx, th)
	}
	if e.removeOpen {
		e.removeDialog(gtx, u, f)
	}
	if e.discardOpen {
		e.discardDlg.Layout(gtx, th, "Discard your changes?", 460, lbl(th, 14, "You changed this folder's settings or ignore list and haven't saved.", cMuted).Layout,
			func(gtx C) D { return button(th, gtx, &e.discardNo, btnGhost, "Keep editing", true) },
			func(gtx C) D { return button(th, gtx, &e.discardOK, btnDanger, "Discard", true) },
		)
	}
	if e.conflictOpen {
		e.conflictDlg.Layout(gtx, th, "The ignore list changed meanwhile", 540,
			lbl(th, 14, "Someone (or another program) changed this folder's .stignore after you opened it. Load the new list (your unsaved ignore changes are lost), or save yours over it.", cMuted).Layout,
			func(gtx C) D { return button(th, gtx, &e.conflictNo, btnGhost, "Cancel", true) },
			func(gtx C) D { return button(th, gtx, &e.conflictReload, btnGhost, "Load the new list", true) },
			func(gtx C) D { return button(th, gtx, &e.conflictKeep, btnDanger, "Save mine over it", true) },
		)
	}
	return dims
}

// update handles everything clicked in the editor this frame.
func (e *folderEditor) update(gtx C, u *UI, snap Snapshot, post func(func())) {
	p := &u.fo
	api := p.api(u)
	if e.typ != "receiveencrypted" {
		e.ign.update(gtx, u, post)
	}

	// A new folder's label follows its path until the user types one.
	if e.isNew {
		lt := strings.TrimSpace(e.label.Text())
		if lt == e.autoLabel {
			base := filepath.Base(strings.TrimSpace(e.path.Text()))
			if base == "." || base == `\` || strings.HasSuffix(base, `:\`) || base == "" {
				base = ""
			}
			if base != lt {
				e.label.SetText(base)
				e.autoLabel = base
			}
		}
		e.ign.root = expandTilde(strings.TrimSpace(e.path.Text()), e.home)
	}
	if e.browse.Clicked(gtx) {
		start := strings.TrimSpace(e.path.Text())
		if start == "" {
			start = e.home
		}
		go func() {
			path, err := pickPath("Choose the folder to sync", "Choose folder", start, true)
			post(func() {
				switch {
				case err == errPickCancelled:
				case err != nil:
					e.msg, e.msgErr = "Could not open the folder dialog: "+err.Error(), true
				default:
					e.path.SetText(path)
					e.msg = ""
				}
			})
		}()
	}
	if e.openDir.Clicked(gtx) {
		go openPath(expandTilde(e.orig.Path, e.home))
	}
	for i := range e.typClk {
		if e.typClk[i].Clicked(gtx) && e.typeEnabled(folderTypes[i].key) {
			e.typ = folderTypes[i].key
		}
	}
	for i := range e.vClk {
		if e.vClk[i].Clicked(gtx) {
			e.vType = versioningTypes[i].key
		}
	}
	for i := range e.unitClk {
		if e.unitClk[i].Clicked(gtx) {
			e.unit = diskUnits[i]
		}
	}
	for i := range e.orderClk {
		if e.orderClk[i].Clicked(gtx) {
			e.order = pullOrders[i].key
		}
	}
	if e.moreBtn.Clicked(gtx) {
		e.showMore = !e.showMore
	}
	if e.remove.Clicked(gtx) {
		e.removeOpen = true
	}
	if e.removeNo.Clicked(gtx) {
		e.removeOpen = false
	}
	if e.removeOK.Clicked(gtx) && !e.saving {
		e.saving = true
		id, name, path := e.orig.ID, e.orig.Label, e.orig.Path
		if name == "" {
			name = id
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := api.Remove(ctx, id)
			post(func() {
				e.saving, e.removeOpen = false, false
				if err != nil {
					e.msg, e.msgErr = "Could not stop syncing: "+err.Error(), true
					return
				}
				if p.ed == e {
					p.ed = nil
				}
				p.setMsg("Stopped syncing “"+name+"”. Its files are still in "+path+"; nothing was deleted.", false)
			})
		}()
	}
	if e.conflictNo.Clicked(gtx) {
		e.conflictOpen = false
	}
	if e.conflictReload.Clicked(gtx) {
		e.conflictOpen = false
		id, root := e.orig.ID, e.orig.Path
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			ig, err := api.Ignores(ctx, id)
			post(func() {
				if err != nil {
					e.msg, e.msgErr = "Could not load the ignore list: "+err.Error(), true
					return
				}
				e.ign.reset(root, ig)
				e.msg, e.msgErr = "Loaded the ignore list as it is now.", false
			})
		}()
	}
	if e.conflictKeep.Clicked(gtx) {
		e.conflictOpen = false
		e.doSave(u, snap, true)
	}
	if e.save.Clicked(gtx) {
		e.doSave(u, snap, false)
	}
}

// doSave saves the form. force skips the check that the ignore list was
// not changed elsewhere (the user chose to overwrite it).
func (e *folderEditor) doSave(u *UI, snap Snapshot, force bool) {
	p := &u.fo
	api := p.api(u)
	post := func(f func()) { p.q.post(u, f) }
	f, probs := e.build(snap)
	if len(probs) > 0 || e.saving {
		return
	}
	e.saving = true
	e.msg, e.msgErr = "Saving…", false
	encrypted := f.Type == "receiveencrypted" // has no ignore list
	ignDirty := e.ign.dirty() && !encrypted
	ignLines := e.ign.current()
	loaded := e.ign.loaded
	textMode := e.ign.textMode
	togDirty, togCur, togLoaded := e.ign.tg.dirty() && !encrypted, e.ign.tg.cur.Clone(), e.ign.tg.loaded
	if e.isNew {
		f.Path = expandTilde(f.Path, e.home)
		if encrypted {
			ignLines = nil
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			note, err := api.Add(ctx, f, ignLines)
			post(func() {
				e.saving = false
				var partial *partialAddError
				if errors.As(err, &partial) {
					// The folder exists now: the add form is done.
					if p.ed == e {
						p.ed = nil
					}
					p.setMsg(partial.Error(), true)
					return
				}
				if err != nil {
					e.msg, e.msgErr = "Could not add the folder: "+err.Error(), true
					return
				}
				name := f.Label
				if name == "" {
					name = f.ID
				}
				if p.ed == e {
					p.ed = nil
				}
				msg := "Added “" + name + "”. Syncthing is scanning it now."
				if len(f.Devices) <= 1 {
					msg += " It isn't shared with any device yet: use Edit › Sharing when you are ready."
				} else {
					msg += " The other devices will be asked to accept it."
				}
				if note != "" {
					msg += " " + note
				}
				p.setMsg(msg, false)
				p.statsAt = time.Time{}
			})
		}()
		return
	}
	orig := e.orig
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		// Apply the user's change to the folder as it is now, so a change
		// made elsewhere while the form was open is kept.
		var patch map[string]any
		patched := false
		cur, err := api.Settings(ctx, orig.ID)
		if err == nil {
			patch = syncthing.RebasePatch(orig, f, cur)
			if len(patch) > 0 {
				err = api.Patch(ctx, orig.ID, patch)
				patched = err == nil
			}
		}
		var saved *syncthing.IgnoreFile
		conflict := false
		if err == nil && ignDirty {
			var server syncthing.IgnoreFile
			server, err = api.Ignores(ctx, orig.ID)
			switch {
			case err != nil:
			case server.Unreadable():
				err = fmt.Errorf("Syncthing can't read the current ignore list (%s); it was not overwritten", server.Error)
			case !force && !slices.Equal(normIgnore(server.Lines), loaded) && !slices.Equal(normIgnore(server.Lines), ignLines):
				conflict = true
			default:
				// The toggles' file first: .stignore must never name a file
				// that isn't there. Then .stignore, also when it is the same,
				// so Syncthing reads both again and rescans.
				if need, over := togglesToSave(orig.Path, ignLines, togDirty); need {
					err = api.SaveToggles(ctx, orig.Path, togLoaded, togCur.Build(), force || over)
					if errors.Is(err, errTogglesChanged) {
						err, conflict = nil, true
						break
					}
				}
				if err == nil {
					var res syncthing.IgnoreFile
					res, err = api.SetIgnores(ctx, orig.ID, ignLines)
					if err == nil {
						saved = &res
					}
				}
			}
		}
		fresh, ferr := api.Settings(ctx, orig.ID)
		post(func() {
			if p.ed != e {
				return // the user has left this editor
			}
			e.saving = false
			if ferr == nil && err == nil {
				ig := syncthing.IgnoreFile{Lines: loaded, Error: e.ign.loadErr}
				if saved != nil {
					ig = *saved
				}
				tab := e.tab
				e.fill(fresh, ig)
				e.tab = tab
				if conflict {
					// Keep the user's unsaved list (from the text box in
					// text mode) for "Save mine over it".
					e.ign.lines = syncthing.ParseIgnoreLines(ignLines)
					e.ign.tg.cur = togCur
				}
				if textMode {
					e.ign.toText()
				}
			}
			switch {
			case err != nil:
				e.msg, e.msgErr = "Could not save: "+err.Error(), true
				if patched && ignDirty {
					e.msg += " (The other settings were saved.)"
				}
			case conflict:
				e.conflictOpen = true
				e.msg, e.msgErr = "", false
				if len(patch) > 0 {
					e.msg = "The settings were saved; the ignore list was not."
				}
			case saved != nil && saved.Error != "":
				e.msg, e.msgErr = "Saved, but Syncthing reports a problem with the ignore list: "+saved.Error, true
			case saved != nil:
				e.msg, e.msgErr = "Saved. Syncthing is rescanning the folder with the new ignore list.", false
			default:
				e.msg, e.msgErr = "Saved.", false
			}
		})
	}()
}

func (e *folderEditor) removeDialog(gtx C, u *UI, f syncthing.FolderSettings) {
	th := u.th
	name := e.orig.Label
	if name == "" {
		name = e.orig.ID
	}
	e.removeDlg.Layout(gtx, th, "Stop syncing “"+name+"”?", 540, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(lbl(th, 14, "This PC stops syncing this folder and forgets it.", cText).Layout),
			rowGap(10),
			layout.Rigid(func(gtx C) D {
				return note(th, gtx, cGreen, "Nothing is deleted. The files stay in "+e.orig.Path+", and the other devices keep their copies.")
			}),
			rowGap(10),
			layout.Rigid(lbl(th, 13, "To sync it again later, add the same folder again (or accept it when another device offers it).", cMuted).Layout),
		)
	},
		func(gtx C) D { return button(th, gtx, &e.removeNo, btnGhost, "Cancel", true) },
		func(gtx C) D { return button(th, gtx, &e.removeOK, btnDanger, "Stop syncing", !e.saving) },
	)
}

// typeEnabled: Syncthing can't turn an existing folder into an encrypted
// copy or back.
func (e *folderEditor) typeEnabled(key string) bool {
	return e.isNew || (key == "receiveencrypted") == (e.orig.Type == "receiveencrypted")
}

func (e *folderEditor) generalTab(u *UI, snap Snapshot) []layout.Widget {
	th := u.th
	items := []layout.Widget{
		func(gtx C) D {
			return card(th, gtx, "Folder", func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						hint := "Where the files are on this PC. It is created if it doesn't exist; files already in it are kept."
						if !e.isNew {
							hint = "The location can't be changed. To move a folder, stop syncing it and add the new location."
						}
						return labelled(th, gtx, "Location", hint, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx C) D { return textInput(th, gtx, &e.path, `e.g. D:\Documents`, 0, false) }),
								layout.Rigid(func(gtx C) D {
									if !e.isNew {
										return D{}
									}
									return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return button(th, gtx, &e.browse, btnGhost, "Browse…", true) })
								}),
							)
						})
					}),
					layout.Rigid(func(gtx C) D {
						if !e.isNew {
							return D{}
						}
						path := expandTilde(strings.TrimSpace(e.path.Text()), e.home)
						if path == "" {
							return D{}
						}
						var warn []string
						for _, x := range snap.Folders {
							xp := expandTilde(x.Path, e.home)
							if pathInside(path, xp) && cleanPath(path) != cleanPath(xp) {
								warn = append(warn, "It is inside the synced folder “"+x.Name()+"”, so those files would be synced twice.")
							} else if pathInside(xp, path) && cleanPath(path) != cleanPath(xp) {
								warn = append(warn, "The synced folder “"+x.Name()+"” is inside it, so those files would be synced twice.")
							}
						}
						if st, err := os.Stat(path); err == nil && !st.IsDir() {
							warn = append(warn, "That is a file, not a folder.")
						} else if err != nil && filepath.IsAbs(path) && !u.a.demo {
							warn = append(warn, "It doesn't exist yet; Syncthing will create it.")
						}
						if len(warn) == 0 {
							return D{}
						}
						return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return note(th, gtx, cAmber, strings.Join(warn, " ")) })
					}),
					layout.Rigid(func(gtx C) D {
						return labelled(th, gtx, "Name", "Shown in this app and offered to other devices. Each device can use its own name.", func(gtx C) D {
							return textInput(th, gtx, &e.label, "Folder name", 0, false)
						})
					}),
					layout.Rigid(func(gtx C) D {
						if e.isNew {
							return lbl(th, 12, "Folder ID "+strings.TrimSpace(e.id.Text())+" (change it under Options if another device already has this folder)", cFaint).Layout(gtx)
						}
						return lbl(th, 12, "Folder ID "+e.orig.ID+" (the same on every device that shares it)", cFaint).Layout(gtx)
					}),
				)
			})
		},
		func(gtx C) D {
			return card(th, gtx, "How this PC takes part", func(gtx C) D {
				ch := make([]layout.FlexChild, 0, len(folderTypes))
				for i, t := range folderTypes {
					i, t := i, t
					enabled := e.typeEnabled(t.key)
					ch = append(ch, layout.Rigid(func(gtx C) D {
						return choiceRow(th, gtx, &e.typClk[i], e.typ == t.key, enabled, t.title, t.sub)
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
			})
		},
	}
	return items
}

func (e *folderEditor) sharingTab(u *UI, snap Snapshot, f syncthing.FolderSettings) []layout.Widget {
	th := u.th
	devs := append([]DeviceView(nil), snap.Devices...)
	sort.SliceStable(devs, func(i, j int) bool { return strings.ToLower(devs[i].Name) < strings.ToLower(devs[j].Name) })
	known := map[string]bool{snap.MyID: true}
	for _, d := range devs {
		known[d.ID] = true
		if e.devs[d.ID] == nil {
			e.devs[d.ID] = &widget.Bool{}
		}
	}
	return []layout.Widget{
		func(gtx C) D {
			return card(th, gtx, "Share with", func(gtx C) D {
				ch := []layout.FlexChild{
					layout.Rigid(lbl(th, 13, "Tick the devices that should have this folder. Each one is asked to accept it (unless it accepts automatically).", cMuted).Layout),
					rowGap(8),
				}
				if len(devs) == 0 {
					ch = append(ch, layout.Rigid(func(gtx C) D {
						return note(th, gtx, cMuted, "No other devices yet. Connect a device on the Devices page first; you can share this folder with it later.")
					}))
				}
				for _, d := range devs {
					d := d
					ch = append(ch, layout.Rigid(func(gtx C) D {
						sub := "Not connected"
						if d.Connected {
							sub = "Connected"
						}
						sub += " · " + d.ID[:min(7, len(d.ID))]
						for _, x := range e.orig.Devices {
							if x.DeviceID == d.ID && x.EncryptionPassword != "" {
								sub += " · shared encrypted (it can't read the files)"
							}
							if x.DeviceID == d.ID && x.IntroducedBy != "" {
								sub += " · added by an introducer"
							}
						}
						return checkRow(th, gtx, e.devs[d.ID], d.Name, sub)
					}))
				}
				for _, x := range e.orig.Devices {
					if known[x.DeviceID] {
						continue
					}
					x := x
					ch = append(ch, layout.Rigid(func(gtx C) D {
						return layout.Inset{Top: 4}.Layout(gtx, lbl(th, 12, "Also shared with an unknown device "+x.DeviceID[:min(7, len(x.DeviceID))]+" (kept as it is).", cFaint).Layout)
					}))
				}
				if len(f.Devices) <= 1 && len(devs) > 0 {
					ch = append(ch, rowGap(6), layout.Rigid(lbl(th, 12, "Not shared with any device: the folder only exists on this PC.", cAmber).Layout))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
			})
		},
	}
}

func (e *folderEditor) versionsTab(u *UI) []layout.Widget {
	th := u.th
	num := func(n *numField, caption, unitTxt, hint string) layout.Widget {
		return func(gtx C) D {
			return labelled(th, gtx, caption, hint, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return textInput(th, gtx, &n.ed, "", 90, false) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(lbl(th, 13, unitTxt, cMuted).Layout),
				)
			})
		}
	}
	return []layout.Widget{
		func(gtx C) D {
			return card(th, gtx, "Keep old versions of files", func(gtx C) D {
				ch := []layout.FlexChild{
					layout.Rigid(lbl(th, 13, "When another device changes or deletes a file, the old version on this PC can be kept in the folder's .stversions folder. Changes made on this PC itself are not kept here; turn versioning on at the other devices for those.", cMuted).Layout),
					rowGap(10),
				}
				for i, t := range versioningTypes {
					i, t := i, t
					ch = append(ch, layout.Rigid(func(gtx C) D {
						return choiceRow(th, gtx, &e.vClk[i], e.vType == t.key, true, t.title, t.sub)
					}))
				}
				if e.vType == "external" {
					ch = append(ch, layout.Rigid(func(gtx C) D {
						return note(th, gtx, cMuted, "This folder uses an external versioning program ("+e.orig.Versioning.Param("command")+"). It is kept as it is unless you choose another option above.")
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
			})
		},
		func(gtx C) D {
			if e.vType == "" || e.vType == "external" {
				return D{}
			}
			return card(th, gtx, "How long", func(gtx C) D {
				var ch []layout.FlexChild
				switch e.vType {
				case "trashcan":
					ch = append(ch, layout.Rigid(num(&e.trashDays, "Keep deleted and replaced files for", "days", "0 keeps them until you delete them yourself.")))
				case "simple":
					ch = append(ch,
						layout.Rigid(num(&e.simpleKeep, "Versions to keep of each file", "versions", "")),
						layout.Rigid(num(&e.simpleDays, "And remove versions older than", "days", "0 keeps them however old they are.")))
				case "staggered":
					ch = append(ch, layout.Rigid(num(&e.stagDays, "Remove versions older than", "days", "0 keeps them however old they are. 365 is a year.")))
				}
				ch = append(ch, layout.Rigid(func(gtx C) D {
					return labelled(th, gtx, "Keep old versions in", "Empty: the .stversions folder inside this folder.", func(gtx C) D {
						return textInput(th, gtx, &e.vPath.ed, ".stversions", 0, false)
					})
				}))
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
			})
		},
	}
}

func (e *folderEditor) optionsTab(u *UI) []layout.Widget {
	th := u.th
	numRow := func(n *numField, caption, unitTxt, hint string, w int) layout.Widget {
		return func(gtx C) D {
			return labelled(th, gtx, caption, hint, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return textInput(th, gtx, &n.ed, "", 90, false) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(lbl(th, 13, unitTxt, cMuted).Layout),
				)
			})
		}
	}
	items := []layout.Widget{
		func(gtx C) D {
			return card(th, gtx, "Noticing changes", func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return toggleRow(th, gtx, &e.watch, "Watch for changes", "Sync a change a few seconds after it happens. Off: changes are only found by the full rescan below.", true)
					}),
					layout.Rigid(numRow(&e.rescanMin, "Full rescan every", "minutes", "A safety net that looks at every file. 60 is usual; 0 never rescans (only watching).", 90)),
				)
			})
		},
		func(gtx C) D {
			return card(th, gtx, "Disk space and files", func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return labelled(th, gtx, "Stop downloading when free space is below", "Syncthing pauses this folder rather than fill the disk.", func(gtx C) D {
							sel := slices.Index(diskUnits, e.unit)
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return textInput(th, gtx, &e.minFree.ed, "1", 90, false) }),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Rigid(func(gtx C) D { return tabBar(th, gtx, e.unitClk[:], diskUnits, sel, nil) }),
							)
						})
					}),
					layout.Rigid(func(gtx C) D {
						return toggleRow(th, gtx, &e.perms, "Ignore permissions", "Don't sync read-only and other permission flags. Usual on Windows and with phones.", true)
					}),
				)
			})
		},
		func(gtx C) D {
			return card(th, gtx, "Download order", func(gtx C) D {
				ch := []layout.FlexChild{
					layout.Rigid(lbl(th, 13, "Which files to fetch first when many are waiting.", cMuted).Layout),
					rowGap(8),
				}
				row := []layout.FlexChild{}
				for i, o := range pullOrders {
					i, o := i, o
					row = append(row, layout.Flexed(1, func(gtx C) D {
						return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
							return choiceRow(th, gtx, &e.orderClk[i], e.order == o.key, true, o.title, "")
						})
					}))
				}
				ch = append(ch, layout.Rigid(func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return layout.Flex{}.Layout(gtx, row[:3]...) }),
						layout.Rigid(func(gtx C) D { return layout.Flex{}.Layout(gtx, row[3:]...) }),
					)
				}))
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, ch...)
			})
		},
		func(gtx C) D {
			t := "More options ▸"
			if e.showMore {
				t = "Fewer options ▾"
			}
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return button(th, gtx, &e.moreBtn, btnSubtle, t, true) })
		},
	}
	if e.showMore {
		items = append(items, func(gtx C) D {
			return card(th, gtx, "More options", func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(numRow(&e.watchDelay, "Wait after a change before syncing it", "seconds", "Gathers quick successive changes into one. 10 is usual.", 90)),
					layout.Rigid(numRow(&e.maxConf, "Conflict copies to keep per file", "copies", "When two devices change a file at once, the losing version is kept as a conflict copy. -1 = no limit, 0 = none (the losing version is lost).", 90)),
					layout.Rigid(func(gtx C) D {
						if !e.isNew {
							return D{}
						}
						return labelled(th, gtx, "Folder ID", "Must be the same on every device. Generated for you; change it only to match a folder another device already has.", func(gtx C) D {
							return textInput(th, gtx, &e.id, "abcde-fghij", 260, true)
						})
					}),
				)
			})
		})
	}
	return items
}

// openEditor shows the editor for an existing folder (tab: which tab).
func (p *foldersPage) openEditor(u *UI, id string, tab int) {
	e := &folderEditor{loading: true, tab: tab}
	p.ed = e
	api := p.api(u)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		f, err := api.Settings(ctx, id)
		var ig syncthing.IgnoreFile
		if err == nil {
			ig, err = api.Ignores(ctx, id)
		}
		_, _, home, _ := api.Defaults(ctx)
		p.q.post(u, func() {
			if p.ed != e {
				return
			}
			e.home = home
			if err != nil {
				e.loading, e.loadErr = false, err.Error()
				return
			}
			e.fill(f, ig)
		})
	}()
}

// openNew shows the editor for a new folder, from Syncthing's defaults.
func (p *foldersPage) openNew(u *UI) {
	e := &folderEditor{loading: true, isNew: true}
	p.ed = e
	api := p.api(u)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		def, ign, home, err := api.Defaults(ctx)
		p.q.post(u, func() {
			if p.ed != e {
				return
			}
			if err != nil {
				e.loading, e.loadErr = false, err.Error()
				return
			}
			e.home = home
			f := withSensibleDefaults(def)
			f.ID, f.Label, f.Path = newFolderID(), "", ""
			e.fill(f, syncthing.IgnoreFile{Lines: ign})
			e.ign.loaded = nil // a new folder's list counts as changed if not empty
		})
	}()
}

// withSensibleDefaults fills in what a new folder should have when
// Syncthing's defaults leave it out: the trash can, keeping 30 days.
func withSensibleDefaults(def syncthing.FolderSettings) syncthing.FolderSettings {
	f := def.Clone()
	f.Paused = false
	if f.Type == "" {
		f.Type = "sendreceive"
	}
	if f.Versioning.Type == "" {
		f.Versioning.Type = "trashcan"
		f.Versioning.Params = map[string]string{"cleanoutDays": "30"}
	}
	if f.RescanIntervalS == 0 && !f.FSWatcherEnabled {
		f.FSWatcherEnabled = true
	}
	return f
}
