package main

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
		{"", ignBlank, false, false, false, ""},
		{"   ", ignBlank, false, false, false, ""},
		{"// a comment", ignComment, false, false, false, ""},
		{"#include more.stignore", ignInclude, false, false, false, ""},
		{"#escape=\\", ignEscape, false, false, false, ""},
		{"# not a comment", ignPattern, false, false, false, "# not a comment"},
		{"*.tmp", ignPattern, false, false, false, "*.tmp"},
		{"!keep.txt", ignPattern, true, false, false, "keep.txt"},
		{"(?d)(?i)desktop.ini", ignPattern, false, true, true, "desktop.ini"},
		{"(?i)!(?d)x", ignPattern, true, true, true, "x"},
		{"!!x", ignPattern, true, false, false, "!x"}, // each prefix once
		{"  /build  ", ignPattern, false, false, false, "/build"},
	}
	for _, c := range cases {
		l := parseIgnoreLine(c.in)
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
	got := ignoreLinesText(parseIgnoreLines(in))
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("round trip changed the file:\n got %q\nwant %q", got, in)
	}
	// Toggling a flag back and forth leaves the line as it was written.
	l := parseIgnoreLine("(?i)!(?d)Keep.me")
	if l.withFlags(true, true, true).Raw != "(?i)!(?d)Keep.me" {
		t.Error("unchanged flags rewrote the line")
	}
	if got := l.withFlags(false, true, true).Raw; got != "(?d)(?i)Keep.me" {
		t.Errorf("exception off: %q", got)
	}
	if got := l.withFlags(false, true, true).withFlags(true, true, true).Raw; got != "(?d)(?i)!Keep.me" {
		t.Errorf("exception back on: %q", got)
	}
	if ignoreLinesText(parseIgnoreLines([]string{"", " "})) != nil {
		t.Error("only blank lines should be an empty file")
	}
}

