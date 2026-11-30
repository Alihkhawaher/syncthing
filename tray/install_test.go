package main

import "testing"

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
