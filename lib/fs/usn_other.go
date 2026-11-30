// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at http://mozilla.org/MPL/2.0/.

//go:build !windows

package fs

import (
	"context"
	"errors"
	"time"
)

// The NTFS change journal exists only on Windows.

func USNEnabled() bool { return false }

func USNCursor(string) (string, error) { return "", errors.New("change journal: not supported") }

func USNQuietCursor(string, time.Duration) (string, bool) { return "", false }

func USNChangedSince(string, string, Matcher) ([]string, bool, error) { return nil, false, nil }

func (*BasicFilesystem) tryUSNWatch(context.Context, string, []string, Matcher) (<-chan Event, <-chan error, bool) {
	return nil, nil, false
}
