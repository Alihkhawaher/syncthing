package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExeFromCommandLine(t *testing.T) {
	for in, want := range map[string]string{
		`"C:\Program Files\SyncTrayzor\SyncTrayzor.exe" -minimized`: `C:\Program Files\SyncTrayzor\SyncTrayzor.exe`,
		`"C:\Program Files\SyncTrayzor\SyncTrayzor.exe"`:            `C:\Program Files\SyncTrayzor\SyncTrayzor.exe`,
		`C:\Tools\x.exe --hidden`:                                   `C:\Tools\x.exe`,
		`C:\Tools\x.exe`:                                            `C:\Tools\x.exe`,
		`   `:                                                       ``,
		`"unterminated`:                                             `unterminated`,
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

// The program's folder goes too, but only when nothing else is in it.
func TestSelfDeleteCmdFolderAbove(t *testing.T) {
	t.Parallel()
	for _, other := range []bool{false, true} {
		project := filepath.Join(t.TempDir(), "Technlov Sync")
		os.MkdirAll(filepath.Join(project, "bin"), 0o755)
		exe := filepath.Join(project, "bin", "sttray.exe")
		os.WriteFile(exe, []byte("x"), 0o644)
		if other {
			os.WriteFile(filepath.Join(project, "letter.txt"), []byte("x"), 0o644)
		}
		_ = selfDeleteCmd(exe).Run() // "not empty" is an exit code
		if fileExists(exe) {
			t.Fatal("the file is still there")
		}
		if fileExists(project) != other || other && !fileExists(filepath.Join(project, "letter.txt")) {
			t.Errorf("other files there: %v, folder there: %v", other, fileExists(project))
		}
	}
}
