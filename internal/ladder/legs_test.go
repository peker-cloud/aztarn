// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ladder

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"
)

// leg makes messages with times in milliseconds and their offsets.
func leg(offset int64, ms ...int64) (out []Hop) {
	for i, at := range ms {
		out = append(out, Hop{hop(at, "M"+strconv.Itoa(i+1)+" SIP/2.0\r\n", offset), false})
	}
	return out
}

func order(hops []LegHop) (out string) {
	for _, h := range hops {
		out += string(rune('a'+h.Leg)) + strconv.Itoa(h.Seq) + " "
	}
	return out
}

// Requirements: 007/FR-024
func TestFlow(t *testing.T) {
	for _, c := range []struct {
		name string
		legs [][]Hop
		want string
	}{
		{"nothing", nil, ""},
		{"one leg stays as it is", [][]Hop{leg(0, 0, 30, 20, 40)}, "a1 a2 a3 a4 "},
		{"by time between legs", [][]Hop{leg(0, 0, 100, 200), leg(0, 10, 90, 210)}, "a1 b1 b2 a2 a3 b3 "},
		{"the same time: the first leg", [][]Hop{leg(0, 0, 10), leg(0, 0, 10)}, "a1 b1 a2 b2 "},
		// a3 is before a2 by its clock, and SIP says that it follows it.
		{"a clock that contradicts SIP", [][]Hop{leg(0, 0, 100, 40, 120), leg(0, 50, 110)}, "a1 b1 a2 a3 b2 a4 "},
		{"a leg without messages", [][]Hop{leg(0, 5), nil, leg(0, 1)}, "c1 a1 "},
	} {
		if got := order(Flow(c.legs)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	late := leg(0, 0, 20)
	late[1].Late = true
	if got := Flow([][]Hop{leg(0, 10), late}); order(got) != "b1 a1 b2 " || !got[2].Late || got[0].At != late[0].GetObservations()[0].GetCorrectedNs() {
		t.Errorf("late: %+v", got)
	}
	if d := LargestCorrection(Flow([][]Hop{leg(1_200_000, 0), leg(-3_000_000, 5)})); d != 3*time.Millisecond {
		t.Errorf("largest correction %s", d)
	}
	if d := LargestCorrection(nil); d != 0 {
		t.Errorf("without messages: %s", d)
	}
}

// Whatever the clocks say, each leg keeps its order, nothing is lost and the
// time of a place never goes back.
//
// Requirements: 007/FR-024
func TestFlowKeepsLegs(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	for range 200 {
		legs := make([][]Hop, 1+r.IntN(MaxLegs))
		total := 0
		for i := range legs {
			ms := make([]int64, r.IntN(30))
			for j := range ms {
				ms[j] = r.Int64N(500)
			}
			legs[i], total = leg(0, ms...), total+len(ms)
		}
		got := Flow(legs)
		seen := make([]int, len(legs))
		for _, h := range got {
			if seen[h.Leg]++; h.Seq != seen[h.Leg] {
				t.Fatalf("leg %d: message %d after %d", h.Leg, h.Seq, seen[h.Leg]-1)
			}
		}
		if len(got) != total || !slices.IsSortedFunc(got, func(a, b LegHop) int { return int(a.At - b.At) }) {
			t.Fatalf("%d of %d messages, or out of order", len(got), total)
		}
	}
}
