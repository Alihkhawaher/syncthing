// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package model

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/syncthing/syncthing/internal/db"
	"github.com/syncthing/syncthing/lib/protocol"
)

// Finding conflict copies by name means reading every name the folder's
// database has ever held (2.3 million on a 300k-file folder, ~2 s), because
// names are never removed. So the list is built once and then kept current
// from the local sequence: each later call reads only the entries changed
// since the previous one.

type conflictCache struct {
	mu    sync.Mutex
	valid bool
	seq   int64 // highest local sequence already applied
	files map[string]db.FileMetadata
}

var (
	conflictCachesMut sync.Mutex
	conflictCaches    = map[string]*conflictCache{}
)

func (m *model) conflictCacheFor(folder string) *conflictCache {
	key := fmt.Sprintf("%p/%s", m, folder)
	conflictCachesMut.Lock()
	defer conflictCachesMut.Unlock()
	c := conflictCaches[key]
	if c == nil {
		c = &conflictCache{}
		conflictCaches[key] = c
	}
	return c
}

func isConflictName(name string) bool {
	return strings.Contains(filepath.Base(filepath.FromSlash(name)), ".sync-conflict-")
}

func (m *model) ConflictFiles(folder string) ([]db.FileMetadata, error) {
	c := m.conflictCacheFor(folder)
	c.mu.Lock()
	defer c.mu.Unlock()

	// A folder whose local index went backwards (reset, or removed and
	// added again) is rebuilt right away rather than served stale once.
	if c.valid {
		if cur, err := m.sdb.GetDeviceSequence(folder, protocol.LocalDeviceID); err == nil && cur < c.seq {
			c.valid = false
		}
	}
	if !c.valid {
		// Take the position before the full read: anything that changes
		// meanwhile is applied again below, which is harmless.
		start, err := m.sdb.GetDeviceSequence(folder, protocol.LocalDeviceID)
		if err != nil {
			return nil, err
		}
		files := map[string]db.FileMetadata{}
		it, errFn := m.sdb.AllLocalConflictFiles(folder)
		for fm := range it {
			files[fm.Name] = fm
		}
		if err := errFn(); err != nil {
			return nil, err
		}
		c.files, c.seq, c.valid = files, start, true
	}

	// Catch up with everything changed since.
	cur, err := m.sdb.GetDeviceSequence(folder, protocol.LocalDeviceID)
	if err != nil {
		return nil, err
	}
	if cur < c.seq {
		// Reset between the two reads above: start over next time.
		c.valid = false
		return m.conflictFilesUnlocked(c), nil
	}
	if cur > c.seq {
		it, errFn := m.sdb.AllLocalFilesBySequence(folder, protocol.LocalDeviceID, c.seq+1, 0)
		for fi := range it {
			c.seq = max(c.seq, fi.Sequence)
			if !isConflictName(fi.Name) {
				continue
			}
			// FileInfos come back with native separators; the index (and
			// the full read above) uses "/".
			name := filepath.ToSlash(fi.Name)
			if fi.IsDeleted() || fi.IsInvalid() {
				delete(c.files, name)
				continue
			}
			c.files[name] = db.FileMetadata{
				Name: name, Sequence: fi.Sequence, ModNanos: fi.ModTime().UnixNano(),
				Size: fi.Size, LocalFlags: fi.LocalFlags, Type: fi.Type,
			}
		}
		if err := errFn(); err != nil {
			c.valid = false // rebuild next time rather than risk a stale list
			return nil, err
		}
		c.seq = max(c.seq, cur)
	}
	return m.conflictFilesUnlocked(c), nil
}

func (*model) conflictFilesUnlocked(c *conflictCache) []db.FileMetadata {
	out := make([]db.FileMetadata, 0, len(c.files))
	for _, fm := range c.files {
		out = append(out, fm)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
