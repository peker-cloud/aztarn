// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux

package clocksync

import "errors"

// ReadKernel is only available on Linux; elsewhere the status is unknown.
func ReadKernel() (Status, error) {
	return Status{}, errors.New("clocksync: adjtimex is only available on Linux")
}
