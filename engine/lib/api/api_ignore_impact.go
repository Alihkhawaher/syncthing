// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package api

// What ignore patterns would stop syncing, counted from the index (no
// folder walk, nothing is changed):
//
//	POST /rest/db/ignores/impact?folder=ID
//	{"groups":[{"id":"build","lines":["build","(?d)*.tmp"]}]}
//
// The answer has the files and bytes of the folder that each line and each
// group (a file counted once) matches among what is synced now, and the
// live SQLite databases found (a file with a "-wal" journal beside it),
// the most recently changed first.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"math/bits"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/syncthing/syncthing/internal/db"
	"github.com/syncthing/syncthing/lib/ignore"
	"github.com/syncthing/syncthing/lib/ignore/ignoreresult"
	"github.com/syncthing/syncthing/lib/protocol"
)

const (
	impactMaxLines     = 64 // one bit each
	impactMaxDatabases = 200
	impactMaxBody      = 1 << 20
)

type impactGroup struct {
	ID    string   `json:"id"`
	Lines []string `json:"lines"`
}

type impactCount struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

func (c *impactCount) add(size int64) { c.Files++; c.Bytes += size }

type impactGroupResult struct {
	ID string `json:"id"`
	impactCount
	Lines []impactCount `json:"lines"`
}

type impactDatabase struct {
	Path     string    `json:"path"`
	Bytes    int64     `json:"bytes"` // the database and its journal
	Modified time.Time `json:"modified"`
}

type impactResult struct {
	impactCount                     // everything synced now
	Groups      []impactGroupResult `json:"groups"`
	Databases   []impactDatabase    `json:"databases"`
}

// impactMatchers answers which lines match a path, as a bit set. A name or
// a "*.ext" is compared directly; anything else goes through the same
// matcher the folder uses.
type impactMatchers struct {
	names     map[string]uint64
	foldNames map[string]uint64
	suffixes  []impactSuffix
	general   []impactGeneral
	dirs      map[string]uint64
}

type impactSuffix struct {
	suffix string
	fold   bool
	bit    uint64
}

type impactGeneral struct {
	m   *ignore.Matcher
	bit uint64
}

// plainName tells whether s has no character with a meaning in a pattern.
func plainName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func newImpactMatchers(lines []string) (*impactMatchers, error) {
	if len(lines) > impactMaxLines {
		return nil, fmt.Errorf("at most %d lines", impactMaxLines)
	}
	ms := &impactMatchers{names: map[string]uint64{}, foldNames: map[string]uint64{}, dirs: map[string]uint64{}}
	for i, line := range lines {
		bit := uint64(1) << i
		p, fold := strings.TrimSpace(line), ignoreresult.Ignored.IsCaseFolded() // on Windows and macOS every pattern is
		if p == "" || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "#") || strings.ContainsAny(p, "\r\n") {
			return nil, fmt.Errorf("not a pattern: %q", line)
		}
		for {
			if rest, ok := strings.CutPrefix(p, "(?d)"); ok {
				p = rest
			} else if rest, ok := strings.CutPrefix(p, "(?i)"); ok {
				p, fold = rest, true
			} else {
				break
			}
		}
		if strings.HasPrefix(p, "!") {
			return nil, fmt.Errorf("an exception ignores nothing: %q", line)
		}
		if fold && plainName(strings.TrimPrefix(p, "*")) {
			p = strings.ToLower(p)
		}
		switch {
		case plainName(p) && fold:
			ms.foldNames[p] |= bit
		case plainName(p):
			ms.names[p] |= bit
		case strings.HasPrefix(p, "*") && plainName(p[1:]):
			ms.suffixes = append(ms.suffixes, impactSuffix{p[1:], fold, bit})
		default:
			m := ignore.New(nil)
			if err := m.Parse(strings.NewReader(line), ".stignore"); err != nil {
				return nil, err
			}
			ms.general = append(ms.general, impactGeneral{m, bit})
		}
	}
	return ms, nil
}

// self is what matches this path by its own name, not through a parent.
func (ms *impactMatchers) self(p string) uint64 {
	base := path.Base(p)
	bits := ms.names[base]
	lower := ""
	if len(ms.foldNames) > 0 {
		lower = strings.ToLower(base)
		bits |= ms.foldNames[lower]
	}
	for _, s := range ms.suffixes {
		b := base
		if s.fold {
			if lower == "" {
				lower = strings.ToLower(base)
			}
			b = lower
		}
		if strings.HasSuffix(b, s.suffix) {
			bits |= s.bit
		}
	}
	for _, g := range ms.general {
		if g.m.Match(p).IsIgnored() {
			bits |= g.bit
		}
	}
	return bits
}

