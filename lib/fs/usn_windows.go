// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at http://mozilla.org/MPL/2.0/.

//go:build windows

package fs

// NTFS change journal (USN journal) support.
//
// Syncthing normally learns about changes from ReadDirectoryChangesW and,
// after every start, by walking the whole folder. The change journal is a
// per-volume log of every change that survives restarts, so with it a start
// only needs to rescan what changed while Syncthing was not running.
//
// Everything here runs as a normal user: the journal is queried and read
// through a handle on the folder (FSCTL_READ_UNPRIVILEGED_USN_JOURNAL, Windows
// 10 1709+). Unprivileged records carry no file names, so a record's file ID
// (or its parent directory's) is turned into a path with OpenFileById and
// GetFinalPathNameByHandle.
//
// Opt in with STUSNJOURNAL=1 in Syncthing's environment.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fsctlQueryUSNJournal            = 0x000900f4
	fsctlReadUnprivilegedUSNJournal = 0x000903ab

	usnReasonDataOverwrite   = 0x00000001
	usnReasonDataExtend      = 0x00000002
	usnReasonDataTruncation  = 0x00000004
	usnReasonFileCreate      = 0x00000100
	usnReasonFileDelete      = 0x00000200
	usnReasonSecurityChange  = 0x00000800
	usnReasonRenameOldName   = 0x00001000
	usnReasonRenameNewName   = 0x00002000
	usnReasonBasicInfoChange = 0x00008000
	usnReasonHardLinkChange  = 0x00010000
	usnReasonReparsePoint    = 0x00100000
	usnReasonStreamChange    = 0x00200000

	// The reasons that can change what Syncthing records about a file.
	usnInterestingReasons = usnReasonDataOverwrite | usnReasonDataExtend | usnReasonDataTruncation |
		usnReasonFileCreate | usnReasonFileDelete | usnReasonSecurityChange | usnReasonRenameOldName |
		usnReasonRenameNewName | usnReasonBasicInfoChange | usnReasonHardLinkChange |
		usnReasonReparsePoint | usnReasonStreamChange
	usnGoneReasons = usnReasonFileDelete | usnReasonRenameOldName

	usnOutBufSize = 1 << 16

	// Past this many distinct changed paths a start-up catch-up is not worth
	// it and the normal full scan runs instead.
	usnMaxCatchUpPaths = 50000

	// Bounds for the file-ID -> path caches.
	usnMaxCacheEntries = 200000
)

// USNEnabled reports whether the change journal should be used.
func USNEnabled() bool {
	v := os.Getenv("STUSNJOURNAL")
	return v != "" && v != "0"
}

// fileID128 holds a 64-bit (USN_RECORD_V2) or 128-bit (V3) file reference.
type fileID128 [16]byte

type usnRecord struct {
	frn, parent fileID128
	extended    bool // 128-bit IDs (V3 record)
	usn         int64
	reason      uint32
	attrs       uint32
}

type usnJournal struct {
	h      windows.Handle
	in     uintptr // 4 KiB: READ_USN_JOURNAL_DATA_V1
	out    uintptr // usnOutBufSize: records
	openBy *windows.LazyProc
}

var procOpenFileByID = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenFileById")

// openUSNJournal opens the change journal of the volume holding dir.
func openUSNJournal(dir string) (*usnJournal, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, fmt.Errorf("usn: open %s: %w", dir, err)
	}
	// The ioctl rejects Go heap buffers ("user buffer is not valid"); use
	// VirtualAlloc'd, page-aligned memory for both directions.
	in, err := windows.VirtualAlloc(0, 4096, windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	out, err := windows.VirtualAlloc(0, usnOutBufSize, windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		windows.VirtualFree(in, 0, windows.MEM_RELEASE)
		windows.CloseHandle(h)
		return nil, err
	}
	return &usnJournal{h: h, in: in, out: out, openBy: procOpenFileByID}, nil
}

