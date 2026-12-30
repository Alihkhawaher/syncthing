// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package api

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/syncthing/syncthing/internal/db"
	"github.com/syncthing/syncthing/lib/ignore"
	"github.com/syncthing/syncthing/lib/protocol"
)

var impactPaths = []string{
	"a.txt", "build", "build/x.o", "src/build/deep/x.o", "src/Build/x.o", "rebuild/x.o", "x.tmp", "d/X.TMP", "d.tmp/inside.txt",
	".git/index", ".git/index.lock", "p/.git/refs/heads/main.lock", "p/.git/logs/HEAD", "p/logs/HEAD", "p/.git/logs2",
	"~$doc.docx", "q/~$doc.docx", ".claude/worktrees/w/a.go", "p/.claude/worktrees/w/a.go", "p/.claude/settings.json",
	"Tools/app/data/mail.db", "Tools/app/data/mail.db-wal", "Tools/other/mail.db", "Thumbs.db", "z/thumbs.DB", "node_modules/a/b/c.js",
}

var impactLines = []string{
	"build", "(?d)(?i)*.tmp", "(?d).git/*.lock", "(?d).git/**/*.lock", "(?d).git/logs", "(?d)~$*", ".claude/worktrees",
	"/Tools/app/data/mail.db", "(?d)(?i)Thumbs.db", "(?d)node_modules", "/build", "**/x.o", "src/",
}

// The shortcuts must give exactly what the folder's own matcher gives.
func TestImpactMatchesLikeTheFolder(t *testing.T) {
	ms, err := newImpactMatchers(impactLines)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range impactLines {
		m := ignore.New(nil)
		if err := m.Parse(strings.NewReader(line), ".stignore"); err != nil {
			t.Fatal(err)
		}
		for _, p := range impactPaths {
			want := m.Match(p).IsIgnored()
			if got := ms.match(p)&(1<<i) != 0; got != want {
				t.Errorf("%q on %q: got %v, the folder's matcher says %v", line, p, got, want)
			}
		}
	}
}

func impactFile(name string, size, mod int64) db.FileMetadata {
	return db.FileMetadata{Name: name, Size: size, ModNanos: mod, Type: protocol.FileInfoTypeFile}
}

func TestComputeImpact(t *testing.T) {
	gone := impactFile("build/old.o", 1000, 1)
	gone.Deleted = true
	folder := impactFile("build", 0, 1)
	folder.Type = protocol.FileInfoTypeDirectory
	files := []db.FileMetadata{
		folder, gone,
		impactFile("build/a.o", 10, 1),
		impactFile("build/a.tmp", 5, 1), // matched by both lines of the group
		impactFile("notes.tmp", 7, 1),
		impactFile("notes.txt", 3, 1),
		impactFile("data/old.db", 100, 1),
		impactFile("data/old.db-wal", 1, 2),
		impactFile("data/live.sqlite", 200, 5),
		impactFile("data/live.sqlite-wal", 2, 9),
		impactFile("data/quiet.db", 50, 99),       // no journal: not live
		impactFile("data/orphan.db-wal", 50, 100), // no database
	}
	res, err := computeImpact(context.Background(), []impactGroup{
		{ID: "g", Lines: []string{"build", "*.tmp"}},
		{ID: "none", Lines: []string{"node_modules"}},
	}, slices.Values(files))
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 10 {
		t.Errorf("files = %d", res.Files)
	}
	g := res.Groups[0]
	if g.impactCount != (impactCount{3, 22}) || g.Lines[0] != (impactCount{2, 15}) || g.Lines[1] != (impactCount{2, 12}) {
		t.Errorf("group = %+v", g)
	}
	if res.Groups[1].Files != 0 {
		t.Errorf("none = %+v", res.Groups[1])
	}
	if len(res.Databases) != 2 || res.Databases[0].Path != "data/live.sqlite" || res.Databases[0].Bytes != 202 || res.Databases[1].Path != "data/old.db" {
		t.Errorf("databases = %+v", res.Databases)
	}
}

func TestImpactRefusesWhatIsNotAPattern(t *testing.T) {
	for _, bad := range []string{"", "// x", "#include other", "#escape=x", "!keep", "(?d)!keep", "a\nb"} {
		if _, err := newImpactMatchers([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := newImpactMatchers(make([]string, 65)); err == nil {
		t.Error("65 lines accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	many := make([]db.FileMetadata, 5000)
	if _, err := computeImpact(ctx, nil, slices.Values(many)); err == nil {
		t.Error("a cancelled count went on")
	}
}
