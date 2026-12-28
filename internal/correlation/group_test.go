// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

func leg(n int) (id ID) {
	id[14], id[15] = byte(n>>8), byte(n)
	return id
}

func edge(a, b, confidence int) Edge {
	return Edge{A: leg(a), B: leg(b), Confidence: confidence, State: Automatic}
}

// Legs start in the order of their number.
func plain(id ID) Place { return Place{Start: int64(id[14])<<8 | int64(id[15])} }

func numbers(g Group) (out []int) {
	for _, m := range g.Legs {
		out = append(out, int(m.Start))
	}
	return out
}

func must(t *testing.T, open int, edges []Edge) Group {
	t.Helper()
	g, ok := Build(leg(open), edges, plain)
	if !ok {
		t.Fatalf("leg %d has no group", open)
	}
	return g
}

// Requirements: 007/FR-004, 007/FR-019
func TestGroup(t *testing.T) {
	if _, ok := Build(leg(1), nil, plain); ok {
		t.Error("a call without links has a group")
	}
	// Two groups join, and every leg leads to the result.
	one, two := []Edge{edge(1, 2, 0), edge(2, 3, 0)}, []Edge{edge(4, 5, 0)}
	if g := must(t, 5, append(slices.Clone(one), two...)); g.ID != leg(4) || !slices.Equal(numbers(g), []int{4, 5}) {
		t.Errorf("apart: %+v", g)
	}
	all := append(slices.Concat(one, two), edge(3, 4, 0))
	for open := 1; open <= 5; open++ {
		if g := must(t, open, all); g.ID != leg(1) || !slices.Equal(numbers(g), []int{1, 2, 3, 4, 5}) || g.More {
			t.Errorf("from %d: %+v", open, g)
		}
	}
	// A link that was rejected or withdrawn divides it.
	for _, s := range []State{Rejected, Withdrawn} {
		all[1].State = s
		if g := must(t, 1, all); !slices.Equal(numbers(g), []int{1, 2}) {
			t.Errorf("%s: %+v", s, g)
		}
		if g := must(t, 5, all); g.ID != leg(3) || !slices.Equal(numbers(g), []int{3, 4, 5}) {
			t.Errorf("%s, the other part: %+v", s, g)
		}
	}
	all[1].State = Confirmed
	if g := must(t, 1, all); len(g.Legs) != 5 {
		t.Errorf("confirmed: %+v", g)
	}
	if _, ok := Build(leg(1), []Edge{{A: leg(1), B: leg(2), State: Rejected}}, plain); ok {
		t.Error("a rejected link joins")
	}
}

// How sure a leg is depends on where one looks from: a chain does not hide
// its weakest link.
//
// Requirements: 007/FR-004
func TestGroupConfidence(t *testing.T) {
	edges := []Edge{edge(1, 2, 0), edge(2, 3, 80), edge(3, 4, 0), edge(4, 5, 90), edge(1, 5, 70)}
	edges[1].Transfer = true
	want := func(open int, x ...int) {
		t.Helper()
		g := must(t, open, edges)
		var got []int
		for _, m := range g.Legs {
			got = append(got, m.Confidence)
			if (m.Kind == Deterministic) != (m.Confidence == 0) {
				t.Errorf("%+v", m)
			}
			if m.Transfer != (m.ID == leg(3)) {
				t.Errorf("transfer of %d: %v", m.Start, m.Transfer)
			}
		}
		if !slices.Equal(got, x) {
			t.Errorf("from %d: %v, want %v", open, got, x)
		}
	}
	want(1, 0, 0, 80, 80, 80)
	want(4, 80, 80, 0, 0, 90)
	want(5, 80, 80, 90, 90, 0)
}

// Requirements: 007/FR-019, 007/FR-027
func TestGroupLimitsAndReach(t *testing.T) {
	var edges []Edge
	for i := 2; i <= 200; i++ {
		edges = append(edges, edge(1, i, 0))
	}
	if g := must(t, 1, edges[:62]); len(g.Legs) != 63 || g.More {
		t.Errorf("%d legs, more %v", len(g.Legs), g.More)
	}
	first := must(t, 1, edges)
	if len(first.Legs) != MaxGroup || !first.More {
		t.Errorf("%d legs, more %v", len(first.Legs), first.More)
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 20 {
		r.Shuffle(len(edges), func(i, j int) { edges[i], edges[j] = edges[j], edges[i] })
		if g := must(t, 1, edges); !reflect.DeepEqual(g, first) {
			t.Fatal("the order of the links changes the group")
		}
	}

	// A leg out of reach joins those beyond it, and only its number is told.
	g, ok := Build(leg(3), []Edge{edge(1, 2, 0), edge(2, 3, 0), edge(3, 4, 0)}, func(id ID) Place {
		p := plain(id)
		p.Hidden, p.Expired = id == leg(1) || id == leg(2), id == leg(4)
		return p
	})
	if !ok || g.ID != leg(3) || !slices.Equal(numbers(g), []int{3}) || g.Hidden != 2 || g.Expired != 1 {
		t.Errorf("%+v", g)
	}
}

// Requirements: 007/FR-019
func TestReach(t *testing.T) {
	links := []Edge{edge(1, 2, 0), edge(2, 3, 0), edge(3, 4, 0), edge(9, 8, 0)}
	links = append(links, Edge{A: leg(1), B: leg(7), State: Rejected})
	reads := 0
	read := func(refs []Ref) (out []Edge, err error) {
		reads++
		for _, l := range links {
			if slices.ContainsFunc(refs, func(r Ref) bool { return r.ID == l.A || r.ID == l.B }) {
				out = append(out, l)
			}
		}
		return out, nil
	}
	ends := func(e Edge) (a, b Ref, joins bool) { return Ref{ID: e.A}, Ref{ID: e.B}, e.State.Joins() }
	got, open, err := Reach([]Ref{{ID: leg(4)}}, 0, read, ends)
	if err != nil || open || reads != 4 {
		t.Errorf("%d reads, %v %v", reads, open, err)
	}
	if g := must(t, 4, got); !slices.Equal(numbers(g), []int{1, 2, 3, 4}) {
		t.Errorf("%+v", g)
	}
	reads = 0
	if got, open, _ := Reach([]Ref{{ID: leg(4)}}, 2, read, ends); !open || reads != 2 || len(must(t, 4, got).Legs) != 3 {
		t.Errorf("two levels: %d reads, open %v, %v", reads, open, got)
	}
}
