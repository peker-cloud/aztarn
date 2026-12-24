// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && integration

package collector

import (
	"bytes"
	"net"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/aggregate"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// An INVITE flood of 10 times limits.active_calls while two calls are
// established: memory stays at the level of a full call table, the two
// calls stay, their live events arrive within 2 s, and the evicted calls
// appear only in the per-minute aggregates (SC-006; search latency is
// verified with 004).
//
// Requirements: 002/FR-014, 002/FR-018
func TestCollectorFlood(t *testing.T) {
	const (
		limit = 2_000
		flood = 10 * limit
		batch = 100
	)
	e := startClose(t, nil, "limits: {active_calls: "+strconv.Itoa(limit)+"}")
	active := func() float64 { return e.rt.Metrics.Gauge("collector_active_calls").Value() }
	evicted := func(stored string) uint64 {
		return e.rt.Metrics.Counter("collector_evicted_total", stored).Value()
	}
	heap := func() uint64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	established := []string{"established-1@example.com", "established-2@example.com"}
	for _, id := range established {
		e.send(t, callMessages(id)[:3]...)
	}
	if !within(5*time.Second, func() bool { return active() == 2 }) {
		t.Fatal("calls not established")
	}
	sub, err := e.rt.Hub.Subscribe(liveQuery(t, "callid:*established*"), access.Everything())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var delays []time.Duration
	go func() {
		for ev := range sub.C {
			if ev.Type == live.HopAdded {
				mu.Lock()
				delays = append(delays, time.Since(time.Unix(0, ev.CaptureNS)))
				mu.Unlock()
			}
		}
	}()

	sent := 0
	invites := func(n int) {
		for range n / batch {
			msgs := make([]string, batch)
			for i := range msgs {
				msgs[i] = callMessages("flood-" + strconv.Itoa(sent) + "@example.com")[0]
				sent++
			}
			e.send(t, msgs...)
		}
	}
	invites(limit) // fills the table
	if !within(10*time.Second, func() bool { return evicted("false") == 2 }) {
		t.Fatalf("%v calls active, %d evicted", active(), evicted("false"))
	}
	full := heap()

	// The two calls go on over their own connection during the flood.
	other, err := net.Dial("tcp", e.conn.RemoteAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	const infos = 25
	var talking sync.WaitGroup
	talking.Go(func() {
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for n := range infos {
			<-tick.C
			for _, id := range established {
				m := strings.NewReplacer("ACK sip", "INFO sip", "1 ACK", strconv.Itoa(10+n)+" INFO", "-ACK", "-INFO"+strconv.Itoa(n)).Replace(callMessages(id)[2])
				if _, err := other.Write(bytes.Clone(hepSIP(t, closeKey, time.Now(), m))); err != nil {
					t.Error(err)
					return
				}
			}
		}
	})
	start := time.Now()
	peak := uint64(0)
	for range 10 {
		invites((flood - limit) / 10)
		peak = max(peak, heap())
		time.Sleep(400 * time.Millisecond) //aztarn:allow-sleep spreads the flood over the live window
	}
	talking.Wait()
	want := uint64(flood + len(established) - limit)
	if !within(15*time.Second, func() bool { return evicted("false") == want }) {
		t.Errorf("%d calls evicted, want %d", evicted("false"), want)
	}
	after := heap()
	t.Logf("flood of %d INVITEs in %v: live heap %d KiB with a full table, peak %d KiB, after %d KiB, RSS %d KiB", flood, time.Since(start).Round(time.Millisecond), full>>10, peak>>10, after>>10, rssBytes(t)>>10)
	// The table is full before and after, so nothing may remain of the
	// evicted calls; the peak adds what waits in the bounded inbox.
	if after > full+full/10 || peak > full+full/2 {
		t.Errorf("live heap %d KiB with a full table, peak %d KiB, %d KiB after the flood", full>>10, peak>>10, after>>10)
	}
	if active() != limit || evicted("true") != 0 {
		t.Errorf("%v calls active, %d stored evictions", active(), evicted("true"))
	}

	// Every message of the two calls reached a subscriber in time.
	// A row is refreshed at most once a second.
	var rows []*live.IndexRow
	if !within(5*time.Second, func() bool {
		rows, _ = e.rt.Hub.Query(liveQuery(t, "callid:*established* state:confirmed"), access.Everything(), 10)
		return len(rows) == 2 && rows[0].Hops == 3+infos && rows[1].Hops == 3+infos
	}) {
		t.Errorf("established calls %+v", rows)
	}
	mu.Lock()
	slices.Sort(delays)
	if len(delays) < 2 {
		t.Fatal("no live events during the flood")
	}
	p95 := delays[len(delays)*95/100]
	t.Logf("%d live events of the established calls, p95 %v, slowest %v", len(delays), p95.Round(time.Millisecond), delays[len(delays)-1].Round(time.Millisecond))
	mu.Unlock()
	if p95 > 2*time.Second {
		t.Errorf("p95 capture-to-subscriber delay %v", p95)
	}
	if !slices.ContainsFunc(e.rt.Events.Recent(0), func(ev observe.Event) bool { return ev.Type == observe.EventCapReached }) {
		t.Error("no AZ-1162 event")
	}

	// Evicted calls are in the aggregates only.
	e.stop()
	var counted uint64
	for _, r := range e.rt.Sink.Records() {
		switch r := r.(type) {
		case *writeq.CallRecord:
			if r.CloseReason != assembly.CloseShutdown {
				t.Fatalf("call %s stored with reason %s", r.CallID, r.CloseReason)
			}
		case *writeq.AggregateRows:
			for _, row := range r.Rows {
				if row.Kind == aggregate.KindOutcome && row.Name == assembly.OutcomeEvicted {
					counted += row.Count
				}
			}
		}
	}
	if counted != want {
		t.Errorf("%d evicted calls in the aggregates, want %d", counted, want)
	}
}
