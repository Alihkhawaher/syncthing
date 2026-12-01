package syncthing

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseIgnoreLine(t *testing.T) {
	cases := []struct {
		in                 string
		kind               ignoreKind
		exclude, fold, del bool
		pattern            string
	}{
		{"", IgnBlank, false, false, false, ""},
		{"   ", IgnBlank, false, false, false, ""},
		{"// a comment", IgnComment, false, false, false, ""},
		{"#include more.stignore", IgnInclude, false, false, false, ""},
		{"#escape=\\", ignEscape, false, false, false, ""},
		{"# not a comment", IgnPattern, false, false, false, "# not a comment"},
		{"*.tmp", IgnPattern, false, false, false, "*.tmp"},
		{"!keep.txt", IgnPattern, true, false, false, "keep.txt"},
		{"(?d)(?i)desktop.ini", IgnPattern, false, true, true, "desktop.ini"},
		{"(?i)!(?d)x", IgnPattern, true, true, true, "x"},
		{"!!x", IgnPattern, true, false, false, "!x"}, // each prefix once
		{"  /build  ", IgnPattern, false, false, false, "/build"},
	}
	for _, c := range cases {
		l := ParseIgnoreLine(c.in)
		if l.Kind != c.kind || l.Exclude != c.exclude || l.Fold != c.fold || l.Delete != c.del || l.Pattern != c.pattern {
			t.Errorf("parseIgnoreLine(%q) = %+v", c.in, l)
		}
		if l.Raw != strings.TrimSpace(c.in) {
			t.Errorf("Raw of %q changed to %q", c.in, l.Raw)
		}
	}
}

func TestIgnoreRoundTripKeepsEveryLine(t *testing.T) {
	in := []string{
		"#escape=|", "// Windows junk", "(?i)!(?d)Keep.me", "", "#include shared.stignore", "*.tmp", "# odd", "", "/build/**",
	}
	got := IgnoreLinesText(ParseIgnoreLines(in))
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("round trip changed the file:\n got %q\nwant %q", got, in)
	}
	// Toggling a flag back and forth leaves the line as it was written.
	l := ParseIgnoreLine("(?i)!(?d)Keep.me")
	if l.WithFlags(true, true, true).Raw != "(?i)!(?d)Keep.me" {
		t.Error("unchanged flags rewrote the line")
	}
	if got := l.WithFlags(false, true, true).Raw; got != "(?d)(?i)Keep.me" {
		t.Errorf("exception off: %q", got)
	}
	if got := l.WithFlags(false, true, true).WithFlags(true, true, true).Raw; got != "(?d)(?i)!Keep.me" {
		t.Errorf("exception back on: %q", got)
	}
	if IgnoreLinesText(ParseIgnoreLines([]string{"", " "})) != nil {
		t.Error("only blank lines should be an empty file")
	}
}

