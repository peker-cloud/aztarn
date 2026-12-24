// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"testing"
	"time"
)

// Requirements: 004/FR-015
func TestClockSteps(t *testing.T) {
	const s, ms = time.Second, time.Millisecond
	c := newClockSteps()
	for _, x := range []struct {
		what                       string
		wall, mono, captured, want time.Duration
	}{
		{"no step", 10 * s, 10 * s, 9 * s, s},
		{"a clock that is corrected while it goes on", 11*s + 5*ms, 11 * s, 10 * s, s + 5*ms},
		{"a step of 2 s, captured before it", 14*s + 5*ms, 12 * s, 11*s + 5*ms, s},
		{"captured within the step: due when it happened", 14*s + 505*ms, 12*s + 500*ms, 13 * s, 500 * ms},
		{"captured after it", 15*s + 5*ms, 13 * s, 14*s + 505*ms, 500 * ms},
		{"a second step", 19*s + 5*ms, 14 * s, 11*s + 505*ms, 2*s + 500*ms},
		{"after both", 20*s + 5*ms, 15 * s, 19*s + 505*ms, 500 * ms},
		{"a step back is left as it is", 20 * s, 16 * s, 19*s + 505*ms, 495 * ms},
	} {
		if d := c.passed(x.wall, x.mono, x.captured); d != x.want {
			t.Errorf("%s: %s, want %s", x.what, d, x.want)
		}
	}
	if n, sum := c.count(); n != 2 || sum != 5*s {
		t.Errorf("%d steps, %s", n, sum)
	}
	// With the clocks of this host.
	at := time.Now()
	if d := newClockSteps().since(at); d < 0 || d > s {
		t.Errorf("%s", d)
	}
}
