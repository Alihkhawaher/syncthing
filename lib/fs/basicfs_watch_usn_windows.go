// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at http://mozilla.org/MPL/2.0/.

//go:build windows

package fs

import (
	"context"
	"log/slog"
	"time"

	"github.com/syncthing/syncthing/internal/slogutil"
)

// usnPollInterval is how often the journal is read. A poll with no news is
// one cheap ioctl.
var usnPollInterval = time.Second

// tryUSNWatch watches the folder through the volume's change journal
// instead of ReadDirectoryChangesW. It returns ok=false (and the caller uses
// the normal watcher) when the journal is not enabled or not available.
func (f *BasicFilesystem) tryUSNWatch(ctx context.Context, name string, roots []string, ignore Matcher) (<-chan Event, <-chan error, bool) {
	if !USNEnabled() || name != "." {
		return nil, nil, false
	}
	j, err := openUSNJournal(f.root)
	if err != nil {
		slog.Info("Change journal not available; using the normal watcher", slog.String("path", f.root), slogutil.Error(err))
		return nil, nil, false
	}
	id, _, next, err := j.query()
	if err != nil {
		j.close()
		slog.Info("Change journal not available; using the normal watcher", slog.String("path", f.root), slogutil.Error(err))
		return nil, nil, false
	}
	res, err := newUSNResolver(j, f, roots)
	if err != nil {
		j.close()
		slog.Info("Change journal: can't tell the folder's real location; using the normal watcher", slog.String("path", f.root), slogutil.Error(err))
		return nil, nil, false
	}
	outChan := make(chan Event)
	errChan := make(chan error)
	recordUSNProgress(f.root, id, next, time.Now())
	slog.Info("Watching through the NTFS change journal", slog.String("path", f.root))
	go f.usnWatchLoop(ctx, j, res, id, next, ignore, outChan, errChan)
	return outChan, errChan, true
}

func (f *BasicFilesystem) usnWatchLoop(ctx context.Context, j *usnJournal, res *usnResolver, id uint64, cursor int64, ignore Matcher, outChan chan<- Event, errChan chan<- error) {
	defer j.close()
	defer forgetUSNProgress(f.root)
	ticker := time.NewTicker(usnPollInterval)
	defer ticker.Stop()

	send := func(ev Event) bool {
		select {
		case outChan <- ev:
			return true
		case <-ctx.Done():
			return false
		}
	}
	fail := func(err error) {
		select {
		case errChan <- err:
		case <-ctx.Done():
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		qid, first, next, err := j.query()
		if err != nil {
			fail(err)
			return
		}
		if qid != id || cursor < first {
			// Journal recreated or our position overwritten: changes were
			// lost, so scan everything, as on a watcher overflow.
			slog.Info("Change journal lost our position; scanning the whole folder", slog.String("path", f.root))
			id, cursor = qid, next
			clear(res.parents)
			clear(res.files)
			if !send(Event{Name: ".", Type: NonRemove}) {
				return
			}
			now := time.Now()
			recordUSNProgress(f.root, id, cursor, now)
			markUSNDelivery(f.root, now)
			continue
		}
		if cursor >= next {
			recordUSNProgress(f.root, id, cursor, time.Now())
			continue
		}
		batch := map[string]EventType{}
		for cursor < next {
			recs, n, err := j.read(cursor, id)
			if err != nil {
				fail(err)
				return
			}
			for _, rec := range recs {
				rel, typ, ok := res.resolve(rec, ignore)
				if !ok {
					continue
				}
				// A non-remove wins over a remove for the same path: the
				// item exists now.
				if old, seen := batch[rel]; !seen || old == Remove {
					batch[rel] = typ
				}
			}
			if n <= cursor {
				break
			}
			cursor = n
		}
		for rel, typ := range batch {
			if !send(Event{Name: rel, Type: typ}) {
				return
			}
			l.Debugln(f.Type(), f.URI(), "Watch (journal): Sending", rel, typ)
		}
		// Stamped after the sends: the position is "everything up to here
		// has been handed on", as of now (not as of the poll's start).
		now := time.Now()
		recordUSNProgress(f.root, id, cursor, now)
		if len(batch) > 0 {
			markUSNDelivery(f.root, now)
		}
	}
}
