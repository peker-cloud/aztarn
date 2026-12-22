// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package privs

import (
	"fmt"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Minimum kernel for TPACKET_V3 (R-01).
const (
	MinKernelMajor = 3
	MinKernelMinor = 2
)

// KernelAtLeast reports whether a kernel release string such as
// "6.1.0-18-amd64" is at least major.minor.
func KernelAtLeast(release string, major, minor int) bool {
	var ma, mi int
	if _, err := fmt.Sscanf(release, "%d.%d", &ma, &mi); err != nil {
		return false
	}
	return ma > major || ma == major && mi >= minor
}

// CheckKernel returns AZ-1001 below 3.2: such hosts send HEP from
// heplify or their SIP server instead.
func CheckKernel(release string) error {
	if !KernelAtLeast(release, MinKernelMajor, MinKernelMinor) {
		return errcode.New(errcode.AgentKernelTooOld, release)
	}
	return nil
}
