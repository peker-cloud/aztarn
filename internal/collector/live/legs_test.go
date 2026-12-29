// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package live

import (
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/query"
)

// links joins calls by their number. Those of node-b have an even one.
type links struct {
	n    uint64
	with map[byte][]byte
}

func (l *links) Version() uint64 { return l.n }

func (l *links) join(a, b byte) {
	l.n++
	l.with[a], l.with[b] = append(l.with[a], b), append(l.with[b], a)
}

func (l *links) Reached(from []correlation.ID) []correlation.ID {
	out := slices.Clone(from)
	for i := 0; i < len(out); i++ {
		for _, o := range l.with[out[i][15]] {
			if id := (correlation.ID{15: o}); !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

func (l *links) Sizes(legs []correlation.ID, allow func(access.Places) bool) map[correlation.ID]correlation.Size {
	out := map[correlation.ID]correlation.Size{}
	for _, id := range legs {
		s := correlation.Size{}
		for _, o := range l.Reached([]correlation.ID{id}) {
			if allow(access.Places{Nodes: []string{[]string{"node-b", "node-a"}[o[15]%2]}}) {
				s.Legs++
			}
		}
		if s.Legs > 1 {
			out[id] = s
		}
	}
	return out
}

func number(n byte) string { return correlation.ID{15: n}.String() }

// A leg that is linked while the calls go on joins those who follow the whole
// call, and leaves them when the link is taken back.
//
// Requirements: 007/FR-006, 007/FR-025, 007/FR-027
func TestFollowAWholeCall(t *testing.T) {
	ix, l := NewIndex(1), &links{with: map[byte][]byte{}}
	h := NewHub(10, 16, ix, nil, now)
	h.SetLegs(l)
	for n := byte(1); n <= 4; n++ {
		ix.Part(0).Put(row(number(n), []string{"node-b", "node-a"}[n%2]))
	}
	follow := func(s access.Scope, text string) (*query.Query, *Subscription) {
		q, err := parse(t, text).WithLegs(func(call string) ([]string, error) { return []string{call}, nil })
		if err != nil {
			t.Fatal(err)
		}
		sub, err := h.Subscribe(q, s)
		if err != nil {
			t.Fatal(err)
		}
		return q, sub
	}
	link := func(a, b byte, state string) {
		for _, x := range [][2]byte{{a, b}, {b, a}} {
			r, _, _ := ix.Find(number(x[0]))
			h.Publish(&Event{Type: CallLinked, CallUUID: r.CallUUID, Row: r, Prev: r, Linked: &Linked{Other: number(x[1]), State: state, Places: access.Places{Nodes: []string{[]string{"node-b", "node-a"}[x[1]%2]}}}})
		}
	}
	said := func(s *Subscription) string {
		var out []string
		for _, d := range drain(s) {
			text := string(d.Type) + " " + d.CallUUID[35:]
			if d.Left {
				text += " left"
			}
			out = append(out, text)
		}
		return strings.Join(out, ", ")
	}
	q, all := follow(access.Everything(), "group:"+number(1))
	_, one := follow(only(t, "node-a"), "group:"+number(1))
	_, without := follow(access.Everything(), "-group:"+number(1))
	l.join(2, 3) // before anybody of the group knows
	link(2, 3, "automatic")
	if s := said(all); s != "" {
		t.Errorf("another call: %s", s)
	}
	said(without)
	l.join(1, 2)
	link(1, 2, "automatic")
	if s := said(all); s != "call_started 2, call_started 3, call_linked 1, call_linked 2" {
		t.Errorf("linked: %s", s)
	}
	if s := said(one); s != "call_started 3" {
		t.Errorf("one node: %s", s)
	}
	if s := said(without); s != "counters_updated 2 left, counters_updated 3 left" {
		t.Errorf("the others: %s", s)
	}
	if rows, _ := h.Query(q, access.Everything(), 0); len(rows) != 3 {
		t.Errorf("%d rows", len(rows))
	}
	if s := h.Sizes([]*IndexRow{row(number(1), "node-a"), row(number(4), "node-b"), row("c1", "node-a")}, only(t, "node-a")); len(s) != 1 || s[number(1)].Legs != 2 {
		t.Errorf("sizes: %+v", s)
	}
	l.with = map[byte][]byte{2: {3}, 3: {2}}
	link(1, 2, "withdrawn")
	if s := said(all); s != "counters_updated 2 left, counters_updated 3 left, call_linked 1" {
		t.Errorf("withdrawn: %s", s)
	}
	// Without memory of the links nothing changes.
	if n := NewHub(1, 1, ix, nil, now); n.Linked() != 0 || n.Sizes([]*IndexRow{row(number(1), "node-a")}, access.Everything()) != nil {
		t.Error("a hub without links")
	}
}

// Requirements: 007/FR-025
func TestLinksBetweenResolvingAndFollowing(t *testing.T) {
	ix, l := NewIndex(1), &links{with: map[byte][]byte{1: {2}, 2: {1}}}
	h := NewHub(10, 16, ix, nil, now)
	h.SetLegs(l)
	q, _ := parse(t, "group:"+number(1)).WithLegs(func(call string) ([]string, error) { return []string{call}, nil })
	if _, err := h.Subscribe(q, access.Everything()); err != nil || !q.Legs()[0].Has(number(2)) {
		t.Errorf("%v %v", err, q.Legs()[0].All())
	}
	hidden, _ := parse(t, "group:"+number(1)).WithLegs(func(string) ([]string, error) { return nil, nil })
	if _, err := h.Subscribe(hidden, access.Everything()); err != nil || len(hidden.Legs()[0].All()) != 0 {
		t.Error("a call out of reach shows its legs")
	}
}
