package syncthing

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/gobwas/glob"
)

// The ignore list (.stignore) as the tray shows it: one row per line, each
// pattern with a plain-language description and its flags as switches.
//
// The rules follow Syncthing's lib/ignore exactly (it is the same glob
// library, with the same expansions), so what the tray says a line does is
// what Syncthing does:
//   - "//" starts a comment; "#include <file>" pulls in another file;
//     "#escape=<c>" changes the escape character. Any other line is a
//     pattern, including one that starts with "#".
//   - Prefixes, in any order, at most once each: "!" (exception: do sync
//     it), "(?i)" (ignore upper/lower case), "(?d)" (may be deleted when it
//     is all that stops a folder being removed).
//   - A pattern starting with "/" matches from the top of the folder only;
//     any other matches at any depth. "x" also covers everything inside a
//     folder named x; "x/" and "x/**" only what is inside it.
//   - Lines are checked from the top and the first match decides.
//   - On Windows "\" is a path separator, like "/", and "|" escapes.

type ignoreKind int

const (
	IgnBlank ignoreKind = iota
	IgnComment
	IgnInclude
	ignEscape
	IgnPattern
)

// IgnoreLine is one line of .stignore. Raw is kept exactly as loaded, so a
// line the user did not touch is written back unchanged.
type IgnoreLine struct {
	Raw     string
	Kind    ignoreKind
	Exclude bool   // "!": an exception, this is synced
	Fold    bool   // "(?i)"
	Delete  bool   // "(?d)"
	Pattern string // without prefixes
}

func ParseIgnoreLine(raw string) IgnoreLine {
	s := strings.TrimSpace(raw) // Syncthing trims every line too
	l := IgnoreLine{Raw: s}
	switch {
	case s == "":
		l.Kind = IgnBlank
		return l
	case strings.HasPrefix(s, "//"):
		l.Kind = IgnComment
		return l
	case strings.HasPrefix(s, "#escape"):
		l.Kind = ignEscape
		return l
	case strings.HasPrefix(s, "#include"):
		l.Kind = IgnInclude
		return l
	}
	l.Kind = IgnPattern
	var seen [3]bool
	for {
		switch {
		case strings.HasPrefix(s, "!") && !seen[0]:
			seen[0], l.Exclude, s = true, true, s[1:]
		case strings.HasPrefix(s, "(?i)") && !seen[1]:
			seen[1], l.Fold, s = true, true, s[4:]
		case strings.HasPrefix(s, "(?d)") && !seen[2]:
			seen[2], l.Delete, s = true, true, s[4:]
		default:
			l.Pattern = s
			return l
		}
	}
}

// Build returns the line as text: Raw if nothing changed, otherwise the
// prefixes in Syncthing's own order followed by the pattern.
func (l IgnoreLine) Build() string {
	if l.Kind != IgnPattern {
		return l.Raw
	}
	var b strings.Builder
	if l.Delete {
		b.WriteString("(?d)")
	}
	if l.Fold {
		b.WriteString("(?i)")
	}
	if l.Exclude {
		b.WriteString("!")
	}
	b.WriteString(l.Pattern)
	return b.String()
}

// FlagsEditable tells whether the flags can be switched without changing
// what the pattern means: a pattern that itself starts with "!" or "(?"
// (as in "!!x") would read differently once rebuilt.
func (l IgnoreLine) FlagsEditable() bool {
	return l.Kind == IgnPattern && !strings.HasPrefix(l.Pattern, "!") && !strings.HasPrefix(l.Pattern, "(?")
}

// WithFlags returns the line with new flags; Raw is rebuilt only when they
// differ.
func (l IgnoreLine) WithFlags(exclude, fold, del bool) IgnoreLine {
	if l.Exclude == exclude && l.Fold == fold && l.Delete == del {
		return l
	}
	l.Exclude, l.Fold, l.Delete = exclude, fold, del
	l.Raw = l.Build()
	return l
}

// IncludeFile is the file named by an #include line.
func (l IgnoreLine) IncludeFile() string {
	_, f, _ := strings.Cut(l.Raw, " ")
	return strings.TrimSpace(f)
}

