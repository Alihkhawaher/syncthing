package app

import "github.com/Alihkhawaher/syncthing/tray/internal/syncthing"
import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// folderAPI is what the Folders page needs from Syncthing. liveFolders is
// the real one; demoFolders (demo_folders.go) keeps made-up data in memory
// for --demo.
type folderAPI interface {
	Settings(ctx context.Context, id string) (syncthing.FolderSettings, error)
	Defaults(ctx context.Context) (f syncthing.FolderSettings, ignores []string, home string, err error)
	Add(ctx context.Context, f syncthing.FolderSettings, ignores []string) (note string, err error)
	Patch(ctx context.Context, id string, patch map[string]any) error
	Remove(ctx context.Context, id string) error
	Stats(ctx context.Context) (map[string]syncthing.FolderStats, error)
	Ignores(ctx context.Context, id string) (syncthing.IgnoreFile, error)
	SetIgnores(ctx context.Context, id string, lines []string) (syncthing.IgnoreFile, error)
	SaveToggles(ctx context.Context, root string, loaded syncthing.SharedIgnores, text string, force bool) error
	IgnoreImpact(ctx context.Context, id string) (syncthing.IgnoreImpact, error)
	Accept(ctx context.Context, p syncthing.PendingFolder, path string, base syncthing.FolderSettings) (existing bool, err error)
	Dismiss(ctx context.Context, p syncthing.PendingFolder) error
	IgnorePending(ctx context.Context, p syncthing.PendingFolder) error
	Rescan(ctx context.Context, id string) error
	SetPaused(ctx context.Context, id string, paused bool) error
}

var errNotRunning = errors.New("Syncthing is not running")

type liveFolders struct{ a *trayApp }

func (l liveFolders) c() (*syncthing.Client, error) {
	c := l.a.getClient()
	if c == nil {
		return nil, errNotRunning
	}
	return c, nil
}

func (l liveFolders) Settings(ctx context.Context, id string) (syncthing.FolderSettings, error) {
	c, err := l.c()
	if err != nil {
		return syncthing.FolderSettings{}, err
	}
	return c.FolderSettings(ctx, id)
}

func (l liveFolders) Defaults(ctx context.Context) (syncthing.FolderSettings, []string, string, error) {
	c, err := l.c()
	if err != nil {
		return syncthing.FolderSettings{}, nil, "", err
	}
	f, err := c.DefaultFolderSettings(ctx)
	if err != nil {
		return f, nil, "", err
	}
	ign, _ := c.DefaultIgnores(ctx) // older Syncthing: none
	home, _ := c.HomeDir(ctx)
	return f, ign, home, nil
}

// partialAddError: the folder was added but something after that failed;
// the message says what state it is in.
type partialAddError struct{ msg string }

func (e *partialAddError) Error() string { return e.msg }

// Add adds the folder. With an ignore list, the folder is added paused,
// gets its list, and only then starts, so its first scan already skips what
// the list ignores. A .stignore already in the folder (a folder synced
// before, or copied from another PC) is never replaced: the new lines are
// added to it. The note says what happened to an existing list.
func (l liveFolders) Add(ctx context.Context, f syncthing.FolderSettings, ignores []string) (string, error) {
	c, err := l.c()
	if err != nil {
		return "", err
	}
	want := normIgnore(ignores)
	if len(want) == 0 {
		return "", c.AddFolder(ctx, f)
	}
	name := f.Label
	if name == "" {
		name = f.ID
	}
	wantPaused := f.Paused
	f.Paused = true
	if err := c.AddFolder(ctx, f); err != nil {
		return "", err
	}
	partial := func(what string, err error) error {
		return &partialAddError{"“" + name + "” was added but is paused: " + what + " (" + err.Error() + "). Open its Ignore list, then click Resume."}
	}
	note := ""
	cur, err := c.Ignores(ctx, f.ID)
	switch {
	case err != nil:
		return "", partial("its ignore list could not be checked", err)
	case cur.Unreadable():
		note = "The folder already has an ignore file Syncthing can't read; it was left as it is (see its Ignore list)."
	case len(normIgnore(cur.Lines)) > 0:
		merged, n := syncthing.AddIgnoreLines(syncthing.ParseIgnoreLines(cur.Lines), want)
		if n > 0 && len(syncthing.ListProblems(merged)) > len(syncthing.ListProblems(syncthing.ParseIgnoreLines(cur.Lines))) {
			// The new lines don't fit after the existing ones (an #escape
			// line must come first): keep the existing list as it is.
			note = "The folder already had an ignore list; it was kept as it is (your new lines could not be added to it; add them in its Ignore list)."
		} else if n > 0 {
			if _, err := c.SetIgnores(ctx, f.ID, syncthing.IgnoreLinesText(merged)); err != nil {
				return "", partial("its ignore list could not be saved", err)
			}
			note = fmt.Sprintf("The folder already had an ignore list; it was kept and your %d new line(s) were added at its end.", n)
		} else {
			note = "The folder already had an ignore list; it was kept."
		}
	default:
		if _, err := c.SetIgnores(ctx, f.ID, ignores); err != nil {
			return "", partial("its ignore list could not be saved", err)
		}
	}
	if !wantPaused {
		if err := c.PatchFolder(ctx, f.ID, map[string]any{"paused": false}); err != nil {
			return "", &partialAddError{"“" + name + "” was added but is still paused (" + err.Error() + "). Click Resume on it."}
		}
	}
	return note, nil
}

