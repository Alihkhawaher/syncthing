// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package osutil

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func currentIOPriority(t *testing.T) uint32 {
	t.Helper()
	var prio, n uint32
	if err := windows.NtQueryInformationProcess(windows.CurrentProcess(), processIoPriority, unsafe.Pointer(&prio), uint32(unsafe.Sizeof(prio)), &n); err != nil {
		t.Fatal(err)
	}
	return prio
}

// TestSetLowPriorityLowersIO checks that SetLowPriority lowers I/O priority
// too, not just the CPU priority class, and honours STIOPRIORITY.
func TestSetLowPriorityLowersIO(t *testing.T) {
	normal := uint32(2)
	defer windows.NtSetInformationProcess(windows.CurrentProcess(), processIoPriority, unsafe.Pointer(&normal), 4)
	defer windows.SetPriorityClass(windows.CurrentProcess(), windows.NORMAL_PRIORITY_CLASS)

	for _, tc := range []struct {
		env  string
		want uint32
	}{{"", 1}, {"verylow", 0}, {"normal", 2}} {
		t.Setenv("STIOPRIORITY", tc.env)
		if err := SetLowPriority(); err != nil {
			t.Fatal(err)
		}
		if got := currentIOPriority(t); got != tc.want {
			t.Errorf("STIOPRIORITY=%q: I/O priority %d, want %d", tc.env, got, tc.want)
		}
	}
}
