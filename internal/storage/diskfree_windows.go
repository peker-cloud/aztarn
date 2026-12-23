// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import "golang.org/x/sys/windows"

// FreeSpace returns the space of the volume that holds path.
func FreeSpace(path string) (Volume, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return Volume{}, err
	}
	var v Volume
	if err := windows.GetDiskFreeSpaceEx(p, &v.Free, &v.Total, nil); err != nil {
		return Volume{}, err
	}
	return v, nil
}
