package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExeFromCommandLine(t *testing.T) {
	for in, want := range map[string]string{
		`"C:\Program Files\SyncTrayzor\SyncTrayzor.exe" -minimized`: `C:\Program Files\SyncTrayzor\SyncTrayzor.exe`,
		`"C:\Program Files\SyncTrayzor\SyncTrayzor.exe"`:            `C:\Program Files\SyncTrayzor\SyncTrayzor.exe`,
		`C:\Tools\x.exe --hidden`:                                    `C:\Tools\x.exe`,
		`C:\Tools\x.exe`:                                             `C:\Tools\x.exe`,
		`   `:                                                        ``,
		`"unterminated`:                                              `unterminated`,
	} {
		if got := exeFromCommandLine(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// The delayed self-delete really removes a file in a folder with spaces,
// then the folder once it is empty.
func TestSelfDeleteCmd(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Syncthing Tray", "bin")
	os.MkdirAll(dir, 0o755)
	exe := filepath.Join(dir, "sttray.exe")
	os.WriteFile(exe, []byte("x"), 0o644)
	if err := selfDeleteCmd(exe).Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(exe); err == nil {
		t.Fatal("the file is still there")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the empty folder is still there")
	}
}