func (j *usnJournal) close() {
	windows.VirtualFree(j.in, 0, windows.MEM_RELEASE)
	windows.VirtualFree(j.out, 0, windows.MEM_RELEASE)
	windows.CloseHandle(j.h)
}

// query returns the journal ID and the first and next USN.
func (j *usnJournal) query() (id uint64, first, next int64, err error) {
	var jd [80]byte // USN_JOURNAL_DATA_V2
	var n uint32
	if err = windows.DeviceIoControl(j.h, fsctlQueryUSNJournal, nil, 0, &jd[0], uint32(len(jd)), &n, nil); err != nil {
		return 0, 0, 0, fmt.Errorf("usn: query journal: %w", err)
	}
	return binary.LittleEndian.Uint64(jd[0:]), int64(binary.LittleEndian.Uint64(jd[8:])), int64(binary.LittleEndian.Uint64(jd[16:])), nil
}

type readUSNJournalDataV1 struct {
	StartUsn          int64
	ReasonMask        uint32
	ReturnOnlyOnClose uint32
	Timeout           uint64
	BytesToWaitFor    uint64
	UsnJournalID      uint64
	MinMajorVersion   uint16
	MaxMajorVersion   uint16
}

// read returns the records from start (a record boundary: the journal's
// first or next USN, or a value read returned) and the USN to continue at.
func (j *usnJournal) read(start int64, id uint64) ([]usnRecord, int64, error) {
	*(*readUSNJournalDataV1)(unsafe.Pointer(j.in)) = readUSNJournalDataV1{
		StartUsn: start, ReasonMask: 0xFFFFFFFF, UsnJournalID: id, MinMajorVersion: 2, MaxMajorVersion: 3,
	}
	var n uint32
	err := windows.DeviceIoControl(j.h, fsctlReadUnprivilegedUSNJournal, (*byte)(unsafe.Pointer(j.in)),
		uint32(unsafe.Sizeof(readUSNJournalDataV1{})), (*byte)(unsafe.Pointer(j.out)), usnOutBufSize, &n, nil)
	if err != nil {
		return nil, start, fmt.Errorf("usn: read journal: %w", err)
	}
	if n < 8 {
		return nil, start, errors.New("usn: short read")
	}
	buf := unsafe.Slice((*byte)(unsafe.Pointer(j.out)), n)
	next := int64(binary.LittleEndian.Uint64(buf[0:]))
	var recs []usnRecord
	for off := uint32(8); off+8 <= n; {
		recLen := binary.LittleEndian.Uint32(buf[off:])
		if recLen == 0 || off+recLen > n {
			break
		}
		var r usnRecord
		switch binary.LittleEndian.Uint16(buf[off+4:]) {
		case 2:
			if recLen < 60 {
				break
			}
			copy(r.frn[:8], buf[off+8:off+16])
			copy(r.parent[:8], buf[off+16:off+24])
			r.usn = int64(binary.LittleEndian.Uint64(buf[off+24:]))
			r.reason = binary.LittleEndian.Uint32(buf[off+40:])
			r.attrs = binary.LittleEndian.Uint32(buf[off+52:])
			recs = append(recs, r)
		case 3:
			if recLen < 76 {
				break
			}
			r.extended = true
			copy(r.frn[:], buf[off+8:off+24])
			copy(r.parent[:], buf[off+24:off+40])
			r.usn = int64(binary.LittleEndian.Uint64(buf[off+40:]))
			r.reason = binary.LittleEndian.Uint32(buf[off+56:])
			r.attrs = binary.LittleEndian.Uint32(buf[off+68:])
			recs = append(recs, r)
		}
		off += recLen
	}
	return recs, next, nil
}

// fileIDDescriptor is FILE_ID_DESCRIPTOR.
type fileIDDescriptor struct {
	Size uint32
	Type uint32 // 0 FileIdType (64-bit), 2 ExtendedFileIdType (128-bit)
	ID   fileID128
}

