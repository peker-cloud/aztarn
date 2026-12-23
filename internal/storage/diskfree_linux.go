// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import "golang.org/x/sys/unix"

// FreeSpace returns the space of the volume that holds path.
func FreeSpace(path string) (Volume, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return Volume{}, err
	}
	size := uint64(s.Bsize)
	return Volume{Free: s.Bavail * size, Total: s.Blocks * size}, nil
}
