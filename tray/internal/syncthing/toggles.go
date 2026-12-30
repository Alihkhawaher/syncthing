package syncthing

import (
	"path"
	"slices"
	"strings"
)

// Ignore toggles: switches for what people usually don't want synced,
// instead of patterns to type.
//
// What is switched on is kept in one small file in the synced folder,
// .stignore-shared, which .stignore pulls in with an #include line at its
// end. The file syncs like any other, so every device that uses it ignores
// the same things. The user's own lines in .stignore are never changed,
// and they come first, so their exceptions win.
//
// Syncthing stops a folder whose #include file is missing. So the file is
// written before the line that names it, and is emptied, never deleted,
// when everything is switched off.

const (
	SharedIgnoreFile = ".stignore-shared"
	// SharedIgnoreTemp is written first and then renamed; Syncthing never
	// syncs names that start like this.
	SharedIgnoreTemp = "~syncthing~stignore-shared.tmp"

	DatabasesToggle = "databases"
)

var sharedIgnoreHeader = []string{
	"// Set with the toggles on the app's Ignore list page, and shared by every device that syncs this folder.",
	"// Your own lines belong in .stignore. Don't delete this file: Syncthing stops the folder without it.",
}

// IgnoreToggle is one switch. A line that is Off is offered under the
// switch, but only used when ticked.
type IgnoreToggle struct {
	ID, Name, About string
	Caution         string // shown before it is switched on
	Recommended     bool   // safe for everyone: only leftovers that are rebuilt
	Lines           []ignorePresetLine
}

// "(?d)" (may delete) is only on lines for things that are rebuilt by
// themselves; never on work, build results or databases.
var IgnoreToggles = []IgnoreToggle{
	{
		ID: "git-temp", Name: "Git temporary files", Recommended: true,
		About: "Lock files, logs and scratch files Git writes on each PC. Your branches, commits and staged changes keep syncing.",
		Lines: []ignorePresetLine{
			{Line: "(?d).git/*.lock"},
			{Line: "(?d).git/**/*.lock"},
			{Line: "(?d).git/logs"},
			{Line: "(?d).git/COMMIT_EDITMSG"},
			{Line: "(?d).git/FETCH_HEAD"},
			{Line: "(?d).git/ORIG_HEAD"},
			{Line: "(?d).git/AUTO_MERGE"},
		},
	},
	{
		ID: "packages", Name: "Packages and caches", Recommended: true,
		About: "Downloaded packages and caches that developer tools rebuild by themselves.",
		Lines: []ignorePresetLine{
			{Line: "(?d)node_modules"},
			{Line: "(?d).venv"},
			{Line: "venv"},
			{Line: "(?d)__pycache__"},
			{Line: "(?d).pytest_cache"},
			{Line: "(?d).mypy_cache"},
			{Line: "(?d).ruff_cache"},
		},
	},
	{
		ID: "junk", Name: "Windows and Office junk", Recommended: true,
		About: "Folder settings, thumbnail caches, Office lock files and temporary files.",
		Lines: []ignorePresetLine{
			{Line: "(?d)(?i)desktop.ini"},
			{Line: "(?d)(?i)Thumbs.db"},
			{Line: "(?d)(?i)ehthumbs.db"},
			{Line: "(?d)~$*"},
			{Line: "(?d).~lock.*#"},
			{Line: "(?d)(?i)*.tmp"},
		},
	},
	{
		ID: "worktrees", Name: "Claude worktrees",
		About:   "Extra copies of a project that Claude Code sessions work in. Git can't use them on another PC anyway.",
		Caution: "Work in them that isn't committed yet will only be on the PC where it was made.",
		Lines: []ignorePresetLine{
			{Line: ".claude/worktrees"},
			{Line: ".git/worktrees"},
		},
	},
	{
		ID: "build", Name: "Build output",
		About:   "Folders compilers write their results to.",
		Caution: "Every folder with one of these names is skipped, also one you keep your own files in.",
		Lines: []ignorePresetLine{
			{Line: "build"},
			{Line: "target"},
			{Line: "obj"},
			{Line: "dist", Off: true, Note: "some projects keep finished files here"},
			{Line: "bin", Off: true, Note: "often holds scripts or programs you want synced"},
		},
	},
}

