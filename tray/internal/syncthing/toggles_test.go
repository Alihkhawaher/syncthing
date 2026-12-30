package syncthing

import (
	"slices"
	"strings"
	"testing"
)

func toggleByID(t *testing.T, id string) IgnoreToggle {
	t.Helper()
	for _, x := range IgnoreToggles {
		if x.ID == id {
			return x
		}
	}
	t.Fatalf("no toggle %q", id)
	return IgnoreToggle{}
}

func defaultLines(x IgnoreToggle) []string {
	var out []string
	for _, l := range x.Lines {
		if !l.Off {
			out = append(out, l.Line)
		}
	}
	return out
}

func TestTogglesAreValidAndSafe(t *testing.T) {
	seen := map[string]bool{}
	for _, x := range IgnoreToggles {
		if seen[x.ID] || x.ID == DatabasesToggle || strings.ContainsAny(x.ID, " ]") {
			t.Errorf("bad id %q", x.ID)
		}
		seen[x.ID] = true
		for _, l := range x.Lines {
			p := ParseIgnoreLine(l.Line)
			if p.Kind != IgnPattern || p.Exclude || LineProblem(p, '|') != "" {
				t.Errorf("%s: bad line %q", x.ID, l.Line)
			}
			if !x.Recommended && p.Delete {
				t.Errorf("%s: %q may delete, but isn't something that is rebuilt by itself", x.ID, l.Line)
			}
		}
		if !x.Recommended && x.Caution == "" {
			t.Errorf("%s: needs a caution", x.ID)
		}
	}
	// Git: what must keep syncing.
	var ls []IgnoreLine
	for _, l := range toggleByID(t, "git-temp").Lines {
		ls = append(ls, ParseIgnoreLine(l.Line))
	}
	for _, p := range []string{".git/index", ".git/HEAD", "p/.git/refs/heads/main", "p/.git/objects/ab/cd", "p/.git/config", "yarn.lock", "p/Cargo.lock", "p/logs/x"} {
		if _, ign := MatchIgnore(ls, p); ign {
			t.Errorf("%s would stop syncing", p)
		}
	}
	for _, p := range []string{".git/index.lock", "p/.git/refs/heads/main.lock", "p/.git/logs/HEAD", "p/.git/AUTO_MERGE"} {
		if _, ign := MatchIgnore(ls, p); !ign {
			t.Errorf("%s still syncs", p)
		}
	}
}

func TestSharedFileRoundTrip(t *testing.T) {
	var s SharedIgnores
	if got := s.Build(); strings.Count(got, "\n") != 2 {
		t.Errorf("empty file: %q", got)
	}
	junk := toggleByID(t, "junk")
	s.Set("junk", junk.Name, defaultLines(junk))
	s.Set("build", "Build output", []string{"build"})
	s.SetDatabase(`Tools\app [x]\mail.db`, true)
	r := ParseSharedIgnores(s.Build())
	if r.Build() != s.Build() {
		t.Errorf("read back:\n%s\nwant\n%s", r.Build(), s.Build())
	}
	if !r.Has("junk", "(?i)(?d)THUMBS.DB") || r.Has("junk", "build") || !r.Has("build", "build") {
		t.Error("lines are not where they belong")
	}
	if got := r.Databases(); !slices.Equal(got, []string{"Tools/app [x]/mail.db"}) {
		t.Errorf("databases %q", got)
	}
	if p := r.Problem(); p != "" {
		t.Error(p)
	}
	r.SetDatabase("Tools/app [x]/mail.db", false)
	r.Set("junk", junk.Name, nil)
	r.SetLine("build", "Build output", "build", false)
	if len(r.Names()) != 0 || r.Build() != (SharedIgnores{}).Build() {
		t.Errorf("not empty: %q", r.Build())
	}
}

