// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package instr

import "github.com/peker-cloud/aztarn/internal/agent/config"

// FromConfig returns the local policy of the agent configuration. Both
// types are disabled unless the operator enables them.
func FromConfig(c *config.Config) Config {
	ic := &c.Instructions
	return Config{
		Capture: Limits{
			Enabled: ic.Capture.Enabled, MaxDuration: ic.Capture.MaxDuration.D(),
			MaxBytes: uint64(ic.Capture.MaxBytes), MaxActive: ic.Capture.MaxActive,
		},
		Live: Limits{
			Enabled: ic.Live.Enabled, MaxDuration: ic.Live.MaxDuration.D(),
			MaxBytes: uint64(ic.Live.MaxBytes), MaxActive: ic.Live.MaxActive,
		},
	}
}
