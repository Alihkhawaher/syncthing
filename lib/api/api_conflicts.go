// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package api

// Conflict copies, straight from the index (no folder walk):
//
//	GET  /rest/db/conflicts[?folder=ID]               list
//	GET  /rest/db/conflicts/content?folder=ID&file=F  bytes of a conflict copy or its original (max 4 MiB)
//	POST /rest/db/conflicts/resolve                   {"folder":ID,"items":[{"conflict":F,"action":A}]}
//
// Actions: "keep-original" (conflict copy to the Recycle Bin), "keep-conflict"
// (original to the Recycle Bin, conflict copy takes its name), "keep-both"
// (conflict copy renamed "<name> (from <device> <date>)<ext>"). Nothing is
// ever deleted permanently: if the Recycle Bin is unavailable the item fails.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/syncthing/syncthing/lib/config"
	"github.com/syncthing/syncthing/lib/osutil"
)

// <name>.sync-conflict-<yyyymmdd>-<hhmmss>-<short device id><ext>
var conflictNameRe = regexp.MustCompile(`^(.*)\.sync-conflict-(\d{8})-(\d{6})-([A-Z0-9]{7})(.*)$`)

const conflictContentMax = 4 << 20

type conflictEntry struct {
	Folder           string    `json:"folder"`
	FolderLabel      string    `json:"folderLabel"`
	Conflict         string    `json:"conflict"`
	Original         string    `json:"original"`
	Time             time.Time `json:"time"`
	Device           string    `json:"device"`
	DeviceName       string    `json:"deviceName"`
	Size             int64     `json:"size"`
	Modified         time.Time `json:"modified"`
	OriginalExists   bool      `json:"originalExists"`
	OriginalSize     int64     `json:"originalSize"`
	OriginalModified time.Time `json:"originalModified"`
	// OriginalModifiedBy names the device that last changed the current
	// file: the side that won. Device/DeviceName are the side that lost.
	OriginalModifiedBy string `json:"originalModifiedBy"`
}

// parseConflictName splits a conflict copy's name into its original name,
// the conflict time and the short ID of the device whose change lost.
func parseConflictName(name string) (original string, at time.Time, device string, ok bool) {
	dir, base := path.Split(name)
	m := conflictNameRe.FindStringSubmatch(base)
	if m == nil {
		return "", time.Time{}, "", false
	}
	at, err := time.ParseInLocation("20060102150405", m[2]+m[3], time.Local)
	if err != nil {
		return "", time.Time{}, "", false
	}
	return dir + m[1] + m[5], at, m[4], true
}

func (s *service) deviceNameForShort(short string) string {
	for id, dev := range s.cfg.Devices() {
		if id.Short().String() == short {
			if id == s.id {
				return "this device"
			}
			if dev.Name != "" {
				return dev.Name
			}
			return short
		}
	}
	return short
}

func (s *service) folderConflicts(fcfg config.FolderConfiguration) ([]conflictEntry, error) {
	files, err := s.model.ConflictFiles(fcfg.ID)
	if err != nil {
		return nil, err
	}
	out := make([]conflictEntry, 0, len(files))
	for _, fm := range files {
		orig, at, dev, ok := parseConflictName(fm.Name)
		if !ok {
			continue
		}
		// The index lags behind the disk until the next scan of that path
		// (a full scan can take many minutes): don't list copies that are
		// already gone, e.g. just resolved.
		if abs, err := folderAbs(fcfg, fm.Name); err != nil {
			continue
		} else if _, err := os.Lstat(abs); errors.Is(err, os.ErrNotExist) {
			continue
		}
		e := conflictEntry{
			Folder: fcfg.ID, FolderLabel: fcfg.Label,
			Conflict: fm.Name, Original: orig, Time: at,
			Device: dev, DeviceName: s.deviceNameForShort(dev),
			Size: fm.Size, Modified: fm.ModTime(),
		}
		if of, found, err := s.model.CurrentFolderFile(fcfg.ID, orig); err == nil && found && !of.IsDeleted() {
			e.OriginalExists, e.OriginalSize, e.OriginalModified = true, of.Size, of.ModTime()
			e.OriginalModifiedBy = s.deviceNameForShort(of.ModifiedBy.String())
		}
		out = append(out, e)
	}
	return out, nil
}

func (s *service) getDBConflicts(w http.ResponseWriter, r *http.Request) {
	folder := r.URL.Query().Get("folder")
	var fcfgs []config.FolderConfiguration
	if folder != "" {
		fcfg, ok := s.cfg.Folder(folder)
		if !ok {
			http.Error(w, "no such folder", http.StatusNotFound)
			return
		}
		fcfgs = append(fcfgs, fcfg)
	} else {
		for _, fcfg := range s.cfg.Folders() {
			fcfgs = append(fcfgs, fcfg)
		}
	}
	all := []conflictEntry{}
	for _, fcfg := range fcfgs {
		if fcfg.Paused {
			continue
		}
		es, err := s.folderConflicts(fcfg)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		all = append(all, es...)
	}
	sendJSON(w, all)
}

