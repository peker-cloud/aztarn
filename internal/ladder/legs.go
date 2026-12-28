// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ladder

import "time"

// MaxLegs is the most legs of one flow.
const MaxLegs = 16

// LegHop is a message in the flow of several legs.
type LegHop struct {
	Hop
	Leg int   // position of its leg
	Seq int   // position in its leg, from 1
	At  int64 // time of its place, by the corrected clock
}

// Flow puts the messages of several legs in one order (007 R-13). Inside a
// leg nothing changes, because SIP says what goes before what. Between legs
// only time does: a message counts from the latest time of those above it in
// its leg.
func Flow(legs [][]Hop) []LegHop {
	n := 0
	for _, l := range legs {
		n += len(l)
	}
	out := make([]LegHop, 0, n)
	next, last := make([]int, len(legs)), make([]int64, len(legs))
	at := func(i int) int64 { return max(last[i], legs[i][next[i]].GetObservations()[0].GetCorrectedNs()) }
	for len(out) < n {
		best := -1
		for i := range legs {
			if next[i] < len(legs[i]) && (best < 0 || at(i) < at(best)) {
				best = i
			}
		}
		last[best] = at(best)
		out = append(out, LegHop{Hop: legs[best][next[best]], Leg: best, Seq: next[best] + 1, At: last[best]})
		next[best]++
	}
	return out
}

// LargestCorrection is how much a clock was corrected at most in some
// messages: how far the order between legs could be from the real one.
func LargestCorrection(hops []LegHop) time.Duration {
	var most time.Duration
	for i := range hops {
		for _, o := range hops[i].GetObservations() {
			most = max(most, time.Duration(o.GetCorrection().GetOffsetNs()).Abs())
		}
	}
	return most
}
