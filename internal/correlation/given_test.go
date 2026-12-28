// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"fmt"
	"testing"
	"time"
)

func (r *rig) give(g Given) []string {
	r.t.Helper()
	g.At = r.clk.Now()
	w := r.Give(&g, r.clk.Now())
	r.said = append(r.said, r.Take()...)
	if w == nil {
		return nil
	}
	r.last = w
	_, missing, _ := r.Refs(w)
	return missing
}

func twoCalls(a, b int) Given {
	return Given{Method: ByExternal, Source: "crm", CallIDs: []string{fmt.Sprintf("call-%d", a), fmt.Sprintf("call-%d", b)}}
}

func channels(key, basis string, n ...int) Given {
	g := Given{Method: ByPlatform, Source: "pbx-a", Basis: basis, Key: key}
	for _, i := range n {
		g.CallIDs = append(g.CallIDs, fmt.Sprintf("call-%d", i))
	}
	return g
}

// A leg that closed before its link was found stores its side as well.
//
// Requirements: 007/FR-004, 007/FR-030
func TestLinkWithAClosedLeg(t *testing.T) {
	r := newRig(t)
	a, b := call(1, 0, "X-CID: one"), call(2, 11, "X-CID: one")
	r.finish(a, 10)
	r.tell(b)
	r.want("the closed one", r.news(Row), "automatic of A, days 100 100")
	r.finish(b, 20)
	r.want("the other one", r.news(Row), "automatic of B, days 100 100")
}

// Requirements: 007/FR-002, 007/FR-017, 007/FR-030
func TestPairs(t *testing.T) {
	r := newRig(t)
	r.tell(call(1, 0))
	r.tell(call(2, 1))
	r.want("both known", r.give(twoCalls(1, 2)))
	r.want("both known", r.joined(1, 2), "1-2 external")
	r.news(Row, Found)
	r.want("again", r.give(twoCalls(1, 2)))
	r.want("again", r.news(Row, Found))

	// One that starts later, and in the other order.
	r.want("not known yet", r.give(twoCalls(4, 1)), "call-4")
	r.want("not known yet", r.joined(4))
	r.tell(call(4, 60))
	r.want("known now", r.joined(1, 2, 4), "1-2 external", "1-4 external")

	// One that never comes.
	r.give(twoCalls(1, 9))
	r.clk.Advance(5*time.Minute + time.Second)
	r.Tick(r.clk.Now())
	if _, _, over := r.Refs(r.last); over {
		t.Error("it ended before the storage was searched")
	}
	r.Searched(r.last, r.clk.Now())
	r.clk.Advance(5 * time.Minute)
	r.Tick(r.clk.Now())
	if _, _, over := r.Refs(r.last); !over {
		t.Error("it still waits")
	}
	r.tell(call(9, 700))
	r.want("too late", r.joined(9))
	if r.counts["collector_pairs_total unmatched"] != 1 || r.counts["collector_pairs_total linked"] != 2 {
		t.Errorf("%v", r.counts)
	}

	if s := r.Senders(); len(s) != 1 || s[0].Name != "crm" || !s[0].First.Equal(t0.Add(time.Second)) || s[0].GivenCount != (GivenCount{Linked: 2, Unmatched: 1}) {
		t.Errorf("%+v", s)
	}
	r.want("one Call-ID", r.give(Given{Method: ByExternal, CallIDs: []string{"call-1", "call-1"}}))
	if len(r.given.byCallID)+len(r.given.lists[ByExternal]) != 0 {
		t.Errorf("something still waits: %v", r.given)
	}
}

// Requirements: 007/FR-017
func TestPairOfAStoredCall(t *testing.T) {
	r := newRig(t)
	r.tell(call(2, 100))
	g := twoCalls(1, 2)
	r.want("missing", r.give(g), "call-1")
	r.Stored(Ref{ID: leg(1), CallID: "call-1", Day: 99, Start: sec(-7200)}, r.clk.Now())
	r.said = append(r.said, r.Take()...)
	r.want("links", r.joined(2), "1-2 external")
	r.want("the stored one", r.news(Row), "automatic of A, days 99 100")

	g = twoCalls(7, 8)
	r.want("none in memory", r.give(g), "call-7", "call-8")
	r.Stored(Ref{ID: leg(7), CallID: "call-7", Day: 99, Start: sec(-7200)}, r.clk.Now())
	r.Stored(Ref{ID: leg(8), CallID: "call-8", Day: 99, Start: sec(-7100)}, r.clk.Now())
	r.want("nothing by the engine", r.news(Row))
	if len(r.given.byCallID) != 0 {
		t.Error("both are known, and it still waits")
	}
}

