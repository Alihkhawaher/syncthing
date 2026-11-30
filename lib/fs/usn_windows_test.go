// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at http://mozilla.org/MPL/2.0/.

//go:build windows

package fs

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/syncthing/syncthing/lib/ignore/ignoreresult"
)

// These tests use a temporary folder on a real NTFS volume (the system temp
// directory, or STUSNTESTDIR) and its live change journal. They only read
// the journal; the files they touch are their own.

func usnTestDir(t *testing.T) string {
	t.Helper()
	base := os.Getenv("STUSNTESTDIR")
	if base == "" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "usntest-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	j, err := openUSNJournal(dir)
	if err != nil {
		t.Skip("no change journal:", err)
	}
	defer j.close()
	if _, _, _, err := j.query(); err != nil {
		t.Skip("no change journal:", err)
	}
	return dir
}

type matchFunc func(string) bool

func (m matchFunc) Match(name string) ignoreresult.R {
	if m(name) {
		return ignoreresult.Ignored
	}
	return ignoreresult.NotIgnored
}

func noIgnores() Matcher { return matchFunc(func(string) bool { return false }) }

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUSNChangedSince(t *testing.T) {
	dir := usnTestDir(t)
	os.MkdirAll(filepath.Join(dir, "sub", "deep"), 0o755)
	writeFile(t, filepath.Join(dir, "sub", "keep.txt"), "a")
	writeFile(t, filepath.Join(dir, "sub", "gone.txt"), "a")
	writeFile(t, filepath.Join(dir, "sub", "old.txt"), "a")
	writeFile(t, filepath.Join(dir, "sub", "skip.tmp"), "a")

	cursor, err := USNCursor(dir)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(dir, "sub", "deep", "new.txt"), "new")
	writeFile(t, filepath.Join(dir, "sub", "keep.txt"), "changed")
	os.Remove(filepath.Join(dir, "sub", "gone.txt"))
	os.Rename(filepath.Join(dir, "sub", "old.txt"), filepath.Join(dir, "sub", "renamed.txt"))
	writeFile(t, filepath.Join(dir, "sub", "skip.tmp"), "ignored change")

	ign := matchFunc(func(n string) bool { return strings.HasSuffix(n, ".tmp") })
	paths, ok, err := USNChangedSince(dir, cursor, ign)
	if err != nil || !ok {
		t.Fatalf("USNChangedSince: ok=%v err=%v", ok, err)
	}
	t.Log("changed:", paths)
	for _, want := range []string{
		filepath.Join("sub", "deep", "new.txt"),
		filepath.Join("sub", "keep.txt"),
		filepath.Join("sub", "renamed.txt"),
	} {
		if !slices.Contains(paths, want) {
			t.Errorf("missing %s", want)
		}
	}
	// The deleted and renamed-away names are unknown to an unprivileged
	// reader that never saw them; their directory must be scanned instead.
	if !slices.Contains(paths, "sub") {
		t.Errorf("missing parent directory of the deleted file")
	}
	for _, p := range paths {
		if strings.HasSuffix(p, ".tmp") {
			t.Errorf("ignored file reported: %s", p)
		}
		if p == "." {
			t.Errorf("folder root reported")
		}
	}
}

func TestUSNChangedSinceRejectsBadCursor(t *testing.T) {
	dir := usnTestDir(t)
	for _, c := range []string{"", "nonsense", "0:0", "1234:99999999999999"} {
		if _, ok, err := USNChangedSince(dir, c, noIgnores()); ok || err != nil {
			t.Errorf("cursor %q: ok=%v err=%v, want ok=false err=nil", c, ok, err)
		}
	}
}

func TestUSNChangedSinceIgnoresOtherFolders(t *testing.T) {
	dir := usnTestDir(t)
	other := usnTestDir(t)
	cursor, err := USNCursor(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(other, "elsewhere.txt"), "x")
	paths, ok, err := USNChangedSince(dir, cursor, noIgnores())
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if len(paths) != 0 {
		t.Errorf("changes outside the folder reported: %v", paths)
	}
}

func TestUSNResolverRelNeedsSeparator(t *testing.T) {
	r := &usnResolver{roots: []string{`D:\Sync`}}
	for in, want := range map[string]string{
		`D:\Sync`:          ".",
		`D:\Sync\`:         ".",
		`D:\Sync\a\b.txt`:  `a\b.txt`,
		`d:\sync\A.txt`:    `A.txt`,
		`D:\Sync2\x.txt`:   "",
		`D:\Syncthing.txt`: "",
		`D:\Other\x`:       "",
	} {
		got, ok := r.rel(in)
		if want == "" {
			if ok {
				t.Errorf("%s: got %q, want outside", in, got)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("%s: got %q %v, want %q", in, got, ok, want)
		}
	}
}

func TestUSNWatch(t *testing.T) {
	t.Setenv("STUSNJOURNAL", "1")
	old := usnPollInterval
	usnPollInterval = 100 * time.Millisecond
	defer func() { usnPollInterval = old }()

	dir := usnTestDir(t)
	os.MkdirAll(filepath.Join(dir, "a"), 0o755)
	writeFile(t, filepath.Join(dir, "a", "seen.txt"), "1")

	f := newBasicFilesystem(dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events, errs, err := f.Watch(".", noIgnores(), ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]EventType{}
	collect := func(d time.Duration) {
		deadline := time.After(d)
		for {
			select {
			case ev := <-events:
				got[ev.Name] = ev.Type
			case err := <-errs:
				t.Fatal("watch error:", err)
			case <-deadline:
				return
			}
		}
	}
	time.Sleep(300 * time.Millisecond)

	writeFile(t, filepath.Join(dir, "a", "seen.txt"), "2") // known to the watcher from here on
	writeFile(t, filepath.Join(dir, "a", "new.txt"), "x")
	collect(time.Second)
	os.Remove(filepath.Join(dir, "a", "seen.txt"))
	collect(time.Second)

	t.Log("events:", got)
	if typ, ok := got[filepath.Join("a", "new.txt")]; !ok || typ != NonRemove {
		t.Errorf("new.txt: got %v %v", typ, ok)
	}
	// seen.txt was resolved while it existed, so its removal is reported by
	// name, not as its parent directory.
	if typ, ok := got[filepath.Join("a", "seen.txt")]; !ok || typ != Remove {
		t.Errorf("seen.txt removal: got %v %v", typ, ok)
	}
	if _, ok := got["."]; ok {
		t.Errorf("unexpected full-folder event")
	}
	// Changes were just handed on: the position is not safe to store yet.
	if c, ok := USNQuietCursor(dir, time.Hour); ok {
		t.Errorf("quiet cursor %q right after a delivery", c)
	}
	// With no quiet period required it is available.
	if c, ok := USNQuietCursor(dir, 0); !ok || c == "" {
		t.Errorf("no cursor recorded")
	}
}
