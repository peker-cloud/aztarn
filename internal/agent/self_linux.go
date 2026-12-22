// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package agent

import "os"

// readSelf measures the process from /proc/self.
func readSelf() (Usage, bool) {
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return Usage{}, false
	}
	st, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return Usage{}, false
	}
	var u Usage
	var ok1, ok2 bool
	u.UserS, u.SystemS, ok1 = ParseStat(stat)
	u.RSSBytes, ok2 = ParseRSS(st)
	return u, ok1 && ok2
}
