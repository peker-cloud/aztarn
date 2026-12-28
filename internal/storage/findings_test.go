// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"bytes"
	"testing"
	"time"
)

// Requirements: 006/FR-015
func TestSequenceGrows(t *testing.T) {
	var s Sequence
	at := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	last := s.Next(at)
	for i := range 10_000 {
		now := at
		if i%7 == 0 {
			now = at.Add(-time.Hour) // a clock that goes back
		}
		u := s.Next(now)
		if bytes.Compare(u[:], last[:]) <= 0 || u[6]>>4 != 7 || u[8]>>6 != 2 {
			t.Fatalf("%x after %x", u, last)
		}
		last = u
	}
	if a, b := s.Next(at.Add(time.Hour)), s.Next(at.Add(2*time.Hour)); bytes.Compare(a[:], last[:]) <= 0 || bytes.Compare(b[:], a[:]) <= 0 {
		t.Error("it does not follow the clock")
	}
}
