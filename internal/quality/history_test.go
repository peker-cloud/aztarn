// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
)

func (v *viewer) history(t *testing.T, r Request) *History {
	t.Helper()
	if r.Identity == nil {
		r.Identity = everybody
	}
	out, err := v.Concurrency(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func on(node, in, out string) *Presence { return &Presence{Node: node, TrunkIn: in, TrunkOut: out} }

// hold has calls in progress for a time.
func (v *viewer) hold(d time.Duration, list ...*Presence) {
	for _, p := range list {
		v.Moved(nil, p)
	}
	v.pass(d)
	for _, p := range list {
		v.Moved(p, nil)
	}
}

// Requirements: 006/FR-019, 006/FR-037
func TestHistory(t *testing.T) {
	v := newViewer(t, noon)
	a, b := on("edge-a", "a", "b"), on("edge-b", "a", "")
	v.hold(30*time.Second, a)
	v.pass(17*time.Minute + 30*time.Second)
	v.hold(time.Second, a, a, b) // the most at once, for a second at 12:18
	v.pass(5*time.Minute - time.Second)
	v.hold(time.Minute, b, b) // at 12:23
	v.pass(6 * time.Minute)   // until 12:30
	day := query.RangeText{From: "2026-03-04T00:00", To: "2026-03-05T00:00"}

	for _, x := range []struct {
		step time.Duration
		at   time.Time
	}{{time.Minute, noon.Add(18 * time.Minute)}, {15 * time.Minute, noon.Add(15 * time.Minute)}, {time.Hour, noon.Add(15 * time.Minute)}, {query.Day, noon.Add(15 * time.Minute)}} {
		h := v.history(t, Request{Range: day, Step: x.step})
		if m := h.Most(0); m.Max != 3 || !m.At.Equal(x.at) || m.AtMost {
			t.Errorf("by %s: the most is %+v", x.step, m)
		}
	}
	h := v.history(t, Request{Range: day, Step: time.Hour})
	// What was not observed has no value, and what was, a zero.
	if p := h.Points[0][11]; p != (Point{}) {
		t.Errorf("before the start: %+v", p)
	}
	if p := h.Points[0][12]; p.Observed != 30*time.Minute || p.Mean != 0.085 { // 153 s of calls in 30 min
		t.Errorf("noon: %+v", p)
	}
	if h = v.history(t, Request{Range: day, Step: time.Minute}); h.Points[0][12*60+5].Observed != time.Minute || h.Points[0][12*60+5].Max != 0 {
		t.Errorf("a minute without calls: %+v", h.Points[0][12*60+5])
	}

	h = v.history(t, Request{Range: day, Step: query.Day, By: ByTrunk})
	if len(h.Groups) < 2 || h.Points[0][0].Max != 3 || h.Points[1][0].Max != 2 || !h.Exceeds {
		t.Errorf("by trunk: %+v %+v", h.Groups, h.Points)
	}
	h = v.history(t, Request{Range: day, Step: query.Day, By: ByNode})
	if len(h.Groups) != 2 || h.Points[0][0].Max != 2 || h.Points[1][0].Max != 2 || h.Points[0][0].AtMost {
		t.Errorf("by node: %+v %+v", h.Groups, h.Points)
	}

	// Limited to one node it is exact; to both, the most of each could have
	// been at different moments.
	limited := func(nodes ...string) *access.Identity {
		s, err := access.Nodes(nodes...)
		if err != nil {
			t.Fatal(err)
		}
		return &access.Identity{Scope: s}
	}
	if p := v.history(t, Request{Identity: limited("edge-a"), Range: day, Step: query.Day}).Points[0][0]; p.Max != 2 || p.AtMost {
		t.Errorf("one node: %+v", p)
	}
	if p := v.history(t, Request{Identity: limited("edge-a", "edge-b"), Range: day, Step: query.Day}).Points[0][0]; p.Max != 4 || !p.AtMost || p.Mean != 0.085 {
		t.Errorf("both nodes: %+v", p)
	}
	h = v.history(t, Request{Identity: limited("edge-a", "edge-b"), Range: day, Step: time.Minute})
	if p := h.Points[0][12*60+18]; p.Max != 3 || !p.AtMost {
		t.Errorf("both nodes in a minute: %+v", p)
	}
	if p := h.Points[0][12*60+23]; p.Max != 2 || p.AtMost {
		t.Errorf("only one of both had calls: %+v", p)
	}

	for name, r := range map[string]Request{
		"destination": {By: ByDestination}, "of a destination": {Destinations: []string{"x"}}, "two trunks": {Trunks: []string{"a", "b"}}, "two nodes": {Nodes: []string{"a", "b"}}, "two weeks": {Weeks: 2},
	} {
		r.Identity = everybody
		if _, err := v.Concurrency(t.Context(), r); !errcode.Is(err, errcode.APIRequestInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Requirements: 006/FR-019, 006/FR-021
func TestHistoryOfTheWeekBefore(t *testing.T) {
	v := newViewer(t, noon)
	a := on("edge-a", "a", "")
	v.hold(time.Minute, a, a, a)
	v.pass(10 * time.Minute)
	v.FlushAll(v.clk.Now())
	v.clk.Advance(7*query.Day - 11*time.Minute) // it did not run
	v.restart(0)
	// A minute with a restart in it has two rows, of which the most counts.
	v.hold(20*time.Second, a, a)
	v.FlushAll(v.clk.Now())
	v.restart(0)
	v.hold(20*time.Second, a)
	v.pass(4 * time.Minute)
	h := v.history(t, Request{Range: query.RangeText{From: "2026-03-11T11:00", To: "2026-03-11T13:00"}, Step: time.Hour, Weeks: 1})
	p := h.Points[0][1]
	if p.Max != 2 || p.Base == nil || p.Base.Max != 3 || !p.Base.At.Equal(noon) || p.Base.Observed < 10*time.Minute {
		t.Errorf("%+v %+v", p, p.Base)
	}
	if p := h.Points[0][0]; p.Observed != 0 || p.Base == nil || p.Base.Observed != 0 {
		t.Errorf("%+v", p)
	}
}