// --- the shared file ---

type sharedSection struct {
	ID    string
	Name  string
	Lines []string
}

// SharedIgnores is the content of .stignore-shared.
type SharedIgnores struct {
	Exists   bool
	Text     string // as read, to notice a change made meanwhile
	other    []string
	sections []sharedSection
}

func parseSectionLine(s string) (id, name string, ok bool) {
	rest, ok := strings.CutPrefix(s, "// [")
	if !ok {
		return "", "", false
	}
	id, name, ok = strings.Cut(rest, "]")
	if !ok || id == "" || strings.ContainsAny(id, " \t") {
		return "", "", false
	}
	return id, strings.TrimSpace(name), true
}

// ParseSharedIgnores reads the file. Lines and sections it doesn't know
// (from a newer version, or added by hand) are kept.
func ParseSharedIgnores(text string) SharedIgnores {
	s := SharedIgnores{Exists: true, Text: text}
	cur := -1
	for _, l := range SplitIgnoreText(strings.TrimPrefix(text, "\ufeff")) {
		if id, name, ok := parseSectionLine(l); ok {
			s.sections = append(s.sections, sharedSection{ID: id, Name: name})
			cur = len(s.sections) - 1
			continue
		}
		switch {
		case l == "" || slices.Contains(sharedIgnoreHeader, l):
		case cur < 0:
			s.other = append(s.other, l)
		default:
			s.sections[cur].Lines = append(s.sections[cur].Lines, l)
		}
	}
	return s
}

