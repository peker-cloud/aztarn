// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage && !integration

package collector

import (
	"testing"
	"time"
)

// The same call and definitions give the same answers with PostgreSQL, as a
// server has, and with SQLite, as in standalone mode.
//
// Requirements: 006/FR-041
func TestSameAnalysisInBothModes(t *testing.T) {
	at := time.Now().Add(-2 * time.Minute)
	server, _, _ := analysisAnswers(t, postgresDB(t), at)
	standalone, _, _ := analysisAnswers(t, sqliteDB(t), at)
	for name, want := range standalone {
		if server[name] != want {
			t.Errorf("%s differs.\nserver: %s\nstandalone: %s", name, server[name], want)
		}
	}
}
