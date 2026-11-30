package main

import (
	"testing"
	"time"
)

func TestShortLocation(t *testing.T) {
	for _, c := range []struct{ folder, dir, want string }{
		{`D:\Developments`, `Tools\connectors\data\gateway\`, `D:\Developments  ›  …\connectors\data\gateway`},
		{`D:\Developments`, `Tools\notify\data\`, `D:\Developments  ›  Tools\notify\data`},
		{`D:\Developments`, ``, `D:\Developments`},
		{`D:\Google Drive\Clients`, ``, `D:\…\Clients`},
		{`D:\`, `x\`, `D:\  ›  x`},
		{`Projects`, `clients\acme\`, `Projects  ›  clients\acme`},
	} {
		if got := shortLocation(c.folder, c.dir); got != c.want {
			t.Errorf("%s + %s: got %q, want %q", c.folder, c.dir, got, c.want)
		}
	}
}

func TestActivityRowsMerge(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 19, 0, 0, 0, time.UTC)
	acts := []Activity{
		{Time: t0, Folder: "F", Kind: "changed remotely", Path: `a\x.txt`},
		{Time: t0.Add(time.Second), Folder: "F", Kind: "synced", Path: `a\x.txt`},
		{Time: t0.Add(2 * time.Second), Folder: "F", Kind: "changed here", Path: `b.txt`},
		{Time: t0.Add(3 * time.Second), Folder: "F", Kind: "synced", Path: `c.txt`, Error: "pull: no such file"},
		{Time: t0.Add(10 * time.Minute), Folder: "F", Kind: "changed here", Path: `b.txt`}, // later: its own row
	}
	rows := activityRows(acts)
	if len(rows) != 4 {
		t.Fatalf("got %d rows: %+v", len(rows), rows)
	}
	if rows[0].path != `b.txt` || !rows[0].time.Equal(t0.Add(10*time.Minute)) {
		t.Errorf("newest first: %+v", rows[0])
	}
	x := rows[3]
	if x.path != `a\x.txt` || x.count != 2 || x.kind != actFromOther {
		t.Errorf("remote change + download not merged: %+v", x)
	}
	if rows[1].kind != actProblem || rows[1].err == "" {
		t.Errorf("failure: %+v", rows[1])
	}
	if s, _ := rows[1].status(); s != "Couldn't sync" {
		t.Errorf("status %q", s)
	}
}