// conflictSet returns the folder's current conflict copies and their
// originals. The content and resolve endpoints only ever touch those files.
func (s *service) conflictSet(fcfg config.FolderConfiguration) (map[string]conflictEntry, map[string]bool, error) {
	es, err := s.folderConflicts(fcfg)
	if err != nil {
		return nil, nil, err
	}
	byConflict := make(map[string]conflictEntry, len(es))
	originals := make(map[string]bool, len(es))
	for _, e := range es {
		byConflict[e.Conflict] = e
		originals[e.Original] = true
	}
	return byConflict, originals, nil
}

func folderAbs(fcfg config.FolderConfiguration, name string) (string, error) {
	clean := path.Clean(name)
	if clean == "." || strings.HasPrefix(clean, "../") || clean == ".." || path.IsAbs(clean) || strings.Contains(clean, ":") {
		return "", fmt.Errorf("bad path %q", name)
	}
	return filepath.Join(fcfg.Filesystem().URI(), osutil.NativeFilename(clean)), nil
}

func (s *service) getDBConflictContent(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	fcfg, ok := s.cfg.Folder(qs.Get("folder"))
	if !ok {
		http.Error(w, "no such folder", http.StatusNotFound)
		return
	}
	file := qs.Get("file")
	byConflict, originals, err := s.conflictSet(fcfg)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if _, isConflict := byConflict[file]; !isConflict && !originals[file] {
		http.Error(w, "not a conflict copy or its original", http.StatusForbidden)
		return
	}
	abs, err := folderAbs(fcfg, file)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	fd, err := os.Open(abs)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer fd.Close()
	if st, err := fd.Stat(); err == nil && st.Size() > conflictContentMax {
		w.Header().Set("X-Truncated", "true")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = io.Copy(w, io.LimitReader(fd, conflictContentMax))
}

type conflictResolveRequest struct {
	Folder string `json:"folder"`
	Items  []struct {
		Conflict string `json:"conflict"`
		Action   string `json:"action"`
	} `json:"items"`
}

type conflictResolveResult struct {
	Conflict string `json:"conflict"`
	Action   string `json:"action"`
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	Result   string `json:"result,omitempty"` // the file's name afterwards, if it was renamed
}

func (s *service) postDBConflictsResolve(w http.ResponseWriter, r *http.Request) {
	var req conflictResolveRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	fcfg, ok := s.cfg.Folder(req.Folder)
	if !ok {
		http.Error(w, "no such folder", http.StatusNotFound)
		return
	}
	byConflict, _, err := s.conflictSet(fcfg)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	results := make([]conflictResolveResult, 0, len(req.Items))
	var touched []string
	for _, it := range req.Items {
		res := conflictResolveResult{Conflict: it.Conflict, Action: it.Action}
		e, known := byConflict[it.Conflict]
		if !known {
			res.Error = "not a current conflict copy (already resolved?)"
			results = append(results, res)
			continue
		}
		newName, err := s.resolveConflict(fcfg, e, it.Action)
		if err != nil {
			res.Error = err.Error()
		} else {
			res.OK, res.Result = true, newName
			delete(byConflict, it.Conflict)
		}
		touched = append(touched, e.Conflict, e.Original)
		if newName != "" {
			touched = append(touched, newName)
		}
		results = append(results, res)
	}
	if len(touched) > 0 {
		// Record the changes soon rather than waiting for the watcher, but
		// don't hold the reply: a scan in progress (a full one can take many
		// minutes) would block it until it finishes.
		go func() { _ = s.model.ScanFolderSubdirs(fcfg.ID, touched) }()
	}
	sendJSON(w, results)
}

func (s *service) resolveConflict(fcfg config.FolderConfiguration, e conflictEntry, action string) (string, error) {
	conflictAbs, err := folderAbs(fcfg, e.Conflict)
	if err != nil {
		return "", err
	}
	originalAbs, err := folderAbs(fcfg, e.Original)
	if err != nil {
		return "", err
	}
	switch action {
	case "keep-original":
		return "", osutil.Trash(conflictAbs)

	case "keep-conflict":
		if _, err := os.Lstat(originalAbs); err == nil {
			if err := osutil.Trash(originalAbs); err != nil {
				return "", fmt.Errorf("could not move the current file to the Recycle Bin: %w", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err := os.Rename(conflictAbs, originalAbs); err != nil {
			return "", err
		}
		return e.Original, nil

	case "keep-both":
		ext := path.Ext(e.Original)
		stem := strings.TrimSuffix(e.Original, ext)
		label := fmt.Sprintf(" (from %s %s)", safeNamePart(e.DeviceName), e.Time.Format("2006-01-02 1504"))
		for n := 1; n < 100; n++ {
			candidate := stem + label + ext
			if n > 1 {
				candidate = fmt.Sprintf("%s%s %d%s", stem, label, n, ext)
			}
			candAbs, err := folderAbs(fcfg, candidate)
			if err != nil {
				return "", err
			}
			if _, err := os.Lstat(candAbs); errors.Is(err, os.ErrNotExist) {
				if err := os.Rename(conflictAbs, candAbs); err != nil {
					return "", err
				}
				return candidate, nil
			}
		}
		return "", errors.New("no free name for the kept copy")
	}
	return "", fmt.Errorf("unknown action %q", action)
}

// safeNamePart keeps a device name usable inside a file name.
func safeNamePart(s string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '-'
		}
		return r
	}, s)
}
