// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access/places"
)

// Requirements: 007/FR-025, 007/FR-027
func TestSizesInMemory(t *testing.T) {
	r := newRig(t)
	for n := 1; n <= 8; n++ {
		l := call(n, float64(n))
		l.Nodes = []string{"node-a"}
		if n == 3 {
			l.Nodes = []string{"node-b"}
		}
		r.tell(l)
	}
	link := func(a, b int) {
		r.join(r.legs[leg(a)], r.legs[leg(b)].ref(), Evidence{Method: ByExternal, Source: "pbx"}, 0, false, t0)
	}
	was := r.Version()
	link(1, 2)
	link(2, 3)
	if r.Version() == was {
		t.Error("the version is the same")
	}
	all := func(places.Places) bool { return true }
	some := func(p places.Places) bool { return slices.Contains(p.Nodes, "node-a") }
	size := func(n int, allow func(places.Places) bool) Size { return r.Sizes([]ID{leg(n)}, allow)[leg(n)] }
	if s := size(1, all); s != (Size{3, false}) {
		t.Errorf("all: %+v", s)
	}
	if s := size(1, some); s != (Size{2, false}) {
		t.Errorf("out of reach: %+v", s)
	}
	if s := r.Sizes([]ID{leg(7), leg(99)}, all); len(s) != 0 {
		t.Errorf("without links: %+v", s)
	}
	for n := 3; n < 8; n++ { // a chain of eight: four levels from the first one
		link(n, n+1)
	}
	if s := size(1, all); s != (Size{5, true}) {
		t.Errorf("a chain: %+v", s)
	}
	if got := r.Reached([]ID{leg(4)}); len(got) != 8 || got[0] != leg(4) {
		t.Errorf("reached: %v", got)
	}
	was = r.Version()
	r.Review(leg(1), leg(2), Rejected, nil)
	if s := size(1, all); s.Legs != 0 || r.Version() == was {
		t.Errorf("rejected: %+v", s)
	}
	if got := r.Reached([]ID{leg(1), leg(99)}); !slices.Equal(got, []ID{leg(1), leg(99)}) {
		t.Errorf("rejected: reached %v", got)
	}
	// What a leg that is not in memory leads to is not known.
	r.finish(call(3, 3), 10)
	r.Tick(t0.Add(time.Hour))
	if s := size(2, all); s.Legs != 0 {
		t.Errorf("only it is left: %+v", s)
	}
	if s := size(4, all); s != (Size{5, true}) {
		t.Errorf("after one left: %+v", s)
	}
}

func TestParseID(t *testing.T) {
	id := ID{1, 2, 0xab}
	if got, ok := ParseID(id.String()); !ok || got != id {
		t.Error(got)
	}
	for _, s := range []string{"", "c1", "010203", id.String()[:35] + "x", id.String() + "0"} {
		if _, ok := ParseID(s); ok {
			t.Errorf("%q accepted", s)
		}
	}
}
