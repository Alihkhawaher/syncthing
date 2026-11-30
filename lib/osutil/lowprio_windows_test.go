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

// TestSetLowPriorityLowersIO checks that SetLowPriority puts the process in
// background mode: I/O priority very low (0), not just a lower CPU class.
func TestSetLowPriorityLowersIO(t *testing.T) {
	t.Setenv("STNOBACKGROUNDMODE", "")
	if err := SetLowPriority(); err != nil {
		t.Fatal(err)
	}
	defer windows.SetPriorityClass(windows.CurrentProcess(), 0x00200000) // PROCESS_MODE_BACKGROUND_END

	const processIoPriority = 33 // PROCESSINFOCLASS ProcessIoPriority
	var prio uint32
	var n uint32
	if err := windows.NtQueryInformationProcess(windows.CurrentProcess(), processIoPriority, unsafe.Pointer(&prio), uint32(unsafe.Sizeof(prio)), &n); err != nil {
		t.Fatal(err)
	}
	t.Logf("I/O priority after SetLowPriority: %d (0 very low, 1 low, 2 normal)", prio)
	if prio != 0 {
		t.Errorf("I/O priority = %d, want 0 (very low)", prio)
	}
}