func TestSplitIgnoreText(t *testing.T) {
	got := splitIgnoreText("a\r\n b \r\n\r\nc\n\n")
	want := []string{"a", "b", "", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	if splitIgnoreText(" \n \n") != nil {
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
	if got := describeIgnoreLine(parseIgnoreLine("!(?i)Keep.txt")); got != "Exception, keep syncing: anything named “Keep.txt”, anywhere" {
		t.Errorf("exception: %q", got)
	}
	if got := describeIgnoreLine(parseIgnoreLine("#include x.txt")); !strings.Contains(got, "“x.txt”") {
		t.Errorf("include: %q", got)
	}
	if n := ignoreLineNotes(parseIgnoreLine("# todo")); len(n) != 1 || !strings.Contains(n[0], "//") {
		t.Errorf("# line should warn that it is a pattern: %q", n)
	}
}

func TestLineProblem(t *testing.T) {
	good := []string{"*.tmp", "/a/[bc]", "{x,y}", "(?d)a", "a|*b"}
	for _, s := range good {
		if p := lineProblem(parseIgnoreLine(s), '|'); p != "" {
			t.Errorf("%q: unexpected problem %q", s, p)
		}
	}
	bad := []string{"(?d)", "!", "a[b"}
	for _, s := range bad {
		if p := lineProblem(parseIgnoreLine(s), '|'); p == "" {
			t.Errorf("%q: expected a problem", s)
		}
	}
}

func TestMatchIgnore(t *testing.T) {
	ls := parseIgnoreLines([]string{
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
		line, ign := matchIgnore(ls, c.path)
		if line != c.line || ign != c.ignored {
			t.Errorf("matchIgnore(%q) = %d,%v want %d,%v", c.path, line, ign, c.line, c.ignored)
		}
	}
}

func TestPresetsApply(t *testing.T) {
	ls := parseIgnoreLines([]string{"// mine", "(?i)!desktop.ini", "*.tmp"})
	var lines []string
	for _, l := range ignorePresets[0].Lines {
		lines = append(lines, l.Line)
	}
	out, n := addIgnoreLines(ls, lines)
	// "(?d)(?i)desktop.ini" is new (the existing one is an exception); the
	// existing "*.tmp" is not "(?i)*.tmp", so that one is added too.
	if n != len(lines) {
		t.Errorf("added %d, want %d", n, len(lines))
	}
	if !reflect.DeepEqual(ignoreLinesText(out[:3]), []string{"// mine", "(?i)!desktop.ini", "*.tmp"}) {
		t.Error("existing lines changed or moved")
	}
	// Applying again adds nothing.
	out2, n2 := addIgnoreLines(out, lines)
	if n2 != 0 || len(out2) != len(out) {
		t.Errorf("second apply added %d", n2)
	}
	// Prefix order does not make a line different.
	_, n3 := addIgnoreLines(parseIgnoreLines([]string{"(?i)(?d)Desktop.INI"}), []string{"(?d)(?i)desktop.ini"})
	if n3 != 0 {
		t.Error("same pattern with other prefix order was added again")
	}
	// Every preset line is a valid pattern.
	for _, p := range ignorePresets {
		for _, l := range p.Lines {
			if pr := lineProblem(parseIgnoreLine(l.Line), '|'); pr != "" {
				t.Errorf("preset %q line %q: %s", p.Name, l.Line, pr)
			}
		}
	}
}

func TestPatternForPick(t *testing.T) {
	cases := []struct {
		rel    string
		choice pickChoice
		want   string
	}{
		{`photos\raw\IMG_1.CR2`, pickExact, "/photos/raw/IMG_1.CR2"},
		{`photos\raw\IMG_1.CR2`, pickName, "IMG_1.CR2"},
		{`photos\raw\IMG_1.CR2`, pickExt, "*.CR2"},
		{`tools\Makefile`, pickExt, "Makefile"},
		{`a\weird[1].txt`, pickExact, "/a/weird|[1|].txt"},
		{`!important`, pickName, "|!important"},
		{`dir\sub`, pickExact, "/dir/sub"},
	}
	for _, c := range cases {
		got := patternForPick(c.rel, c.choice, '|')
		if got != c.want {
			t.Errorf("patternForPick(%q,%d) = %q want %q", c.rel, c.choice, got, c.want)
		}
	}
	// The exact pattern matches exactly that path.
	ls := parseIgnoreLines([]string{patternForPick(`a\weird[1].txt`, pickExact, '|')})
	if _, ign := matchIgnore(ls, "a/weird[1].txt"); !ign {
		t.Error("escaped pattern does not match its own path")
	}
	ls = parseIgnoreLines([]string{patternForPick(`!important`, pickName, '|')})
	if l := ls[0]; l.Exclude {
		t.Error("a name starting with ! became an exception")
	}
	if _, ign := matchIgnore(ls, "x/!important"); !ign {
		t.Error("escaped ! name does not match")
	}
}

func TestListProblemsEscape(t *testing.T) {
	ok := parseIgnoreLines([]string{"// c", "#escape=|", "*.tmp"})
	if p := listProblems(ok); len(p) != 0 {
		t.Fatalf("unexpected %v", p)
	}
	cases := [][]string{
		{"*.tmp", "#escape=|"},     // after a pattern
		{"#escape=|", "#escape=x"}, // twice
		{"#escape=ab"},             // more than one character
		{"#escapeX=|"},             // malformed
	}
	for _, c := range cases {
		if p := listProblems(parseIgnoreLines(c)); len(p) == 0 {
			t.Errorf("%q: expected a problem", c)
		}
	}
	if escapeCharOf(parseIgnoreLines([]string{"#escapeX=+"})) != '|' {
		t.Error("malformed #escape changed the escape character")
	}
}

func TestFlagsEditable(t *testing.T) {
	if parseIgnoreLine("!!foo").flagsEditable() || parseIgnoreLine("(?i)!(?i)x").flagsEditable() {
		t.Error("a pattern starting with a prefix token must not be toggled")
	}
	if !parseIgnoreLine("(?d)*.tmp").flagsEditable() {
		t.Error("ordinary pattern should be toggleable")
	}
}

func TestEscapeAfterIncludeIsFine(t *testing.T) {
	// Syncthing counts only the file's own patterns before #escape.
	if p := listProblems(parseIgnoreLines([]string{"#include common.txt", "#escape=^", "*.tmp"})); len(p) != 0 {
		t.Fatalf("unexpected %v", p)
	}
}

func TestShadowedOnlyWhenReallyDead(t *testing.T) {
	// "/foo" decides only the top-level foo; "!foo" still applies to sub/foo.
	if j := shadowedBy(parseIgnoreLines([]string{"/foo", "x", "!foo"}), 2); j != -1 {
		t.Errorf("unrooted exception under a rooted line reported dead (%d)", j)
	}
	if j := shadowedBy(parseIgnoreLines([]string{"foo", "!foo"}), 1); j != 0 {
		t.Errorf("exception under the same unrooted line: got %d, want 0", j)
	}
}
