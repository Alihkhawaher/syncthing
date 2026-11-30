// Copyright (C) 2018 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package osutil

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A BELOW_NORMAL or IDLE priority class alone leaves I/O and memory at
// normal priority, which is why Syncthing can still make a PC stutter while
// "low priority". So also lower the process's I/O priority and its memory
// (page) priority.
//
// Not PROCESS_MODE_BACKGROUND_BEGIN: its "very low" I/O priority is
// throttled even on an idle disk (a 150k-file scan ran at 0.15 cores and
// 140 reads/s with the disk 98% idle). "Low" yields to normal-priority I/O
// without that throttling.
//
// STIOPRIORITY=verylow|low|normal chooses the I/O priority (default low).
const (
	processIoPriority     = 33 // PROCESSINFOCLASS ProcessIoPriority
	processMemoryPriority = 0  // PROCESS_INFORMATION_CLASS ProcessMemoryPriority
	memoryPriorityLow     = 2  // MEMORY_PRIORITY_LOW
)

var procSetProcessInformation = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetProcessInformation")

func lowerIOAndMemoryPriority(handle windows.Handle) {
	io := uint32(1) // IoPriorityLow
	switch os.Getenv("STIOPRIORITY") {
	case "verylow":
		io = 0
	case "normal":
		io = 2
	}
	_ = windows.NtSetInformationProcess(handle, processIoPriority, unsafe.Pointer(&io), uint32(unsafe.Sizeof(io)))
	mem := uint32(memoryPriorityLow)
	_, _, _ = procSetProcessInformation.Call(uintptr(handle), processMemoryPriority, uintptr(unsafe.Pointer(&mem)), unsafe.Sizeof(mem))
}

// SetLowPriority lowers the process CPU scheduling priority, and possibly
// I/O priority depending on the platform and OS.
func SetLowPriority() error {
	handle, err := windows.GetCurrentProcess()
	if err != nil {
		return fmt.Errorf("get process handle: %w", err)
	}
	defer windows.CloseHandle(handle)

	// Done even when a launcher already lowered the priority class: only
	// the class is inherited from a launcher, not I/O or memory priority.
	lowerIOAndMemoryPriority(handle)

	if cur, err := windows.GetPriorityClass(handle); err == nil && (cur == windows.IDLE_PRIORITY_CLASS || cur == windows.BELOW_NORMAL_PRIORITY_CLASS) {
		// We're done here.
		return nil
	}

	if err := windows.SetPriorityClass(handle, windows.BELOW_NORMAL_PRIORITY_CLASS); err != nil {
		return fmt.Errorf("set priority class: %w", err)
	}
	return nil
}