// CommentText is the text of a // comment.
func (l IgnoreLine) CommentText() string {
	return strings.TrimSpace(strings.TrimPrefix(l.Raw, "//"))
}

func ParseIgnoreLines(lines []string) []IgnoreLine {
	out := make([]IgnoreLine, 0, len(lines))
	for _, s := range lines {
		out = append(out, ParseIgnoreLine(s))
	}
	return out
}

func IgnoreLinesText(ls []IgnoreLine) []string {
	out := make([]string, 0, len(ls))
	for _, l := range ls {
		out = append(out, l.Raw)
	}
	// A list of only blank lines is an empty file.
	for _, s := range out {
		if s != "" {
			return out
		}
	}
	return nil
}

// SplitIgnoreText splits the expert text box into lines (any line ending).
func SplitIgnoreText(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimRight(s, "\n")
	if strings.TrimSpace(s) == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

// --- validation and matching (Syncthing's rules) ---

// normalizePattern applies Syncthing's Windows handling: "\" is a path
// separator and "|" the escape character (unless #escape changed it).
func normalizePattern(p string, esc rune) string {
	if esc == '\\' {
		return p
	}
	p = strings.ReplaceAll(p, `\`, "/")
	p = strings.ReplaceAll(p, string(esc), `\`)
	p = strings.ReplaceAll(p, `\\`, `\`+string(esc))
	return p
}

type compiledIgnore struct {
	line    int // index in the list
	exclude bool
	fold    bool
	globs   []glob.Glob
}

// expandPattern is what Syncthing compiles for one pattern (parseIgnoreFile
// and parseLine): "x" covers x and everything inside it, at any depth unless
// it starts with "/".
func expandPattern(p string) []string {
	var lines []string
	switch {
	case strings.HasSuffix(p, "/**"):
		lines = []string{p}
	case strings.HasSuffix(p, "/"):
		lines = []string{p + "**"}
	default:
		lines = []string{p, p + "/**"}
	}
	var out []string
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "/"):
			out = append(out, l[1:])
		case strings.HasPrefix(l, "**/"):
			out = append(out, l)
			if rest := l[3:]; rest != "" {
				out = append(out, rest)
			}
		default:
			out = append(out, l, "**/"+l)
		}
	}
	return out
}

// compileIgnoreLine checks a pattern line the way Syncthing will; the error
// is in plain words.
func compileIgnoreLine(l IgnoreLine, esc rune) (compiledIgnore, error) {
	c := compiledIgnore{exclude: l.Exclude, fold: true} // on Windows Syncthing folds the case of every pattern
	p := normalizePattern(l.Pattern, esc)
	if p == "" {
		return c, errors.New("there is no pattern after the prefixes")
	}
	p = strings.ToLower(p)
	for _, g := range expandPattern(p) {
		gl, err := glob.Compile(g, '/')
		if err != nil {
			return c, fmt.Errorf("Syncthing can't read this pattern (%v); check brackets [ ] and braces { }", err)
		}
		c.globs = append(c.globs, gl)
	}
	return c, nil
}

// EscapeCharOf returns the escape character in force for a list.
func EscapeCharOf(ls []IgnoreLine) rune {
	for _, l := range ls {
		if l.Kind == ignEscape {
			if r, ok := parseEscapeLine(l.Raw); ok {
				return r
			}
		}
	}
	return '|'
}

// parseEscapeLine reads "#escape=<c>" exactly as Syncthing does.
func parseEscapeLine(raw string) (rune, bool) {
	before, v, ok := strings.Cut(strings.TrimSpace(strings.TrimPrefix(raw, "#escape")), "=")
	v = strings.TrimSpace(v)
	if !ok || before != "" || len([]rune(v)) != 1 {
		return 0, false
	}
	return []rune(v)[0], true
}

// ListProblems returns, per line index, what Syncthing would refuse. Some
// problems depend on the whole list: Syncthing rejects the whole file when
// an #escape line is malformed, repeated or comes after a pattern.
func ListProblems(ls []IgnoreLine) map[int]string {
	esc := EscapeCharOf(ls)
	out := map[int]string{}
	seenPattern, seenEscape := false, false
	for i, l := range ls {
		if p := LineProblem(l, esc); p != "" {
			out[i] = p
		}
		switch l.Kind {
		case IgnPattern:
			seenPattern = true
		case ignEscape:
			if _, ok := parseEscapeLine(l.Raw); !ok {
				out[i] = "write it as #escape=<one character>"
			} else if seenEscape {
				out[i] = "only one #escape line is allowed"
			} else if seenPattern {
				out[i] = "#escape must come before every pattern"
			}
			seenEscape = true
		}
	}
	return out
}

// LineProblem returns what is wrong with a line, or "".
func LineProblem(l IgnoreLine, esc rune) string {
	switch l.Kind {
	case IgnPattern:
		if _, err := compileIgnoreLine(l, esc); err != nil {
			return err.Error()
		}
	case IgnInclude:
		if l.IncludeFile() == "" {
			return "#include needs a file name"
		}
	}
	return ""
}

// MatchIgnore tells whether path (relative to the folder, / or \) is ignored
// by the list: the index of the deciding line (-1: none, so it is synced)
// and whether it is ignored. Lines that pull in other files (#include) are
// not followed.
func MatchIgnore(ls []IgnoreLine, p string) (int, bool) {
	p = strings.Trim(strings.ReplaceAll(p, `\`, "/"), "/")
	if p == "" {
		return -1, false
	}
	esc := EscapeCharOf(ls)
	lower := strings.ToLower(p)
	for i, l := range ls {
		if l.Kind != IgnPattern {
			continue
		}
		c, err := compileIgnoreLine(l, esc)
		if err != nil {
			continue
		}
		subject := p
		if c.fold {
			subject = lower
		}
		for _, g := range c.globs {
			if g.Match(subject) {
				return i, !c.exclude
			}
		}
	}
	return -1, false
}

// --- plain-language descriptions ---

const globChars = "*?[{"

// hasGlob tells whether s has a wildcard that is not escaped (with |).
func hasGlob(s string) bool {
	esc := false
	for _, r := range s {
		switch {
		case esc:
			esc = false
		case r == '|':
			esc = true
		case strings.ContainsRune(globChars, r):
			return true
		}
	}
	return false
}

// literal drops the escape characters from a pattern without wildcards.
func literal(s string) string {
	var b strings.Builder
	esc := false
	for _, r := range s {
		if r == '|' && !esc {
			esc = true
			continue
		}
		esc = false
		b.WriteRune(r)
	}
	return b.String()
}

// describeName says what a single name pattern (no "/") matches.
func describeName(n string) string {
	switch {
	case n == "*" || n == "**":
		return "everything"
	case !hasGlob(n):
		return "anything named “" + literal(n) + "”"
	case strings.HasPrefix(n, "*.") && !hasGlob(n[1:]):
		return "anything ending in “" + literal(n[1:]) + "”"
	case strings.HasPrefix(n, "*") && strings.HasSuffix(n, "*") && len(n) > 2 && !hasGlob(n[1:len(n)-1]):
		return "anything with “" + literal(n[1:len(n)-1]) + "” in its name"
	case strings.HasSuffix(n, "*") && !hasGlob(n[:len(n)-1]):
		return "anything starting with “" + literal(n[:len(n)-1]) + "”"
	case strings.HasPrefix(n, "*") && !hasGlob(n[1:]):
		return "anything ending in “" + literal(n[1:]) + "”"
	}
	return "names like “" + n + "”"
}

// describePattern turns a pattern (without prefixes) into plain words.
func describePattern(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	rooted := strings.HasPrefix(p, "/")
	body := strings.TrimPrefix(p, "/")
	anyDepth := false
	if strings.HasPrefix(body, "**/") {
		body = body[3:]
		anyDepth = true
	}
	inside := false // only what is inside, not the folder itself
	switch {
	case strings.HasSuffix(body, "/**"):
		body, inside = strings.TrimSuffix(body, "/**"), true
	case strings.HasSuffix(body, "/"):
		body, inside = strings.TrimSuffix(body, "/"), true
	}
	if body == "" || body == "**" || body == "*" {
		return "Everything"
	}
	where := ", anywhere"
	if rooted && !anyDepth {
		where = " at the top of this folder"
	}
	if rooted && anyDepth {
		where = " in any subfolder (not at the top)"
	}
	if strings.Contains(body, "/") {
		// A path: say it as a path.
		shown := body
		if rooted {
			shown = "/" + body
		}
		if inside {
			if !hasGlob(body) {
				if rooted {
					return "Everything under “" + shown + "”"
				}
				return "Everything inside “" + shown + "”, anywhere"
			}
			return "Everything inside paths like “" + shown + "”"
		}
		if !hasGlob(body) {
			if rooted {
				return "Only “" + literal(shown) + "”"
			}
			return "“" + literal(shown) + "”, anywhere"
		}
		dir, name := path.Split(body)
		if !hasGlob(dir) {
			d := strings.TrimSuffix(dir, "/")
			if rooted {
				return capitalize(describeName(name)) + " in “/" + d + "”"
			}
			return capitalize(describeName(name)) + " in a “" + d + "” folder, anywhere"
		}
		if rooted {
			return "Paths like “" + shown + "”"
		}
		return "Paths like “" + shown + "”, anywhere"
	}
	if inside {
		if !hasGlob(body) {
			if rooted && !anyDepth {
				return "Everything under “/" + body + "”"
			}
			return "Everything inside folders named “" + body + "”, anywhere"
		}
		return "Everything inside folders like “" + body + "”" + where
	}
	if rooted && !anyDepth && !hasGlob(body) {
		return "“" + literal(body) + "”" + where
	}
	return capitalize(describeName(body)) + where
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// DescribeIgnoreLine is the main text of a row.
func DescribeIgnoreLine(l IgnoreLine) string {
	switch l.Kind {
	case IgnBlank:
		return ""
	case IgnComment:
		return l.CommentText()
	case IgnInclude:
		return "Patterns from the file “" + l.IncludeFile() + "” (kept as is)"
	case ignEscape:
		return "Escape character setting (kept as is)"
	}
	d := describePattern(l.Pattern)
	if l.Exclude {
		d = "Exception, keep syncing: " + lowerFirst(d)
	}
	return d
}

// IgnoreLineNotes are the small notes under a row.
func IgnoreLineNotes(l IgnoreLine) []string {
	if l.Kind != IgnPattern {
		return nil
	}
	var notes []string
	if strings.HasPrefix(l.Pattern, "#") && !l.Exclude {
		notes = append(notes, "starts with # but is a pattern, not a comment; comments start with //")
	}
	return notes
}

func lowerFirst(s string) string {
	if s == "" || strings.HasPrefix(s, "“") {
		return s
	}
	r := []rune(s)
	return strings.ToLower(string(r[0])) + string(r[1:])
}

// --- presets ---

type ignorePresetLine struct {
	Line string
	Off  bool   // not ticked unless the user ticks it
	Note string // why it might be unwanted
}

type ignorePreset struct {
	Name, About string
	Lines       []ignorePresetLine
}

var IgnorePresets = []ignorePreset{
	{
		Name:  "Windows and Office junk",
		About: "Files Windows and Office make by themselves: folder settings, thumbnail caches, Office's “~$” lock files and temporary files.",
		Lines: []ignorePresetLine{
			{Line: "(?d)(?i)desktop.ini"},
			{Line: "(?d)(?i)Thumbs.db"},
			{Line: "(?d)(?i)ehthumbs.db"},
			{Line: "(?d)~$*"},
			{Line: "(?d)(?i)*.tmp"},
			{Line: "(?d).~lock.*#"},
		},
	},
	{
		Name:  "Developer folders",
		About: "Downloaded packages and caches that tools rebuild by themselves.",
		Lines: []ignorePresetLine{
			{Line: "(?d)node_modules"},
			{Line: "(?d).venv"},
			{Line: "venv"},
			{Line: "(?d)__pycache__"},
			{Line: "(?d).pytest_cache"},
			{Line: "(?d).mypy_cache"},
		},
	},
	{
		Name:  "Build output",
		About: "Folders compilers write their results to.",
		Lines: []ignorePresetLine{
			{Line: "build"},
			{Line: "target"},
			{Line: "obj"},
			{Line: "bin", Off: true, Note: "also matches “bin” folders with scripts or programs you may want synced"},
		},
	},
	{
		Name:  "Sync-unfriendly files",
		About: "Files that open programs change constantly and that break when copied half-way: database journals and lock files.",
		Lines: []ignorePresetLine{
			{Line: "(?d)*.db-shm"},
			{Line: "(?d)*.db-wal"},
			{Line: "(?d)*.db-journal"},
			{Line: "(?d)*.lock", Off: true, Note: "also matches yarn.lock, Cargo.lock and poetry.lock, which belong with source code"},
		},
	},
}

// SamePattern tells whether two pattern lines mean the same, ignoring the
// order of their prefixes.
func SamePattern(a, b IgnoreLine) bool {
	if a.Kind != IgnPattern || b.Kind != IgnPattern {
		return a.Raw == b.Raw
	}
	pa, pb := strings.ReplaceAll(a.Pattern, `\`, "/"), strings.ReplaceAll(b.Pattern, `\`, "/")
	if a.Fold || b.Fold {
		pa, pb = strings.ToLower(pa), strings.ToLower(pb)
	}
	return pa == pb && a.Exclude == b.Exclude && a.Fold == b.Fold
}

// HasIgnoreLine tells whether the list already has a line meaning the same.
func HasIgnoreLine(ls []IgnoreLine, l IgnoreLine) bool {
	for _, x := range ls {
		if SamePattern(x, l) {
			return true
		}
	}
	return false
}

// AddIgnoreLines appends the lines not already there (in order) and returns
// the new list and how many were added. Existing lines are never changed or
// moved.
func AddIgnoreLines(ls []IgnoreLine, add []string) ([]IgnoreLine, int) {
	out := append([]IgnoreLine(nil), ls...)
	n := 0
	for _, s := range add {
		l := ParseIgnoreLine(s)
		if l.Kind == IgnBlank || HasIgnoreLine(out, l) {
			continue
		}
		out = append(out, l)
		n++
	}
	return out, n
}

// --- patterns from a picked file or folder ---

type PickChoice int

const (
	PickExact PickChoice = iota // this one path
	PickName                    // anything with this name, anywhere
	PickExt                     // anything with this extension, anywhere
)

// PatternForPick returns the pattern for a path picked inside the folder.
// rel uses / or \ as separator; esc is the list's escape character.
func PatternForPick(rel string, choice PickChoice, esc rune) string {
	rel = strings.Trim(strings.ReplaceAll(rel, `\`, "/"), "/")
	name := path.Base(rel)
	switch choice {
	case PickName:
		return escapeGlob(name, esc)
	case PickExt:
		if ext := path.Ext(name); ext != "" && ext != name {
			return "*" + escapeGlob(ext, esc)
		}
		return escapeGlob(name, esc)
	}
	return "/" + escapeGlob(rel, esc)
}

// escapeGlob escapes glob characters in a literal name with the escape
// character, and a leading "!", "(" or "#" so the name can't be read as a
// prefix, an #include or a comment.
func escapeGlob(s string, esc rune) string {
	var b strings.Builder
	for i, r := range s {
		if strings.ContainsRune("*?[]{}", r) || r == esc || (i == 0 && strings.ContainsRune("!(#/", r)) {
			b.WriteRune(esc)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ShadowedBy tells, for an exception at index i whose pattern is a plain
// name or path, which earlier line already decides that path (so the
// exception never applies); -1 if none or if it can't tell (wildcards).
func ShadowedBy(ls []IgnoreLine, i int) int {
	l := ls[i]
	if l.Kind != IgnPattern || !l.Exclude || hasGlob(l.Pattern) {
		return -1
	}
	raw := strings.ReplaceAll(l.Pattern, `\`, "/")
	rooted := strings.HasPrefix(raw, "/")
	p := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(raw, "/"), "/**"), "/")
	if p == "" || strings.HasPrefix(p, "**/") {
		return -1
	}
	j, _ := MatchIgnore(ls[:i], literal(p))
	if j < 0 || rooted {
		return j
	}
	// An exception that matches at any depth is only dead if the deciding
	// line also matches at any depth.
	if strings.HasPrefix(strings.ReplaceAll(ls[j].Pattern, `\`, "/"), "/") {
		return -1
	}
	return j
}
