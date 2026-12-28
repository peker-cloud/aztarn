// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"fmt"
	"testing"
	"time"
)

// Requirements: 007/FR-014, 007/FR-021
func TestValueOfTooManyLegs(t *testing.T) {
	r := newRig(t)
	for i := range MaxGroup {
		r.tell(call(i+1, float64(i), "X-CID: 0"))
	}
	if n := len(r.joined(1)); n != MaxGroup-1 {
		t.Fatalf("%d links", n)
	}
	// Another method found one of them, and a person confirmed another one.
	r.join(r.legs[leg(2)], r.legs[leg(1)].ref(), Evidence{Method: ByExternal, Source: "pbx"}, 0, false, r.clk.Now())
	r.Review(leg(1), leg(3), Confirmed, nil)
	last := call(MaxGroup+1, 64, "X-CID: 0")
	last.Trunk = "carrier-a"
	r.said = nil
	r.tell(last)
	r.want("what is left", r.joined(1), "1-2 external", "1-3 header")
	r.want("told once", r.news(SetAside), "X-CID 0 many_legs")
	if n := r.counts["collector_links_withdrawn_total header"]; n != MaxGroup-3 {
		t.Errorf("%d withdrawn", n)
	}
	if o := r.outcome(MaxGroup+1, ByHeader) + ", " + r.outcome(5, ByHeader) + ", " + r.outcome(3, ByHeader); o != "not_evaluated shared_value, not_evaluated shared_value, linked" {
		t.Error(o)
	}
	v := r.SetAside()
	if len(v) != 1 || v[0].Trunk != "carrier-a" || v[0].First.ID != leg(1) || !v[0].Since.Equal(r.clk.Now()) || r.Stats().SetAside != 1 {
		t.Errorf("%+v", v)
	}
}

// Requirements: 007/FR-014
func TestValueThatReturns(t *testing.T) {
	for _, c := range []struct {
		after float64
		want  string
	}{{4, "[1-2 header] 0"}, {5, "[1-2 header] 0"}, {6, "[] 1"}} {
		r := newRig(t)
		a := call(1, 0, "X-CID: 0")
		r.tell(a)
		r.finish(a, 10)
		r.tell(call(2, 10+c.after, "X-CID: 0"))
		if got := fmt.Sprint(r.joined(1, 2), len(r.SetAside())); got != c.want {
			t.Errorf("%v s after: %s, want %s", c.after, got, c.want)
		}
	}

	// While one of the legs goes on, the call goes on.
	r := newRig(t)
	a, b := call(1, 0, "X-CID: 7"), call(2, 1, "X-CID: 7")
	r.tell(a)
	r.tell(b)
	r.finish(b, 5)
	r.tell(call(3, 60, "X-CID: 7"))
	r.want("a second carrier, a minute later", r.joined(1), "1-2 header", "1-3 header")
}

// Equipment with one call every two minutes that always writes the same.
//
// Requirements: 007/FR-014
func TestValueThatNeverChanges(t *testing.T) {
	r := newRig(t)
	for i := range 40 {
		start := float64(i) * 120
		a, b := call(2*i+1, start, "X-CID: 0"), call(2*i+2, start+0.1, "X-CID: 0")
		r.tell(a)
		r.tell(b)
		r.finish(a, start+30)
		r.finish(b, start+30)
		r.Tick(r.clk.Now())
		want := 0
		if i == 0 {
			want = 1 // nobody can know yet
		}
		if n := len(r.joined(2*i+1, 2*i+2)); n != want {
			t.Fatalf("call %d: %d links", i, n)
		}
	}
	if s := withdrawnFor(r); s != SharedValue {
		t.Errorf("withdrawn for %q", s)
	}
	r.want("withdrawn", r.news(Gone), "1-2 header")
	if v := r.SetAside(); len(v) != 1 || v[0].Reason != Returned {
		t.Errorf("%+v", v)
	}

	// It is forgotten a day after it was last seen, not after it was set
	// aside.
	r.clk.Advance(23 * time.Hour)
	r.tell(call(200, r.clk.Now().Sub(t0).Seconds(), "X-CID: 0"))
	r.clk.Advance(23 * time.Hour)
	r.Tick(r.clk.Now())
	if len(r.SetAside()) != 1 {
		t.Error("forgotten while it is still seen")
	}
	r.clk.Advance(time.Hour)
	r.Tick(r.clk.Now())
	if len(r.SetAside()) != 0 || r.Stats().SetAside != 0 {
		t.Error("kept for longer than a day")
	}
}

// The first leg and its links left the memory: whoever stores them gets the
// leg to which they all go.
//
// Requirements: 007/FR-014
func TestValueWhoseLegsAreStored(t *testing.T) {
	r := newRig(t)
	a, b := call(1, 0, "X-CID: 0"), call(2, 1, "X-CID: 0")
	a.Day = 99
	r.tell(a)
	r.tell(b)
	r.finish(a, 10)
	r.finish(b, 10)
	r.clk.Advance(10 * time.Minute)
	r.Tick(r.clk.Now())
	r.said = nil
	r.tell(call(3, 700, "X-CID: 0"))
	if len(r.said) != 1 || r.said[0].Kind != SetAside || r.said[0].Value.First.ID != a.ID || r.said[0].Value.First.Day != 99 {
		t.Errorf("%+v", r.said)
	}
	if r.Known(a.ID, b.ID) {
		t.Error("the memory still has the link")
	}
}

// Requirements: 007/FR-021
func TestValuesAreBounded(t *testing.T) {
	s := newValues()
	for i := range maxSeen + 10 {
		s.get("X-CID", fmt.Sprint(i), t0)
	}
	if len(s.byKey) != maxSeen || s.order.Len() != maxSeen || s.byKey["x-cid\x009"] != nil || s.byKey["x-cid\x0010"] == nil {
		t.Errorf("%d values", len(s.byKey))
	}
	if per := s.bytes / maxSeen; per > 200 {
		t.Errorf("%d bytes each", per)
	}
	s.expire(t0.Add(valueLife))
	if len(s.byKey) != 0 || s.bytes != 0 {
		t.Errorf("%d values, %d bytes after a day", len(s.byKey), s.bytes)
	}
}
