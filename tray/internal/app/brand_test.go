package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// An update from "Syncthing Tray" replaces its icons; other files stay.
func TestRemoveOldShortcut(t *testing.T) {
	dir := t.TempDir()
	now := filepath.Join(dir, appName+".lnk")
	old := filepath.Join(dir, oldAppName+".lnk")
	other := filepath.Join(dir, "Notes.lnk")
	for _, p := range []string{now, old, other} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, made := range []string{"", now, other, old} {
		removeOldShortcut(made, now)
	}
	if fileExists(old) {
		t.Error("the old icon is still there")
	}
	if !fileExists(now) || !fileExists(other) {
		t.Error("an icon that isn't the old one was removed")
	}
}

// A folder with the old name is an install folder too.
func TestSetupDirKeepsOldName(t *testing.T) {
	old := filepath.Join(t.TempDir(), oldAppName)
	if got := setupDirFor(old); got != old {
		t.Errorf("got %s", got)
	}
}

// The app icon as pictures (STTRAY_SHOTS_OUT=<full path>).
func TestAppIconPictures(t *testing.T) {
	out := os.Getenv("STTRAY_SHOTS_OUT")
	if out == "" {
		t.Skip("STTRAY_SHOTS_OUT not set")
	}
	for name, size := range map[string]int{"app-icon.png": 256, "app-icon-48.png": 48, "app-icon-16.png": 16} {
		f, err := os.Create(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, appIcon(size)); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}
