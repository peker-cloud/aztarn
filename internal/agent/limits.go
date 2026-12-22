// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"runtime"
	"runtime/debug"

	"github.com/peker-cloud/aztarn/internal/agent/config"
)

// ApplyLimits sets GOMAXPROCS and the Go soft memory limit from limits.*
// (FR-028). It runs at start and after every SIGHUP; memory_soft is a
// sighup key, max_procs a restart key that is applied again unchanged.
func ApplyLimits(c *config.Config) {
	if c.Limits.MaxProcs > 0 {
		runtime.GOMAXPROCS(c.Limits.MaxProcs)
	}
	if c.Limits.MemorySoft > 0 {
		debug.SetMemoryLimit(int64(c.Limits.MemorySoft))
	}
}