// path returns the current absolute path (without a \\?\ prefix) of the file
// or directory with the given ID, or an error if it no longer exists or is
// not accessible.
func (j *usnJournal) path(id fileID128, extended bool) (string, error) {
	d := fileIDDescriptor{Size: uint32(unsafe.Sizeof(fileIDDescriptor{})), ID: id}
	if extended {
		d.Type = 2
	}
	r, _, e := j.openBy.Call(uintptr(j.h), uintptr(unsafe.Pointer(&d)), windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, 0, windows.FILE_FLAG_BACKUP_SEMANTICS)
	h := windows.Handle(r)
	if h == windows.InvalidHandle {
		return "", e
	}
	defer windows.CloseHandle(h)
	size := uint32(windows.MAX_PATH)
	for range 3 {
		buf := make([]uint16, size)
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], size, 0) // VOLUME_NAME_DOS
		if err != nil {
			return "", err
		}
		if n < size {
			p := windows.UTF16ToString(buf[:n])
			if strings.HasPrefix(p, `\\?\UNC\`) {
				return `\` + p[7:], nil
			}
			return strings.TrimPrefix(p, `\\?\`), nil
		}
		size = n + 1
	}
	return "", errors.New("usn: path too long")
}

// usnResolver turns journal records into folder-relative paths.
type usnResolver struct {
	j       *usnJournal
	fs      *BasicFilesystem
	roots   []string
	parents map[fileID128]string // dir ID -> folder-relative path, "\x00" when outside the folder
	files   map[fileID128]string // file ID -> folder-relative path, for deletes
}

const usnOutside = "\x00"

// newUSNResolver needs the folder's real location, as Windows reports paths
// from the journal: GetFinalPathNameByHandle on the open folder handle. That
// follows junctions, subst drives and mount points, which EvalSymlinks no
// longer does (Go 1.23+); comparing against the configured path alone would
// put every change "outside" such a folder and silently report nothing.
func newUSNResolver(j *usnJournal, f *BasicFilesystem, roots []string) (*usnResolver, error) {
	real, err := j.rootPath()
	if err != nil {
		return nil, fmt.Errorf("usn: real path of the folder: %w", err)
	}
	rs := []string{strings.TrimRight(real, `\`)}
	for _, r := range roots {
		r = strings.TrimRight(strings.TrimPrefix(r, `\\?\`), `\`)
		if !strings.EqualFold(r, rs[0]) {
			rs = append(rs, r)
		}
	}
	return &usnResolver{j: j, fs: f, roots: rs, parents: map[fileID128]string{}, files: map[fileID128]string{}}, nil
}

// rel maps an absolute path to the folder-relative one: "." for the folder
// itself, ok=false for anything outside. The prefix must end at a path
// separator, so D:\Sync2\x is not inside D:\Sync.
func (r *usnResolver) rel(abs string) (string, bool) {
	la := UnicodeLowercaseNormalized(strings.TrimRight(abs, `\`))
	for _, root := range r.roots {
		lr := UnicodeLowercaseNormalized(root)
		if la == lr {
			return ".", true
		}
		if strings.HasPrefix(la, lr+`\`) {
			return rel(abs, root), true
		}
	}
	return "", false
}

func (r *usnResolver) parentRel(rec usnRecord) (string, bool) {
	if p, ok := r.parents[rec.parent]; ok {
		return p, p != usnOutside
	}
	abs, err := r.j.path(rec.parent, rec.extended)
	if err != nil {
		// The directory is gone too; its own delete record covers it.
		return "", false
	}
	rel, ok := r.rel(abs)
	if len(r.parents) >= usnMaxCacheEntries {
		clear(r.parents)
	}
	if !ok {
		r.parents[rec.parent] = usnOutside
		return "", false
	}
	r.parents[rec.parent] = rel
	return rel, true
}

// resolve returns the folder-relative path to scan for a record. A deleted
// item whose path was not seen before resolves to its parent directory.
func (r *usnResolver) resolve(rec usnRecord, ignore Matcher) (string, EventType, bool) {
	if rec.reason&usnInterestingReasons == 0 {
		return "", 0, false
	}
	// Cheap filter first: is the parent inside the folder at all?
	parent, ok := r.parentRel(rec)
	if !ok {
		if rec.reason&usnGoneReasons == 0 {
			return "", 0, false
		}
		// The parent may be gone as well; fall back to what we knew.
		if p, known := r.files[rec.frn]; known {
			return r.checked(p, Remove, ignore)
		}
		return "", 0, false
	}
	isDir := rec.attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	if isDir && rec.reason&(usnReasonRenameNewName|usnReasonRenameOldName|usnReasonFileDelete) != 0 {
		// Paths under a renamed or deleted directory changed: forget them.
		clear(r.parents)
		clear(r.files)
	}
	if rec.reason&usnGoneReasons != 0 {
		if p, known := r.files[rec.frn]; known {
			delete(r.files, rec.frn)
			return r.checked(p, Remove, ignore)
		}
		return r.checkedParent(parent, ignore)
	}
	abs, err := r.j.path(rec.frn, rec.extended)
	if err != nil {
		// Changed and then removed before we got here.
		return r.checkedParent(parent, ignore)
	}
	rel, ok := r.rel(abs)
	if !ok {
		return "", 0, false
	}
	if len(r.files) >= usnMaxCacheEntries {
		clear(r.files)
	}
	r.files[rec.frn] = rel
	return r.checked(rel, NonRemove, ignore)
}

func (*usnResolver) checked(rel string, typ EventType, ignore Matcher) (string, EventType, bool) {
	if ignore != nil && rel != "." && ignore.Match(rel).IsIgnored() {
		return "", 0, false
	}
	return rel, typ, true
}

// checkedParent is for a directory standing in for an item whose name is
// unknown (a delete): the item may be un-ignored (a "!" pattern) inside an
// ignored directory, so the directory is only dropped when nothing in it can
// matter.
func (*usnResolver) checkedParent(rel string, ignore Matcher) (string, EventType, bool) {
	if ignore != nil && rel != "." && ignore.Match(rel).CanSkipDir() {
		return "", 0, false
	}
	return rel, Remove, true
}

// rootPath is the folder's real path (no \\?\ prefix), from its open handle.
func (j *usnJournal) rootPath() (string, error) {
	size := uint32(windows.MAX_PATH)
	for range 3 {
		buf := make([]uint16, size)
		n, err := windows.GetFinalPathNameByHandle(j.h, &buf[0], size, 0)
		if err != nil {
			return "", err
		}
		if n < size {
			p := windows.UTF16ToString(buf[:n])
			if strings.HasPrefix(p, `\\?\UNC\`) {
				return `\` + p[7:], nil
			}
			return strings.TrimPrefix(p, `\\?\`), nil
		}
		size = n + 1
	}
	return "", errors.New("usn: path too long")
}

// --- journal position bookkeeping, shared by the watcher and the model ---

// A cursor is "<journal id hex>:<usn>".
func formatUSNCursor(id uint64, usn int64) string {
	return strconv.FormatUint(id, 16) + ":" + strconv.FormatInt(usn, 10)
}

func parseUSNCursor(c string) (uint64, int64, bool) {
	a, b, ok := strings.Cut(c, ":")
	if !ok {
		return 0, 0, false
	}
	id, err1 := strconv.ParseUint(a, 16, 64)
	usn, err2 := strconv.ParseInt(b, 10, 64)
	return id, usn, err1 == nil && err2 == nil
}

type usnProgress struct {
	at  time.Time
	usn int64
}

var (
	usnProgressMut sync.Mutex
	usnProgressMap = map[string]*usnWatchState{}
)

type usnWatchState struct {
	id           uint64
	batches      []usnProgress // ascending; the watcher's position after each poll
	lastDelivery time.Time     // when the watcher last handed changes on
}

// markUSNDelivery records that the watcher just finished handing changes to
// the folder.
func markUSNDelivery(uri string, at time.Time) {
	usnProgressMut.Lock()
	defer usnProgressMut.Unlock()
	if s := usnProgressMap[usnKey(uri)]; s != nil {
		s.lastDelivery = at
	}
}

// USNQuietCursor returns the watcher's current position if it has handed on
// no change for at least quiet: by then every change it read has passed the
// folder's event aggregator (whose delays are well under quiet). The caller
// must also know the folder is idle, i.e. those changes were scanned.
func USNQuietCursor(uri string, quiet time.Duration) (string, bool) {
	usnProgressMut.Lock()
	defer usnProgressMut.Unlock()
	s := usnProgressMap[usnKey(uri)]
	if s == nil || len(s.batches) == 0 {
		return "", false
	}
	if !s.lastDelivery.IsZero() && time.Since(s.lastDelivery) < quiet {
		return "", false
	}
	return formatUSNCursor(s.id, s.batches[len(s.batches)-1].usn), true
}

func usnKey(uri string) string { return UnicodeLowercaseNormalized(strings.TrimPrefix(uri, `\\?\`)) }

func recordUSNProgress(uri string, id uint64, usn int64, at time.Time) {
	usnProgressMut.Lock()
	defer usnProgressMut.Unlock()
	s := usnProgressMap[usnKey(uri)]
	if s == nil || s.id != id {
		s = &usnWatchState{id: id}
		usnProgressMap[usnKey(uri)] = s
	}
	if n := len(s.batches); n > 0 && s.batches[n-1].usn == usn {
		return
	}
	s.batches = append(s.batches, usnProgress{at: at, usn: usn})
	if len(s.batches) > 4096 {
		s.batches = s.batches[len(s.batches)-2048:]
	}
}

func forgetUSNProgress(uri string) {
	usnProgressMut.Lock()
	delete(usnProgressMap, usnKey(uri))
	usnProgressMut.Unlock()
}

// USNCursor returns the current end of the journal of the volume holding uri.
func USNCursor(uri string) (string, error) {
	j, err := openUSNJournal(uri)
	if err != nil {
		return "", err
	}
	defer j.close()
	id, _, next, err := j.query()
	if err != nil {
		return "", err
	}
	return formatUSNCursor(id, next), nil
}

// USNChangedSince returns the folder-relative paths that changed since
// cursor. ok is false when the journal cannot answer (different journal,
// records already overwritten, a change at the folder root, or too many
// changes): the caller should then scan everything.
func USNChangedSince(uri, cursor string, ignore Matcher) (paths []string, ok bool, err error) {
	id, start, valid := parseUSNCursor(cursor)
	if !valid {
		return nil, false, nil
	}
	f := newBasicFilesystem(uri)
	_, roots, err := f.watchPaths(".")
	if err != nil {
		return nil, false, err
	}
	j, err := openUSNJournal(uri)
	if err != nil {
		return nil, false, err
	}
	defer j.close()
	qid, first, next, err := j.query()
	if err != nil {
		return nil, false, err
	}
	if qid != id || start < first || start > next {
		return nil, false, nil
	}
	res, err := newUSNResolver(j, f, roots)
	if err != nil {
		return nil, false, nil // can't tell what is inside the folder: full scan
	}
	seen := map[string]struct{}{}
	for cur := start; cur < next; {
		recs, n, err := j.read(cur, id)
		if err != nil {
			return nil, false, err
		}
		for _, rec := range recs {
			if rec.usn >= next {
				break
			}
			rel, _, use := res.resolve(rec, ignore)
			if !use {
				continue
			}
			if rel == "." {
				return nil, false, nil
			}
			seen[rel] = struct{}{}
			if len(seen) > usnMaxCatchUpPaths {
				return nil, false, nil
			}
		}
		if n <= cur {
			break
		}
		cur = n
	}
	paths = make([]string, 0, len(seen))
	for p := range seen {
		paths = append(paths, p)
	}
	return paths, true, nil
}
