// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"bytes"
	"strconv"
)

// Usage is the agent process's own CPU time and resident memory.
type Usage struct {
	UserS, SystemS float64 // CPU seconds since start
	RSSBytes       uint64
}

// clockTicks is USER_HZ, 100 on every Linux architecture Go supports.
const clockTicks = 100

// ParseStat reads utime and stime (fields 14 and 15) of /proc/<pid>/stat.
// The command name in parentheses may contain spaces, so fields are
// counted after the last ')'.
func ParseStat(stat []byte) (user, system float64, ok bool) {
	i := bytes.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, 0, false
	}
	f := bytes.Fields(stat[i+1:])
	// After ')': state is field 3, so utime (14) is index 11.
	if len(f) < 13 {
		return 0, 0, false
	}
	u, err1 := strconv.ParseUint(string(f[11]), 10, 64)
	s, err2 := strconv.ParseUint(string(f[12]), 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return float64(u) / clockTicks, float64(s) / clockTicks, true
}

// ParseRSS reads VmRSS of /proc/<pid>/status, in bytes.
func ParseRSS(status []byte) (uint64, bool) {
	for _, l := range bytes.Split(status, []byte("\n")) {
		if v, ok := bytes.CutPrefix(l, []byte("VmRSS:")); ok {
			f := bytes.Fields(v)
			if len(f) == 0 {
				return 0, false
			}
			n, err := strconv.ParseUint(string(f[0]), 10, 64)
			if err != nil {
				return 0, false
			}
			return n << 10, true // kB
		}
	}
	return 0, false
}
