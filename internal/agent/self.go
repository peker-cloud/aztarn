// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import "github.com/peker-cloud/aztarn/internal/procself"

// Usage is the agent process's own CPU time and resident memory.
type Usage = procself.Usage

// ParseStat reads utime and stime of /proc/<pid>/stat.
func ParseStat(stat []byte) (user, system float64, ok bool) { return procself.ParseStat(stat) }

// ParseRSS reads VmRSS of /proc/<pid>/status, in bytes.
func ParseRSS(status []byte) (uint64, bool) { return procself.ParseRSS(status) }

func readSelf() (Usage, bool) { return procself.Read() }