// Build is the file's text. Everything off still gives a file.
func (s SharedIgnores) Build() string {
	var b strings.Builder
	for _, l := range sharedIgnoreHeader {
		b.WriteString(l + "\n")
	}
	for _, l := range s.other {
		b.WriteString(l + "\n")
	}
	for _, x := range s.sections {
		if len(x.Lines) == 0 {
			continue
		}
		b.WriteString("\n// [" + x.ID + "] " + x.Name + "\n")
		for _, l := range x.Lines {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

func (s SharedIgnores) Clone() SharedIgnores {
	s.other = slices.Clone(s.other)
	s.sections = slices.Clone(s.sections)
	for i := range s.sections {
		s.sections[i].Lines = slices.Clone(s.sections[i].Lines)
	}
	return s
}

// Lines are the lines switched on for a toggle.
func (s SharedIgnores) Lines(id string) []string {
	var out []string
	for _, x := range s.sections {
		if x.ID == id {
			out = append(out, x.Lines...)
		}
	}
	return out
}

func (s SharedIgnores) Has(id, line string) bool {
	want := ParseIgnoreLine(line)
	return slices.ContainsFunc(s.Lines(id), func(l string) bool { return SamePattern(ParseIgnoreLine(l), want) })
}

// Set replaces a toggle's lines; none switches it off.
func (s *SharedIgnores) Set(id, name string, lines []string) {
	lines = slices.Clone(lines)
	done := false
	s.sections = slices.DeleteFunc(s.sections, func(x sharedSection) bool { return x.ID == id && (len(lines) == 0 || dupSection(&done)) })
	for i := range s.sections {
		if s.sections[i].ID == id {
			s.sections[i].Lines = lines
			return
		}
	}
	if len(lines) > 0 {
		s.sections = append(s.sections, sharedSection{ID: id, Name: name, Lines: lines})
	}
}

// dupSection is true from the second time on: only the first section of a
// toggle is kept.
func dupSection(seen *bool) bool {
	d := *seen
	*seen = true
	return d
}

// Toggle switches one line of a toggle.
func (s *SharedIgnores) SetLine(id, name, line string, on bool) {
	ls := s.Lines(id)
	want := ParseIgnoreLine(line)
	ls = slices.DeleteFunc(slices.Clone(ls), func(l string) bool { return SamePattern(ParseIgnoreLine(l), want) })
	if on {
		ls = append(ls, line)
	}
	s.Set(id, name, ls)
}

// Names are the names of the toggles that are on, for telling the user what
// another device switched on.
func (s SharedIgnores) Names() []string {
	var out []string
	for _, x := range s.sections {
		if len(x.Lines) > 0 && !slices.Contains(out, x.Name) {
			out = append(out, x.Name)
		}
	}
	if len(s.other) > 0 {
		out = append(out, "other lines")
	}
	return out
}

// Problem is what Syncthing would refuse in the file, or "".
func (s SharedIgnores) Problem() string {
	ls := ParseIgnoreLines(SplitIgnoreText(s.Build()))
	probs := ListProblems(ls)
	for i := range ls {
		if p, ok := probs[i]; ok {
			return p
		}
	}
	return ""
}

func includesShared(l IgnoreLine) bool {
	return l.Kind == IgnInclude && strings.EqualFold(strings.TrimPrefix(strings.ReplaceAll(l.IncludeFile(), `\`, "/"), "./"), SharedIgnoreFile)
}

// UsesShared tells whether the list pulls in the shared file.
func UsesShared(ls []IgnoreLine) bool { return slices.ContainsFunc(ls, includesShared) }

// WithShared adds the line that pulls in the shared file, at the end.
func WithShared(ls []IgnoreLine) []IgnoreLine {
	if UsesShared(ls) {
		return ls
	}
	out := slices.Clone(ls)
	return append(out, ParseIgnoreLine("#include "+SharedIgnoreFile))
}

// ExpandShared is the list with the shared file's lines in place of the
// line that pulls it in; from tells, for each line, its index in ls, or -1
// for a line of the shared file.
func ExpandShared(ls []IgnoreLine, s SharedIgnores) (out []IgnoreLine, from []int) {
	for i, l := range ls {
		if !includesShared(l) {
			out, from = append(out, l), append(from, i)
			continue
		}
		for _, x := range ParseIgnoreLines(SplitIgnoreText(s.Build())) {
			if x.Kind == IgnPattern {
				out, from = append(out, x), append(from, -1)
			}
		}
	}
	return out, from
}

// ToggleOf is the name of the toggle a shared line belongs to.
func (s SharedIgnores) ToggleOf(raw string) string {
	for _, x := range s.sections {
		if slices.Contains(x.Lines, raw) {
			return x.Name
		}
	}
	return SharedIgnoreFile
}

// --- what the user's own lines already cover ---

// IgnoreCover answers whether a list already ignores what a line would.
type IgnoreCover struct {
	compiled []compiledIgnore
	exists   func(rel string) bool
}

// NewIgnoreCover prepares ls (without the shared file's lines). exists tells
// whether a name is at the top of the synced folder.
func NewIgnoreCover(ls []IgnoreLine, exists func(rel string) bool) *IgnoreCover {
	c := &IgnoreCover{exists: exists}
	esc := EscapeCharOf(ls)
	for _, l := range ls {
		if l.Kind != IgnPattern {
			continue
		}
		if x, err := compileIgnoreLine(l, esc); err == nil {
			c.compiled = append(c.compiled, x)
		}
	}
	return c
}

func (c *IgnoreCover) ignored(p string) bool {
	lower := strings.ToLower(p)
	for _, x := range c.compiled {
		s := p
		if x.fold {
			s = lower
		}
		for _, g := range x.globs {
			if g.Match(s) {
				return !x.exclude
			}
		}
	}
	return false
}

// Covers tells whether the list ignores what line ignores, tried on made-up
// paths. A rule for subfolders only counts as enough when the thing isn't at
// the top of the folder.
func (c *IgnoreCover) Covers(line string) bool {
	p := strings.ReplaceAll(ParseIgnoreLine(line).Pattern, `\`, "/")
	if rooted, ok := strings.CutPrefix(p, "/"); ok {
		return c.ignored(samplePath(rooted))
	}
	s := samplePath(p)
	if !c.ignored("zq1/zq2/"+s) || !c.ignored("zq3/"+s) {
		return false
	}
	if c.ignored(s) {
		return true
	}
	first, _, _ := strings.Cut(p, "/")
	return !hasGlob(first) && c.exists != nil && !c.exists(first)
}

// samplePath makes a path a pattern matches: made-up names for the stars.
func samplePath(p string) string {
	p = strings.TrimSuffix(strings.TrimSuffix(p, "/**"), "/")
	return literal(strings.ReplaceAll(strings.ReplaceAll(p, "**", "zq7"), "*", "zq8"))
}

// --- databases ---

// DatabaseLines are the lines for one database: the file and its journals
// together, because a database without its journal, or with another one's,
// is broken. Never "may delete": it is somebody's data.
func DatabaseLines(rel string) []string {
	p := "/" + escapeGlob(strings.Trim(strings.ReplaceAll(rel, `\`, "/"), "/"), '|')
	return []string{p, p + "-wal", p + "-shm", p + "-journal"}
}

// SetDatabase switches one database.
func (s *SharedIgnores) SetDatabase(rel string, on bool) {
	ls := slices.Clone(s.Lines(DatabasesToggle))
	set := DatabaseLines(rel)
	ls = slices.DeleteFunc(ls, func(l string) bool { return slices.Contains(set, l) })
	if on {
		ls = append(ls, set...)
	}
	s.Set(DatabasesToggle, "Live databases", ls)
}

// Databases are the databases switched off for syncing, as paths.
func (s SharedIgnores) Databases() []string {
	var out []string
	ls := s.Lines(DatabasesToggle)
	for _, l := range ls {
		if slices.Contains(ls, l+"-wal") {
			out = append(out, strings.TrimPrefix(literal(l), "/"))
		}
	}
	return out
}

// --- how much a toggle would skip ---

type ImpactGroup struct {
	ID    string   `json:"id"`
	Lines []string `json:"lines"`
}

type ImpactCount struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

type ImpactGroupCount struct {
	ID string `json:"id"`
	ImpactCount
	Lines []ImpactCount `json:"lines"`
}

type ImpactDatabase struct {
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
	Modified string `json:"modified"`
}

type IgnoreImpact struct {
	ImpactCount
	Groups    []ImpactGroupCount `json:"groups"`
	Databases []ImpactDatabase   `json:"databases"`
}

// ToggleGroups are the toggles as the question for IgnoreImpact.
func ToggleGroups() []ImpactGroup {
	var out []ImpactGroup
	for _, t := range IgnoreToggles {
		g := ImpactGroup{ID: t.ID}
		for _, l := range t.Lines {
			g.Lines = append(g.Lines, l.Line)
		}
		out = append(out, g)
	}
	return out
}

// Of is the count for a toggle's usual lines. Lines overlap rarely, so when
// some are off by default their counts are added up.
func (im IgnoreImpact) Of(t IgnoreToggle) (ImpactCount, bool) {
	for _, g := range im.Groups {
		if g.ID != t.ID || len(g.Lines) != len(t.Lines) {
			continue
		}
		if !slices.ContainsFunc(t.Lines, func(l ignorePresetLine) bool { return l.Off }) {
			return g.ImpactCount, true
		}
		var c ImpactCount
		for i, l := range t.Lines {
			if !l.Off {
				c.Files += g.Lines[i].Files
				c.Bytes += g.Lines[i].Bytes
			}
		}
		return c, true
	}
	return ImpactCount{}, false
}

// DatabaseName is the short name of a database path.
func DatabaseName(rel string) (name, dir string) {
	rel = strings.ReplaceAll(rel, `\`, "/")
	dir, name = path.Split(rel)
	return name, strings.TrimSuffix(dir, "/")
}
