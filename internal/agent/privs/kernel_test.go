// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package privs

import (
	"testing"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 001/FR-031
func TestCheckKernel(t *testing.T) {
	for rel, ok := range map[string]bool{
		"3.1.10": false, "2.6.32-754.el6.x86_64": false, "garbage": false,
		"3.2.0": true, "4.18.0-553.el8_10.x86_64": true, "6.1.0-18-amd64": true, "10.0": true,
	} {
		err := CheckKernel(rel)
		if ok != (err == nil) || !ok && !errcode.Is(err, errcode.AgentKernelTooOld) {
			t.Errorf("%s: %v", rel, err)
		}
	}
}