// dir is what matches a folder or any folder above it: a line that ignores
// a folder ignores everything inside.
func (ms *impactMatchers) dir(d string) uint64 {
	if d == "." || d == "/" || d == "" {
		return 0
	}
	if b, ok := ms.dirs[d]; ok {
		return b
	}
	b := ms.dir(path.Dir(d)) | ms.self(d)
	ms.dirs[d] = b
	return b
}

func (ms *impactMatchers) match(p string) uint64 { return ms.dir(path.Dir(p)) | ms.self(p) }

func computeImpact(ctx context.Context, groups []impactGroup, files iter.Seq[db.FileMetadata]) (impactResult, error) {
	res := impactResult{Groups: make([]impactGroupResult, len(groups)), Databases: []impactDatabase{}}
	var lines []string
	groupBits := make([]uint64, len(groups))
	first := make([]int, len(groups))
	for i, g := range groups {
		res.Groups[i] = impactGroupResult{ID: g.ID, Lines: make([]impactCount, len(g.Lines))}
		first[i] = len(lines)
		for range g.Lines {
			if len(lines) < impactMaxLines {
				groupBits[i] |= uint64(1) << len(lines)
			}
			lines = append(lines, "")
		}
		copy(lines[first[i]:], g.Lines)
	}
	ms, err := newImpactMatchers(lines)
	if err != nil {
		return res, err
	}
	perLine := make([]impactCount, len(lines))
	journals := map[string]db.FileMetadata{}
	sizes := map[string]db.FileMetadata{}
	n := 0
	for f := range files {
		if n++; n%4096 == 0 && ctx.Err() != nil {
			return res, ctx.Err()
		}
		if f.Deleted || f.Type != protocol.FileInfoTypeFile {
			continue
		}
		name := strings.ReplaceAll(f.Name, `\`, "/")
		res.add(f.Size)
		if base, ok := strings.CutSuffix(name, "-wal"); ok {
			journals[base] = f
		} else if strings.Contains(path.Base(name), ".db") || strings.Contains(path.Base(name), ".sqlite") {
			sizes[name] = f
		}
		b := ms.match(name)
		if b == 0 {
			continue
		}
		for i := range res.Groups {
			if b&groupBits[i] != 0 {
				res.Groups[i].add(f.Size)
			}
		}
		for ; b != 0; b &= b - 1 {
			perLine[bits.TrailingZeros64(b)].add(f.Size)
		}
	}
	for i := range res.Groups {
		copy(res.Groups[i].Lines, perLine[first[i]:])
	}
	for base, j := range journals {
		main, ok := sizes[base]
		if !ok {
			continue
		}
		mod := main.ModTime()
		if j.ModTime().After(mod) {
			mod = j.ModTime()
		}
		res.Databases = append(res.Databases, impactDatabase{Path: base, Bytes: main.Size + j.Size, Modified: mod})
	}
	sort.Slice(res.Databases, func(a, b int) bool {
		x, y := res.Databases[a], res.Databases[b]
		if !x.Modified.Equal(y.Modified) {
			return x.Modified.After(y.Modified)
		}
		return x.Path < y.Path
	})
	if len(res.Databases) > impactMaxDatabases {
		res.Databases = res.Databases[:impactMaxDatabases]
	}
	return res, nil
}

// One count at a time: it reads every entry of the folder.
var impactMut sync.Mutex

func (s *service) postDBIgnoresImpact(w http.ResponseWriter, r *http.Request) {
	folder := r.URL.Query().Get("folder")
	if _, ok := s.cfg.Folder(folder); !ok {
		http.Error(w, "no such folder", http.StatusNotFound)
		return
	}
	var req struct {
		Groups []impactGroup `json:"groups"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, impactMaxBody)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	impactMut.Lock()
	defer impactMut.Unlock()
	if r.Context().Err() != nil {
		return // the caller left while waiting
	}
	it, errFn := s.model.AllGlobalFiles(folder)
	res, err := computeImpact(r.Context(), req.Groups, it)
	if errors.Is(err, context.Canceled) {
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := errFn(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sendJSON(w, res)
}
