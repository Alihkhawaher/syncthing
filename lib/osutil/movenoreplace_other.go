// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

//go:build !windows

package osutil

import (
	"fmt"
	"os"
)

// MoveNoReplace renames src to dst and fails if dst exists: a hard link
// fails on an existing dst, then the source name is removed.
func MoveNoReplace(src, dst string) error {
	if err := os.Link(src, dst); err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("move %s: %w", dst, os.ErrExist)
		}
		// No hard links here (e.g. a directory): check, then rename.
		if _, serr := os.Lstat(dst); serr == nil {
			return fmt.Errorf("move %s: %w", dst, os.ErrExist)
		}
		return os.Rename(src, dst)
	}
	return os.Remove(src)
}
