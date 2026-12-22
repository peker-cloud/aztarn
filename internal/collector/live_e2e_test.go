// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/golden"
)

// liveRun feeds a golden case's batches (produced by the 001 pipeline, as
// the golden stage does) to the runtime's router at their capture pace on
// a fake clock, drives each shard in the test goroutine (deterministic, no
// sleeping), and returns what a subscriber received.
func liveRun(t *testing.T, caseDir string) (*Runtime, *goldenstage.Replay, []live.Event) {
	t.Helper()
	c, err := golden.LoadCase(caseDir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := goldenstage.Load(c)
	if err != nil {
		t.Fatal(err)
	}
	cfg, path := testConfig(t, "")
	clk := clock.NewFake(time.Unix(0, r.Start))
	rt, err := New(cfg, path, io.Discard, clk)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := rt.Hub.Subscribe(live.Filter{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []live.Event
	drain := func() {
		for i := range rt.Router.Shards() {
			for rt.Router.InboxLen(i) > 0 {
				rt.Shards[i].Handle(<-rt.Router.Inbox(i))
			}
		}
		for {
			select {
			case e := <-sub.C:
				got = append(got, e)
			default:
				return
			}
		}
	}
	nextTick := clk.Now().Add(assembly.TickEvery)
	advance := func(to time.Time) {
		for !nextTick.After(to) {
			clk.AdvanceTo(nextTick)
			drain()
			for _, sh := range rt.Shards {
				sh.Tick(nextTick)
			}
			drain()
			nextTick = nextTick.Add(assembly.TickEvery)
		}
		if to.After(clk.Now()) {
			clk.AdvanceTo(to)
		}
	}
	ctx := context.Background()
	for _, in := range r.Inputs {
		advance(time.Unix(0, in.At))
		if in.Clock != nil {
			rt.Corrector.Measured(in.Clock.Node, clk.Now(), in.Clock.OffsetNS)
			continue
		}
		if err := rt.Router.Route(ctx, *in.Item); err != nil {
			if _, refused := errors.AsType[*ingest.Refused](err); !refused {
				t.Fatal(err)
			}
		}
		drain()
	}
	advance(clk.Now().Add(3 * time.Second))
	return rt, r, got
}

// Requirements: 002/FR-018, 002/FR-019
func TestCollectorLive(t *testing.T) {
	rt, r, got := liveRun(t, "../../testdata/golden/cancel-race")
	if len(got) == 0 || got[0].Type != live.CallStarted {
		t.Fatalf("events %+v", got)
	}
	// call_started within 1 s of the INVITE (the first input of the case).
	if d := got[0].At.Sub(time.Unix(0, r.Start)); d > time.Second {
		t.Errorf("call_started after %v", d)
	}
	var delays []time.Duration
	perCall := map[string][]time.Time{}
	for _, e := range got {
		if e.Type == live.HopAdded {
			for _, h := range e.Hops {
				delays = append(delays, e.At.Sub(h.CorrectedAt))
			}
			perCall[e.CallUUID] = append(perCall[e.CallUUID], e.At)
		}
	}
	if len(delays) == 0 {
		t.Fatal("no hop_added events")
	}
	slices.Sort(delays)
	if p95 := delays[len(delays)*95/100]; p95 > 2*time.Second {
		t.Errorf("p95 capture-to-subscriber delay %v", p95)
	}
	for id, ts := range perCall {
		for i := 1; i < len(ts); i++ {
			if ts[i].Sub(ts[i-1]) < time.Second {
				t.Errorf("call %s: two hop_added events %v apart", id, ts[i].Sub(ts[i-1]))
			}
		}
	}
	rows, more := rt.Hub.Query(live.Filter{Text: "racx@"}, nil, 0)
	if len(rows) != 1 || more || rows[0].State != live.Terminating {
		t.Errorf("live index: %+v", rows)
	}
}

// Requirements: 002/FR-007, 002/FR-009, 002/FR-018
func TestCollectorMultiNode(t *testing.T) {
	rt, _, got := liveRun(t, "../../testdata/golden/two-node-skew-40ms")
	starts := 0
	for _, e := range got {
		if e.Type == live.CallStarted {
			starts++
		}
	}
	if starts != 1 {
		t.Errorf("%d call_started events for one call seen on two nodes", starts)
	}
	rows, _ := rt.Hub.Query(live.Filter{NodeIDs: []string{"node-b"}}, nil, 0)
	if len(rows) != 1 || !slices.Equal(rows[0].NodeIDs, []string{"node-a", "node-b"}) {
		t.Fatalf("rows %+v", rows)
	}
	var calls int
	for _, sh := range rt.Shards {
		for _, c := range sh.Calls() {
			calls++
			for i := 1; i < len(c.Hops); i++ {
				if c.Hops[i].Seq != c.Hops[i-1].Seq+1 {
					t.Errorf("seq not dense at %d", i)
				}
			}
			merged := 0
			for _, h := range c.Hops {
				if len(h.Observations) > 1 {
					merged++
				}
			}
			if merged == 0 || c.OrderConflict {
				t.Errorf("merged %d, conflict %v", merged, c.OrderConflict)
			}
		}
	}
	if calls != 1 {
		t.Errorf("%d calls", calls)
	}
	if rec, ok := rt.Corrector.Get("node-b"); !ok || rec.OffsetNS != 40*int64(time.Millisecond) {
		t.Errorf("node-b offset %+v", rec)
	}
}
