// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package osutil

import "golang.org/x/sys/windows"

// MoveNoReplace renames src to dst and fails if dst exists. os.Rename on
// Windows replaces an existing dst silently; MoveFileEx without
// MOVEFILE_REPLACE_EXISTING does not.
func MoveNoReplace(src, dst string) error {
	s, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	d, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(s, d, windows.MOVEFILE_WRITE_THROUGH)
}