func TestSharedFileKeepsWhatItDoesNotKnow(t *testing.T) {
	text := "\ufeff// mine\r\n/secret\r\n\r\n// [future] Something new\r\nnew-thing\r\n// a note\r\n// [build] Build output\r\nbuild\r\nmy-own-build\r\n// [build] Build output\r\ntarget\r\n"
	s := ParseSharedIgnores(text)
	s.SetLine("build", "Build output", "obj", true)
	out := s.Build()
	for _, want := range []string{"// mine\n", "/secret\n", "// [future] Something new\nnew-thing\n// a note\n", "build\nmy-own-build\ntarget\nobj\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("lost %q in\n%s", want, out)
		}
	}
	if strings.Count(out, "[build]") != 1 {
		t.Errorf("two sections for one toggle:\n%s", out)
	}
}

func TestIncludeAndExpand(t *testing.T) {
	own := ParseIgnoreLines([]string{"// mine", "!/keep/build", "*.log"})
	if UsesShared(own) {
		t.Fatal("uses it already")
	}
	with := WithShared(own)
	if !UsesShared(with) || len(WithShared(with)) != len(with) || with[len(with)-1].Raw != "#include .stignore-shared" {
		t.Fatalf("%q", IgnoreLinesText(with))
	}
	if !slices.Equal(IgnoreLinesText(with)[:3], []string{"// mine", "!/keep/build", "*.log"}) {
		t.Error("the user's own lines changed")
	}
	var s SharedIgnores
	s.Set("build", "Build output", []string{"build"})
	all, from := ExpandShared(with, s)
	for p, want := range map[string]struct {
		ign  bool
		from int
	}{"x/build/a": {true, -1}, "keep/build/a": {false, 1}, "a.log": {true, 2}} {
		i, ign := MatchIgnore(all, p)
		if ign != want.ign || i < 0 || from[i] != want.from {
			t.Errorf("%s: line %d, ignored %v", p, i, ign)
		}
	}
	if i, _ := MatchIgnore(all, "x/build/a"); s.ToggleOf(all[i].Raw) != "Build output" {
		t.Error("wrong toggle named")
	}
}

func TestCover(t *testing.T) {
	none := func(string) bool { return false }
	all := func(string) bool { return true }
	own := ParseIgnoreLines([]string{
		"(?d)/**/.git/*.lock", "(?d)/**/.git/**/*.lock", "(?d)/**/.git/logs", "(?d)node_modules", "(?d)~$*",
		"/Tools/app/build", "!/keep/venv", "venv", "(?i)thumbs.db", "!.mypy_cache", ".mypy_cache", "/data/live.db*",
	})
	c := NewIgnoreCover(own, none)
	for line, want := range map[string]bool{
		"(?d).git/*.lock": true, "(?d).git/**/*.lock": true, "(?d).git/logs": true, "(?d).git/AUTO_MERGE": false,
		"(?d)node_modules": true, "(?d)~$*": true, "build": false, "venv": true,
		"(?d)(?i)Thumbs.db": true, "(?d).mypy_cache": false, "(?d)(?i)*.tmp": false,
		"/data/live.db": true, "/data/live.db-wal": true, "/data/other.db": false,
	} {
		if got := c.Covers(line); got != want {
			t.Errorf("%q: covered %v, want %v", line, got, want)
		}
	}
	// The folder is itself a Git repository: a rule for subfolders isn't enough.
	if NewIgnoreCover(own, all).Covers("(?d).git/logs") {
		t.Error("the repository at the top was missed")
	}
}

func TestImpactOf(t *testing.T) {
	b := toggleByID(t, "build")
	im := IgnoreImpact{Groups: []ImpactGroupCount{{ID: "build", ImpactCount: ImpactCount{100, 1000},
		Lines: []ImpactCount{{1, 10}, {2, 20}, {3, 30}, {40, 400}, {50, 500}}}}}
	if c, ok := im.Of(b); !ok || c != (ImpactCount{6, 60}) {
		t.Errorf("%+v %v: lines that are off by default must not count", c, ok)
	}
	if _, ok := im.Of(toggleByID(t, "junk")); ok {
		t.Error("a count that was not made")
	}
	n := 0
	for _, g := range ToggleGroups() {
		n += len(g.Lines)
	}
	if n > 64 {
		t.Errorf("%d lines: Syncthing counts at most 64 at a time", n)
	}
}
