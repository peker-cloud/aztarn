// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package clocksync

import "golang.org/x/sys/unix"

// ReadKernel reads the clock status with adjtimex(2), modes = 0 (read only).
func ReadKernel() (Status, error) {
	var tx unix.Timex
	ret, err := unix.Adjtimex(&tx)
	if err != nil {
		return Status{}, err
	}
	return FromTimex(ret, tx.Status, int64(tx.Esterror), int64(tx.Maxerror), int64(tx.Offset)), nil
}