// Requirements: 007/FR-008
func TestPlatform(t *testing.T) {
	r := newRig(t)
	r.SetPlatforms(1, false)
	// The PBX says it before the messages of the calls arrive.
	r.give(channels("1", Linkedid, 1, 2))
	r.tell(call(1, 0))
	r.tell(call(2, 1))
	r.want("linkedid", r.joined(1, 2), "1-2 platform")
	// A third channel; a call that Aztarn does not see says nothing.
	r.give(channels("1", Linkedid, 1, 2, 77))
	r.give(channels("1", Linkedid, 1, 2, 77, 3))
	r.tell(call(3, 2))
	r.want("a star", r.joined(1, 2, 3), "1-2 platform", "1-3 platform")
	// The same calls in a bridge add nothing, and others are joined.
	r.give(channels("b", Bridge, 2, 3))
	r.want("a bridge", r.joined(1, 2, 3), "1-2 platform", "1-3 platform")
	r.give(channels("c", Bridge, 3, 4))
	r.tell(call(4, 3))
	r.want("another", r.joined(1, 2, 3, 4), "1-2 platform", "1-3 platform", "3-4 platform")
	if got := r.PlatformCount("pbx-a"); got != (GivenCount{Linked: 3}) {
		t.Errorf("%+v", got)
	}
	r.give(channels("x", Bridge, 5, 6))
	r.clk.Advance(6 * time.Minute)
	r.Tick(r.clk.Now())
	if got := r.PlatformCount("pbx-a"); got != (GivenCount{Linked: 3, Unmatched: 1}) {
		t.Errorf("%+v", got)
	}
}

// Requirements: 007/FR-008, 007/FR-015
func TestOutcomeOfPlatforms(t *testing.T) {
	r := newRig(t)
	r.tell(call(1, 0))
	want := func(name string, n int, want string) {
		t.Helper()
		if got := r.outcome(n, ByPlatform); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	want("none", 1, "not_evaluated disabled")
	r.SetPlatforms(1, false)
	want("connected", 1, "none")
	r.SetPlatforms(1, true)
	want("down", 1, "not_evaluated source_down")
	r.SetPlatforms(1, false)
	want("back", 1, "not_evaluated source_down")
	r.tell(call(2, 5))
	want("a later call", 2, "none")
	r.give(channels("1", Linkedid, 1, 2))
	want("linked", 1, "linked")
	r.Set(Settings{Off: map[Method]bool{ByPlatform: true}}, 5*time.Minute, 1<<26)
	r.tell(call(3, 6))
	r.give(channels("2", Linkedid, 2, 3))
	want("off", 3, "not_evaluated disabled")
}

// Requirements: 007/FR-017
func TestGivenIsBounded(t *testing.T) {
	r := newRig(t)
	for i := range MaxGiven {
		r.give(twoCalls(2*i+100_000, 2*i+100_001))
	}
	if n := r.GivenRoom(ByExternal); n != 0 {
		t.Errorf("room for %d", n)
	}
	for i := range MaxGiven + 5 {
		r.give(channels(fmt.Sprint(i), Bridge, 2*i+100_000, 2*i+100_001))
	}
	if n := len(r.given.lists[ByPlatform]); n != MaxGiven || r.PlatformCount("pbx-a").Unmatched != 5 {
		t.Errorf("%d wait, %+v", n, r.PlatformCount("pbx-a"))
	}
	for _, w := range r.given.lists[ByExternal] {
		r.Searched(w, r.clk.Now())
	}
	r.clk.Advance(5 * time.Minute)
	r.Tick(r.clk.Now())
	if len(r.given.byCallID)+len(r.given.byKey) != 0 {
		t.Error("the memory is not free")
	}
}
