// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package osutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMoveNoReplace(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(a, []byte("A"), 0o644)
	os.WriteFile(b, []byte("B"), 0o644)
	if err := MoveNoReplace(a, b); err == nil {
		t.Fatal("replaced an existing file")
	}
	if got, _ := os.ReadFile(b); string(got) != "B" {
		t.Fatalf("target changed: %q", got)
	}
	c := filepath.Join(dir, "c")
	if err := MoveNoReplace(a, c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a); !os.IsNotExist(err) {
		t.Error("source still there")
	}
	if got, _ := os.ReadFile(c); string(got) != "A" {
		t.Errorf("moved content %q", got)
	}
}