func TestSplitIgnoreText(t *testing.T) {
	got := SplitIgnoreText("a\r\n b \r\n\r\nc\n\n")
	want := []string{"a", "b", "", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	if SplitIgnoreText(" \n \n") != nil {
		t.Error("blank text should be no lines")
	}
}

func TestDescribePattern(t *testing.T) {
	cases := map[string]string{
		"desktop.ini":       "Anything named “desktop.ini”, anywhere",
		"node_modules":      "Anything named “node_modules”, anywhere",
		"*.tmp":             "Anything ending in “.tmp”, anywhere",
		"~$*":               "Anything starting with “~$”, anywhere",
		"*cache*":           "Anything with “cache” in its name, anywhere",
		"/build":            "“build” at the top of this folder",
		"/build/**":         "Everything under “/build”",
		"/build/":           "Everything under “/build”",
		"build/":            "Everything inside folders named “build”, anywhere",
		"*":                 "Everything",
		"**":                "Everything",
		"/*":                "Everything",
		"/**/logs":          "Anything named “logs” in any subfolder (not at the top)",
		"/a/weird|[1|].txt": "Only “/a/weird[1].txt”",
		"x|*y":              "Anything named “x*y”, anywhere",
		"docs/*.pdf":        "Anything ending in “.pdf” in a “docs” folder, anywhere",
		"/docs/*.pdf":       "Anything ending in “.pdf” in “/docs”",
		"/a/b.txt":          "Only “/a/b.txt”",
		"a/b":               "“a/b”, anywhere",
		`\docs\old`:         "Only “/docs/old”",
		"**/logs":           "Anything named “logs”, anywhere",
		"*.[ch]":            "Names like “*.[ch]”, anywhere",
	}
	for in, want := range cases {
		if got := describePattern(in); got != want {
			t.Errorf("describePattern(%q)\n got %q\nwant %q", in, got, want)
		}
	}
	if got := DescribeIgnoreLine(ParseIgnoreLine("!(?i)Keep.txt")); got != "Exception, keep syncing: anything named “Keep.txt”, anywhere" {
		t.Errorf("exception: %q", got)
	}
	if got := DescribeIgnoreLine(ParseIgnoreLine("#include x.txt")); !strings.Contains(got, "“x.txt”") {
		t.Errorf("include: %q", got)
	}
	if n := IgnoreLineNotes(ParseIgnoreLine("# todo")); len(n) != 1 || !strings.Contains(n[0], "//") {
		t.Errorf("# line should warn that it is a pattern: %q", n)
	}
}

func TestLineProblem(t *testing.T) {
	good := []string{"*.tmp", "/a/[bc]", "{x,y}", "(?d)a", "a|*b"}
	for _, s := range good {
		if p := LineProblem(ParseIgnoreLine(s), '|'); p != "" {
			t.Errorf("%q: unexpected problem %q", s, p)
		}
	}
	bad := []string{"(?d)", "!", "a[b"}
	for _, s := range bad {
		if p := LineProblem(ParseIgnoreLine(s), '|'); p == "" {
			t.Errorf("%q: expected a problem", s)
		}
	}
}

func TestMatchIgnore(t *testing.T) {
	ls := ParseIgnoreLines([]string{
		"// keep this one",
		"!/docs/keep.tmp",
		"*.tmp",
		"(?i)thumbs.db",
		"/build",
		"node_modules/",
		"#include other.txt",
	})
	cases := []struct {
		path    string
		line    int
		ignored bool
	}{
		{"docs/keep.tmp", 1, false},
		{"docs/other.tmp", 2, true},
		{`deep\in\x.tmp`, 2, true},
		{"Photos/THUMBS.DB", 3, true},
		{"build", 4, true},
		{"build/out/app.exe", 4, true},
		{"src/build/x", -1, false},
		{"web/node_modules/react/index.js", 5, true},
		{"node_modules", -1, false}, // "x/" covers only what is inside
		{"readme.md", -1, false},
	}
	for _, c := range cases {
		line, ign := MatchIgnore(ls, c.path)
		if line != c.line || ign != c.ignored {
			t.Errorf("matchIgnore(%q) = %d,%v want %d,%v", c.path, line, ign, c.line, c.ignored)
		}
	}
}

func TestPresetsApply(t *testing.T) {
	ls := ParseIgnoreLines([]string{"// mine", "(?i)!desktop.ini", "*.tmp"})
	var lines []string
	for _, l := range IgnorePresets[0].Lines {
		lines = append(lines, l.Line)
	}
	out, n := AddIgnoreLines(ls, lines)
	// "(?d)(?i)desktop.ini" is new (the existing one is an exception); the
	// existing "*.tmp" is not "(?i)*.tmp", so that one is added too.
	if n != len(lines) {
		t.Errorf("added %d, want %d", n, len(lines))
	}
	if !reflect.DeepEqual(IgnoreLinesText(out[:3]), []string{"// mine", "(?i)!desktop.ini", "*.tmp"}) {
		t.Error("existing lines changed or moved")
	}
	// Applying again adds nothing.
	out2, n2 := AddIgnoreLines(out, lines)
	if n2 != 0 || len(out2) != len(out) {
		t.Errorf("second apply added %d", n2)
	}
	// Prefix order does not make a line different.
	_, n3 := AddIgnoreLines(ParseIgnoreLines([]string{"(?i)(?d)Desktop.INI"}), []string{"(?d)(?i)desktop.ini"})
	if n3 != 0 {
		t.Error("same pattern with other prefix order was added again")
	}
	// Every preset line is a valid pattern.
	for _, p := range IgnorePresets {
		for _, l := range p.Lines {
			if pr := LineProblem(ParseIgnoreLine(l.Line), '|'); pr != "" {
				t.Errorf("preset %q line %q: %s", p.Name, l.Line, pr)
			}
		}
	}
}

func TestPatternForPick(t *testing.T) {
	cases := []struct {
		rel    string
		choice PickChoice
		want   string
	}{
		{`photos\raw\IMG_1.CR2`, PickExact, "/photos/raw/IMG_1.CR2"},
		{`photos\raw\IMG_1.CR2`, PickName, "IMG_1.CR2"},
		{`photos\raw\IMG_1.CR2`, PickExt, "*.CR2"},
		{`tools\Makefile`, PickExt, "Makefile"},
		{`a\weird[1].txt`, PickExact, "/a/weird|[1|].txt"},
		{`!important`, PickName, "|!important"},
		{`dir\sub`, PickExact, "/dir/sub"},
	}
	for _, c := range cases {
		got := PatternForPick(c.rel, c.choice, '|')
		if got != c.want {
			t.Errorf("patternForPick(%q,%d) = %q want %q", c.rel, c.choice, got, c.want)
		}
	}
	// The exact pattern matches exactly that path.
	ls := ParseIgnoreLines([]string{PatternForPick(`a\weird[1].txt`, PickExact, '|')})
	if _, ign := MatchIgnore(ls, "a/weird[1].txt"); !ign {
		t.Error("escaped pattern does not match its own path")
	}
	ls = ParseIgnoreLines([]string{PatternForPick(`!important`, PickName, '|')})
	if l := ls[0]; l.Exclude {
		t.Error("a name starting with ! became an exception")
	}
	if _, ign := MatchIgnore(ls, "x/!important"); !ign {
		t.Error("escaped ! name does not match")
	}
}

func TestListProblemsEscape(t *testing.T) {
	ok := ParseIgnoreLines([]string{"// c", "#escape=|", "*.tmp"})
	if p := ListProblems(ok); len(p) != 0 {
		t.Fatalf("unexpected %v", p)
	}
	cases := [][]string{
		{"*.tmp", "#escape=|"},     // after a pattern
		{"#escape=|", "#escape=x"}, // twice
		{"#escape=ab"},             // more than one character
		{"#escapeX=|"},             // malformed
	}
	for _, c := range cases {
		if p := ListProblems(ParseIgnoreLines(c)); len(p) == 0 {
			t.Errorf("%q: expected a problem", c)
		}
	}
	if EscapeCharOf(ParseIgnoreLines([]string{"#escapeX=+"})) != '|' {
		t.Error("malformed #escape changed the escape character")
	}
}

func TestFlagsEditable(t *testing.T) {
	if ParseIgnoreLine("!!foo").FlagsEditable() || ParseIgnoreLine("(?i)!(?i)x").FlagsEditable() {
		t.Error("a pattern starting with a prefix token must not be toggled")
	}
	if !ParseIgnoreLine("(?d)*.tmp").FlagsEditable() {
		t.Error("ordinary pattern should be toggleable")
	}
}

func TestEscapeAfterIncludeIsFine(t *testing.T) {
	// Syncthing counts only the file's own patterns before #escape.
	if p := ListProblems(ParseIgnoreLines([]string{"#include common.txt", "#escape=^", "*.tmp"})); len(p) != 0 {
		t.Fatalf("unexpected %v", p)
	}
}

func TestShadowedOnlyWhenReallyDead(t *testing.T) {
	// "/foo" decides only the top-level foo; "!foo" still applies to sub/foo.
	if j := ShadowedBy(ParseIgnoreLines([]string{"/foo", "x", "!foo"}), 2); j != -1 {
		t.Errorf("unrooted exception under a rooted line reported dead (%d)", j)
	}
	if j := ShadowedBy(ParseIgnoreLines([]string{"foo", "!foo"}), 1); j != 0 {
		t.Errorf("exception under the same unrooted line: got %d, want 0", j)
	}
}
