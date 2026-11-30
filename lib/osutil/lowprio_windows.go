// Copyright (C) 2018 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package osutil

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// processModeBackgroundBegin is PROCESS_MODE_BACKGROUND_BEGIN: besides the
// CPU priority it lowers the process's I/O priority to very low and its
// memory priority to low, so a scan or sync yields the disk to interactive
// programs. A BELOW_NORMAL or IDLE priority class alone leaves I/O at normal
// priority, which is why Syncthing can still make a PC stutter while
// "low priority".
const processModeBackgroundBegin = 0x00100000

// SetLowPriority lowers the process CPU scheduling priority, and possibly
// I/O priority depending on the platform and OS.
func SetLowPriority() error {
	handle, err := windows.GetCurrentProcess()
	if err != nil {
		return fmt.Errorf("get process handle: %w", err)
	}
	defer windows.CloseHandle(handle)

	// Background mode can only be set by the process itself, so do it even
	// when a launcher already lowered the priority class. Opt out with
	// STNOBACKGROUNDMODE=1.
	if os.Getenv("STNOBACKGROUNDMODE") == "" {
		if err := windows.SetPriorityClass(handle, processModeBackgroundBegin); err == nil {
			return nil
		}
		// Falls through to the plain priority class below.
	}

	if cur, err := windows.GetPriorityClass(handle); err == nil && (cur == windows.IDLE_PRIORITY_CLASS || cur == windows.BELOW_NORMAL_PRIORITY_CLASS) {
		// We're done here.
		return nil
	}

	if err := windows.SetPriorityClass(handle, windows.BELOW_NORMAL_PRIORITY_CLASS); err != nil {
		return fmt.Errorf("set priority class: %w", err)
	}
	return nil
}
