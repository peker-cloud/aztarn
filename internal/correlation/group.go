// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"cmp"
	"slices"
)

// MaxGroup is the most legs of a group.
const MaxGroup = 64

// Edge is what a group needs of a link.
type Edge struct {
	A, B       ID  // A started first
	Confidence int // percent; 0 when it is deterministic
	Transfer   bool
	State      State
}

// Edge of a link.
func (l *Link) Edge() Edge {
	return Edge{A: l.A.ID, B: l.B.ID, Confidence: l.Confidence, Transfer: l.Transfer, State: l.State}
}

// Place is what whoever asks knows of a leg.
type Place struct {
	Start   int64
	Hidden  bool // it exists and this person may not see it
	Expired bool // it is not stored any more
}

// Member is a leg of a group.
type Member struct {
	ID         ID
	Start      int64
	Kind       string // how sure it is from the leg that is open
	Confidence int    // percent; 0 when it is deterministic
	Transfer   bool
}

// Group is a whole call: its legs by start. The first one gives its
// identifier.
type Group struct {
	ID      ID
	Legs    []Member
	Hidden  int
	Expired int
	More    bool // the limit was reached: there may be others
}

// sure is the confidence of a deterministic link in a path.
const sure = 100

// Build makes the group of the leg that is open from the links around it.
// It is false when no link joins that leg with another one. The order of the
// links changes nothing.
func Build(open ID, edges []Edge, place func(ID) Place) (g Group, ok bool) {
	next := map[ID][]Edge{}
	for _, e := range edges {
		if e.State.Joins() && e.A != e.B {
			next[e.A], next[e.B] = append(next[e.A], e), append(next[e.B], e)
		}
	}
	if len(next[open]) == 0 {
		return Group{}, false
	}
	// The best path to a leg is the one whose weakest link is the strongest.
	best, done, transfer := map[ID]int{open: sure}, map[ID]bool{}, map[ID]bool{}
	for len(done) < MaxGroup {
		var at ID
		top := 0
		for id, c := range best {
			if !done[id] && (c > top || c == top && string(id[:]) < string(at[:])) {
				at, top = id, c
			}
		}
		if top == 0 {
			break
		}
		done[at] = true
		for _, e := range next[at] {
			to, c := e.B, e.Confidence
			if to == at {
				to = e.A
			}
			if c == 0 {
				c = sure
			}
			best[to] = max(best[to], min(c, top))
			if e.Transfer {
				transfer[e.B] = true
			}
		}
	}
	g.More = len(best) > len(done) || len(done) == MaxGroup
	for id := range done {
		p := place(id)
		switch {
		case p.Hidden:
			g.Hidden++
			continue
		case p.Expired:
			g.Expired++
			continue
		}
		m := Member{ID: id, Start: p.Start, Kind: Deterministic, Transfer: transfer[id]}
		if best[id] < sure {
			m.Kind, m.Confidence = Probable, best[id]
		}
		g.Legs = append(g.Legs, m)
	}
	slices.SortFunc(g.Legs, func(a, b Member) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(string(a.ID[:]), string(b.ID[:])))
	})
	if len(g.Legs) > 0 {
		g.ID = g.Legs[0].ID
	}
	return g, true
}

// Reach collects the links that a leg leads to, level by level. read gives
// those of several legs at once; levels bounds how often it is called, 0 for
// until the end. open says that the last level led further.
func Reach[L any](from []Ref, levels int, read func([]Ref) ([]L, error), ends func(L) (a, b Ref, joins bool)) (links []L, open bool, err error) {
	seen := map[ID]bool{}
	for _, r := range from {
		seen[r.ID] = true
	}
	limit := MaxGroup * len(from)
	for n := 0; len(from) > 0; n++ {
		if levels > 0 && n == levels || len(seen) >= limit && n > 0 {
			return links, true, nil
		}
		found, err := read(from)
		if err != nil {
			return nil, false, err
		}
		from = nil
		for _, l := range found {
			links = append(links, l)
			a, b, joins := ends(l)
			if !joins {
				continue
			}
			for _, r := range []Ref{a, b} {
				if !seen[r.ID] && len(seen) < limit {
					seen[r.ID] = true
					from = append(from, r)
				}
			}
		}
	}
	return links, false, nil
}
