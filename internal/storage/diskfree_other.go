// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux && !windows

package storage

import "errors"

// FreeSpace is not available on this system: storage.disk.max_bytes is the
// limit here.
func FreeSpace(string) (Volume, error) { return Volume{}, errors.ErrUnsupported }