func (l liveFolders) Patch(ctx context.Context, id string, patch map[string]any) error {
	c, err := l.c()
	if err != nil {
		return err
	}
	return c.PatchFolder(ctx, id, patch)
}

func (l liveFolders) Remove(ctx context.Context, id string) error {
	c, err := l.c()
	if err != nil {
		return err
	}
	return c.RemoveFolder(ctx, id)
}

func (l liveFolders) Stats(ctx context.Context) (map[string]syncthing.FolderStats, error) {
	c, err := l.c()
	if err != nil {
		return nil, err
	}
	return c.FolderStatsAll(ctx)
}

func (l liveFolders) Ignores(ctx context.Context, id string) (syncthing.IgnoreFile, error) {
	c, err := l.c()
	if err != nil {
		return syncthing.IgnoreFile{}, err
	}
	return c.Ignores(ctx, id)
}

func (l liveFolders) SaveToggles(_ context.Context, root string, loaded syncthing.SharedIgnores, text string, force bool) error {
	return writeSharedIgnores(root, loaded, text, force)
}

func (l liveFolders) IgnoreImpact(ctx context.Context, id string) (syncthing.IgnoreImpact, error) {
	c, err := l.c()
	if err != nil {
		return syncthing.IgnoreImpact{}, err
	}
	return c.IgnoreImpact(ctx, id, syncthing.ToggleGroups())
}

func (l liveFolders) SetIgnores(ctx context.Context, id string, lines []string) (syncthing.IgnoreFile, error) {
	c, err := l.c()
	if err != nil {
		return syncthing.IgnoreFile{}, err
	}
	return c.SetIgnores(ctx, id, lines)
}

func (l liveFolders) Accept(ctx context.Context, p syncthing.PendingFolder, path string, base syncthing.FolderSettings) (bool, error) {
	c, err := l.c()
	if err != nil {
		return false, err
	}
	return c.AcceptPendingFolder(ctx, p, path, base)
}

func (l liveFolders) Dismiss(ctx context.Context, p syncthing.PendingFolder) error {
	c, err := l.c()
	if err != nil {
		return err
	}
	return c.DismissPendingFolder(ctx, p.ID, p.Device)
}

func (l liveFolders) IgnorePending(ctx context.Context, p syncthing.PendingFolder) error {
	c, err := l.c()
	if err != nil {
		return err
	}
	return c.IgnorePendingFolder(ctx, p)
}

func (l liveFolders) Rescan(ctx context.Context, id string) error {
	c, err := l.c()
	if err != nil {
		return err
	}
	return c.Rescan(ctx, id)
}

func (l liveFolders) SetPaused(ctx context.Context, id string, paused bool) error {
	c, err := l.c()
	if err != nil {
		return err
	}
	return c.SetFolderPaused(ctx, id, paused)
}

// --- helpers for new folders ---

// newFolderID makes an ID like Syncthing's web page does: "abcde-fghij".
func newFolderID() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	out := make([]byte, 0, 11)
	for i, x := range b {
		if i == 5 {
			out = append(out, '-')
		}
		out = append(out, chars[int(x)%len(chars)])
	}
	return string(out)
}

// cleanPath normalises a folder path for comparing: no trailing separator,
// one kind of separator, case-insensitive (Windows).
func cleanPath(p string) string {
	p = filepath.Clean(strings.TrimSpace(p))
	return strings.ToLower(strings.TrimRight(p, `\/`))
}

// pathInside tells whether p is inside (or equal to) dir.
func pathInside(p, dir string) bool {
	p, dir = cleanPath(p), cleanPath(dir)
	if p == dir {
		return true
	}
	if !strings.HasSuffix(dir, `\`) {
		dir += `\`
	}
	return strings.HasPrefix(p, dir)
}

// expandTilde turns "~" or "~\x" into a path under home.
func expandTilde(p, home string) string {
	if home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, `~\`) || strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// safeName makes a label usable as a folder name.
func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
	s = strings.TrimRight(s, ". ")
	if s == "" {
		s = "Shared folder"
	}
	return s
}

// suggestPath is where a folder offered by another device goes by default:
// Syncthing's default folder location (usually the user's home) plus its
// name, avoiding a folder already synced.
func suggestPath(def syncthing.FolderSettings, home, name string, existing []string) string {
	base := expandTilde(strings.TrimSpace(def.Path), home)
	if base == "" {
		base = home
	}
	p := filepath.Join(base, safeName(name))
	cand := p
	for i := 2; i < 100; i++ {
		clash := false
		for _, e := range existing {
			if cleanPath(e) == cleanPath(cand) {
				clash = true
				break
			}
		}
		if !clash {
			return cand
		}
		cand = p + " (" + strconv.Itoa(i) + ")"
	}
	return cand
}
