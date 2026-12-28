// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// evictEnv records what the shard stores, only counts and drops.
type evictEnv struct {
	*env
	stored, counted []string
	dropped         int
	events          []observe.Event
}

func newEvictEnv(t *testing.T, limit int) *evictEnv {
	e := &evictEnv{env: newEnv(t)}
	e.sh.cfg.Limits.ActiveCalls = limit
	e.sh.d.Closed = func(c *Call) { e.stored = append(e.stored, c.CallID+":"+c.CloseReason) }
	e.sh.d.Evicted = func(c *Call) { e.counted = append(e.counted, c.CallID+":"+c.Result()) }
	e.sh.d.Dropped = func(*ingest.Item) { e.dropped++ }
	e.sh.d.Events = func(ev observe.Event) { e.events = append(e.events, ev) }
	return e
}

func (e *evictEnv) start(id string) {
	e.send("a", 0, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "f", callID: id})
}

func (e *evictEnv) reply(id string, status int) {
	e.send("a", 10, bob, alice, msg{status: status, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t", callID: id})
}

func (e *evictEnv) evicted(stored string) uint64 {
	return e.reg.Counter("collector_evicted_total", stored).Value()
}

func (e *evictEnv) active() []string {
	var ids []string
	for _, c := range e.sh.Calls() {
		ids = append(ids, c.CallID)
	}
	slices.Sort(ids)
	return ids
}

func equal(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

// At the cap a new INVITE evicts trying calls first (only counted), then
// calls that progressed (stored), oldest first; established calls stay.
//
// Requirements: 002/FR-014
func TestEvictionOrder(t *testing.T) {
	e := newEvictEnv(t, 5)
	e.start("established")
	e.reply("established", 200)
	e.start("early-1")
	e.start("early-2")
	e.reply("early-2", 180) // progressed first, but is younger
	e.reply("early-1", 180)
	e.start("trying-1")
	e.start("trying-2")
	e.env.events()

	e.start("new-1")
	equal(t, "counted", e.counted, "trying-1:evicted")
	equal(t, "stored", e.stored)
	evs := e.env.events()
	if len(evs) != 2 || evs[0].Type != live.CallClosed || evs[0].Reason != CloseEvicted || evs[1].Type != live.CallStarted {
		t.Errorf("live events %+v", evs)
	}
	if last := e.sums.got[len(e.sums.got)-2]; last.Phase != PhaseClose || last.Leg.CallID != "trying-1" || !last.Leg.Discarded {
		t.Errorf("correlation summary %+v", last)
	}

	e.start("new-2")
	equal(t, "counted", e.counted, "trying-1:evicted", "trying-2:evicted")
	e.reply("new-1", 180)
	e.reply("new-2", 180)
	e.start("new-3")
	equal(t, "stored", e.stored, "early-1:evicted")
	e.reply("new-3", 200)
	e.start("new-4")
	equal(t, "stored", e.stored, "early-1:evicted", "early-2:evicted")
	equal(t, "active", e.active(), "established", "new-1", "new-2", "new-3", "new-4")

	if e.evicted("false") != 2 || e.evicted("true") != 2 || e.drops(ReasonActiveCallsCap) != 0 || e.dropped != 0 {
		t.Errorf("evicted %d counted, %d stored; %d drops", e.evicted("false"), e.evicted("true"), e.drops(ReasonActiveCallsCap))
	}
	if n := e.reg.Counter("collector_calls_closed_total", CloseEvicted).Value(); n != 2 {
		t.Errorf("%d closes with reason evicted; calls only counted are no closed calls", n)
	}
	if e.sh.timers.len() != 5 || e.reg.Gauge("collector_active_calls").Value() != 5 {
		t.Errorf("%d timers, gauge %v", e.sh.timers.len(), e.reg.Gauge("collector_active_calls").Value())
	}
}

// With only established calls, a new INVITE is dropped and counted.
// Partial calls are not established: nothing proved an answer.
//
// Requirements: 002/FR-014
func TestNothingEvictable(t *testing.T) {
	e := newEvictEnv(t, 2)
	for _, id := range []string{"a", "b"} {
		e.start(id)
		e.reply(id, 200)
	}
	e.start("c")
	equal(t, "active", e.active(), "a", "b")
	if e.drops(ReasonActiveCallsCap) != 1 || e.dropped != 1 || len(e.stored)+len(e.counted) != 0 {
		t.Errorf("%d drops, %d dropped, stored %v, counted %v", e.drops(ReasonActiveCallsCap), e.dropped, e.stored, e.counted)
	}
	// An in-dialog request of an unknown call is a drop, not a call start.
	e.send("a", 0, alice, bob, msg{req: "INFO", cseq: 5, branch: "9", fromTag: "f", toTag: "t", callID: "d"})
	if e.drops(ReasonActiveCallsCap) != 2 || e.dropped != 1 {
		t.Errorf("%d drops, %d dropped", e.drops(ReasonActiveCallsCap), e.dropped)
	}

	p := newEvictEnv(t, 1)
	p.send("a", 0, alice, bob, msg{req: "INFO", cseq: 5, branch: "9", fromTag: "f", toTag: "t", callID: "partial"})
	p.start("new")
	equal(t, "stored", p.stored, "partial:evicted")
}

// A challenged call saw a final response: it progressed, also while its
// second INVITE is trying.
//
// Requirements: 002/FR-014
func TestChallengedCallProgressed(t *testing.T) {
	e := newEvictEnv(t, 2)
	e.start("challenged")
	e.reply("challenged", 401)
	e.send("a", 20, alice, bob, msg{req: "INVITE", cseq: 2, branch: "2", fromTag: "f", callID: "challenged"})
	e.start("trying")
	e.start("new")
	equal(t, "counted", e.counted, "trying:evicted")
	equal(t, "stored", e.stored)
}

// AZ-1162 is recorded when the cap is reached, at most once a minute.
//
// Requirements: 002/FR-010, 002/FR-014
func TestCapEvent(t *testing.T) {
	e := newEvictEnv(t, 3)
	for i := range 3 {
		e.start("c" + strconv.Itoa(i))
	}
	if len(e.events) != 0 {
		t.Fatalf("event below the cap: %+v", e.events)
	}
	for i := range 20 {
		e.start("d" + strconv.Itoa(i))
	}
	if len(e.events) != 1 {
		t.Fatalf("%d events", len(e.events))
	}
	ev := e.events[0]
	if ev.Type.Code().ID() != "AZ-1162" || ev.Subject != "limits.active_calls, shard 0" || ev.Value != 3 || ev.Threshold != 3 {
		t.Errorf("event %+v", ev)
	}
	e.clk.Advance(time.Minute)
	e.start("e")
	if len(e.events) != 2 {
		t.Errorf("%d events after a minute", len(e.events))
	}
}

// Lowering limits.active_calls evicts down to the new cap in the same
// order; established calls go last. New timeouts apply to open calls.
//
// Requirements: 002/FR-014, 002/FR-031
func TestReloadLowersCap(t *testing.T) {
	e := newEvictEnv(t, 10)
	for _, id := range []string{"est-1", "est-2", "est-3"} {
		e.start(id)
		e.reply(id, 200)
	}
	e.start("early")
	e.reply("early", 180)
	e.start("trying")
	cfg := e.sh.cfg
	cfg.Limits.ActiveCalls = 2
	e.sh.apply(cfg)
	equal(t, "counted", e.counted, "trying:evicted")
	equal(t, "stored", e.stored, "early:evicted", "est-1:evicted")
	equal(t, "active", e.active(), "est-2", "est-3")

	cfg.Timeouts.NoMedia = 10 * time.Second
	e.sh.apply(cfg)
	e.advance(12 * time.Second)
	if e.sh.Len() != 0 {
		t.Errorf("%d calls open after the shorter no_media timeout", e.sh.Len())
	}
}

// A call that was only counted is not a stored call: its later messages
// start a partial call instead of a late addition.
//
// Requirements: 002/FR-012, 002/FR-014
func TestEvictedTryingNotLate(t *testing.T) {
	e := newEvictEnv(t, 1)
	late := &recLate{}
	e.sh.d.Late = late
	e.start("trying")
	e.start("early")
	e.reply("early", 180)
	e.start("new")
	equal(t, "late index", late.closed, "early")
}
