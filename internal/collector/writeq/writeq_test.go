// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package writeq

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

var t0 = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// recSink records each Write call; fail decides its result.
type recSink struct {
	mu      sync.Mutex
	batches [][]Record
	at      []time.Time
	clk     clock.Clock
	fail    func(n int) bool // n counts calls from 1
	inner   *MemSink
}

func (s *recSink) Write(ctx context.Context, b []Record) error {
	s.mu.Lock()
	s.batches = append(s.batches, b)
	s.at = append(s.at, s.clk.Now())
	n := len(s.batches)
	s.mu.Unlock()
	if s.inner != nil {
		_ = s.inner.Write(ctx, b) // durable even when the answer is lost
	}
	if s.fail != nil && s.fail(n) {
		return ErrInjected
	}
	return nil
}

func (s *recSink) Ready(context.Context) error { return nil }

func (s *recSink) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.batches)
}

func call(i int) *CallRecord {
	r := &CallRecord{CallID: "c", Detail: make([]byte, 487)} // 1000 bytes with the overhead
	r.UUID[0], r.UUID[1] = byte(i), byte(i>>8)
	return r
}

type fixture struct {
	q      *Queue
	clk    *clock.Fake
	reg    *metrics.Registry
	sink   *recSink
	events []observe.Event
	cancel context.CancelFunc
	done   chan struct{}
}

func newFixture(t *testing.T, maxBytes int64, fail func(int) bool) *fixture {
	f := &fixture{clk: clock.NewFake(t0), reg: metrics.New(), done: make(chan struct{})}
	f.sink = &recSink{clk: f.clk, fail: fail, inner: NewMemSink(0)}
	f.q = New(f.sink, Options{MaxBytes: maxBytes, Batch: 500, Clock: f.clk, Metrics: f.reg, Events: func(e observe.Event) { f.events = append(f.events, e) }})
	return f
}

func (f *fixture) run() {
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	go func() { f.q.Run(ctx); close(f.done) }()
}

func (f *fixture) stop() { f.cancel(); <-f.done }

// settle waits until the writer is blocked on a timer or has written
// everything.
func (f *fixture) settle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for f.clk.Pending() == 0 && f.q.Len() > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("writer not waiting: %d calls, %d queued", f.sink.calls(), f.q.Len())
		}
		time.Sleep(time.Millisecond) //aztarn:allow-sleep polls a goroutine blocked on the fake clock
	}
}

// Requirements: 002/FR-015, 002/FR-016
func TestBatches(t *testing.T) {
	f := newFixture(t, 1<<30, nil)
	for i := range 1200 {
		f.q.Push(call(i))
	}
	f.run()
	defer f.stop()
	f.settle(t)
	if n := f.sink.calls(); n != 2 || len(f.sink.batches[0]) != 500 || len(f.sink.batches[1]) != 500 {
		t.Fatalf("%d full batches", n)
	}
	// The last 200 wait at most 1 s.
	f.clk.Advance(Linger - time.Millisecond)
	f.settle(t)
	if f.sink.calls() != 2 {
		t.Fatal("partial batch written before 1 s")
	}
	f.clk.Advance(time.Millisecond)
	f.settle(t)
	if f.sink.calls() != 3 || len(f.sink.batches[2]) != 200 || f.q.Len() != 0 {
		t.Fatalf("last batch: %d calls, %d left", f.sink.calls(), f.q.Len())
	}
	// Queue order is kept.
	if f.sink.batches[0][0].(*CallRecord).UUID[0] != 0 || f.sink.batches[2][199].(*CallRecord).UUID != call(1199).UUID {
		t.Error("batches out of order")
	}
	if f.reg.Gauge("collector_write_queue_bytes").Value() != 0 {
		t.Error("queue bytes gauge not back to 0")
	}
}

// Requirements: 002/FR-015
func TestRetryBackoff(t *testing.T) {
	f := newFixture(t, 1<<30, func(n int) bool { return n <= 3 })
	for i := range 500 {
		f.q.Push(call(i))
	}
	f.run()
	defer f.stop()
	for i, wait := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		f.settle(t)
		if f.sink.calls() != i+1 || !f.q.Failing() {
			t.Fatalf("attempt %d: %d calls, failing %v", i+1, f.sink.calls(), f.q.Failing())
		}
		f.clk.Advance(wait - time.Millisecond)
		f.settle(t)
		if f.sink.calls() != i+1 {
			t.Fatalf("retry %d before %v", i+1, wait)
		}
		f.clk.Advance(time.Millisecond)
	}
	f.settle(t)
	if f.sink.calls() != 4 || f.q.Failing() || f.q.Len() != 0 {
		t.Fatalf("after recovery: %d calls, failing %v, %d left", f.sink.calls(), f.q.Failing(), f.q.Len())
	}
	if len(f.events) != 1 || f.events[0].Type != observe.EventSinkFailing {
		t.Errorf("events %+v", f.events)
	}
	if f.q.Ready(context.Background()) != nil {
		t.Error("not ready after recovery")
	}
}

// Requirements: 002/FR-015
func TestDropOldest(t *testing.T) {
	f := newFixture(t, 10_000, nil) // ten records
	for i := range 25 {
		f.q.Push(call(i))
	}
	if f.q.Len() != 10 || f.q.Fill() != 1 {
		t.Fatalf("%d queued, fill %v", f.q.Len(), f.q.Fill())
	}
	if n := f.reg.Counter("collector_drops_total", ReasonQueueFull).Value(); n != 15 {
		t.Errorf("%d drops", n)
	}
	// One AZ-1161 event per minute, not one per drop.
	if len(f.events) != 1 || f.events[0].Type != observe.EventWriteQueueFull || f.events[0].Type.Code().ID() != "AZ-1161" {
		t.Errorf("events %+v", f.events)
	}
	f.clk.Advance(time.Minute)
	f.q.Push(call(25))
	if len(f.events) != 2 {
		t.Errorf("%d events after a minute", len(f.events))
	}
	f.run()
	defer f.stop()
	f.settle(t)
	f.clk.Advance(Linger)
	f.settle(t)
	got := f.sink.batches[0]
	if len(got) != 10 || got[0].(*CallRecord).UUID != call(16).UUID {
		t.Errorf("kept the wrong records: %d, first %v", len(got), got[0].(*CallRecord).UUID)
	}
}

// Writes that are durable but answered with an error are retried; the
// sink's idempotency keeps exactly one stored record per call UUID.
//
// Requirements: 002/FR-015, 002/FR-016
func TestExactlyOnce(t *testing.T) {
	f := newFixture(t, 1<<30, func(n int) bool { return n%2 == 1 })
	for i := range 1500 {
		f.q.Push(call(i))
	}
	f.run()
	defer f.stop()
	for f.q.Len() > 0 {
		f.settle(t)
		f.clk.Advance(BackoffMax)
	}
	recs := f.sink.inner.Records()
	if len(recs) != 1500 {
		t.Fatalf("%d records stored", len(recs))
	}
	seen := map[UUID]bool{}
	for _, r := range recs {
		u := r.(*CallRecord).UUID
		if seen[u] {
			t.Fatalf("call %v stored twice", u)
		}
		seen[u] = true
	}
	if f.sink.calls() <= 3 {
		t.Error("no retries happened")
	}
}

// Requirements: 002/FR-030
func TestDrain(t *testing.T) {
	f := newFixture(t, 1<<30, nil)
	for i := range 700 {
		f.q.Push(call(i))
	}
	if n := f.q.Drain(context.Background()); n != 0 || f.sink.calls() != 2 || len(f.sink.batches[1]) != 200 {
		t.Fatalf("drain: %d dropped, %d calls", n, f.sink.calls())
	}

	down := newFixture(t, 1<<30, func(int) bool { return true })
	for i := range 30 {
		down.q.Push(call(i))
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int)
	go func() { done <- down.q.Drain(ctx) }()
	down.settle(t)
	cancel()
	if n := <-done; n != 30 {
		t.Fatalf("%d dropped", n)
	}
	if n := down.reg.Counter("collector_drops_total", ReasonShutdownTimeout).Value(); n != 30 || down.q.Len() != 0 {
		t.Errorf("counted %d, %d left", n, down.q.Len())
	}
}

// Requirements: 002/FR-015
func TestSinks(t *testing.T) {
	m := NewMemSink(2)
	ctx := context.Background()
	for i := range 3 {
		_ = m.Write(ctx, []Record{call(i), call(i)})
	}
	if recs := m.Records(); len(recs) != 2 || recs[0].(*CallRecord).UUID != call(1).UUID {
		t.Errorf("bounded memsink kept %d", len(recs))
	}
	m.SetFail(errors.New("down"))
	if m.Write(ctx, []Record{call(9)}) == nil || m.Ready(ctx) == nil {
		t.Error("SetFail ignored")
	}
	agg := &AggregateRows{Rows: []AggregateRow{{RowID: "a"}, {RowID: "b"}}}
	late := &LateAddition{}
	if len(agg.Keys()) != 2 || late.Keys()[0] == call(0).Keys()[0] {
		t.Error("record keys")
	}
	clk := clock.NewFake(t0)
	s := &SlowSink{Sink: NewMemSink(0), Latency: time.Second, Clock: clk, Fail: func() bool { return true }}
	res := make(chan error)
	go func() { res <- s.Write(ctx, []Record{call(1)}) }()
	for clk.Pending() == 0 {
		time.Sleep(time.Millisecond) //aztarn:allow-sleep waits for the sink to block on the fake clock
	}
	clk.Advance(time.Second)
	if err := <-res; !errors.Is(err, ErrInjected) {
		t.Errorf("slow sink: %v", err)
	}
}

// stopSink blocks its first write until the writer is stopped.
type stopSink struct {
	*MemSink
	entered chan struct{}
	once    sync.Once
}

func (s *stopSink) Write(ctx context.Context, batch []Record) error {
	first := false
	s.once.Do(func() { first = true })
	if first {
		close(s.entered)
		<-ctx.Done()
		return ctx.Err()
	}
	return s.MemSink.Write(ctx, batch)
}

// A write interrupted by the stop is no sink failure; the drain writes the
// batch once.
//
// Requirements: 002/FR-030
func TestStopDuringWrite(t *testing.T) {
	sink := &stopSink{MemSink: NewMemSink(0), entered: make(chan struct{})}
	var events []observe.Event
	q := New(sink, Options{MaxBytes: 1 << 30, Batch: 1, Clock: clock.Real(), Metrics: metrics.New(), Events: func(e observe.Event) { events = append(events, e) }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); q.Run(ctx) }()
	q.Push(call(1))
	<-sink.entered
	cancel()
	<-done
	if len(events) != 0 || q.Failing() {
		t.Errorf("stop reported as a sink failure: %+v", events)
	}
	if n := q.Drain(context.Background()); n != 0 || len(sink.Records()) != 1 {
		t.Errorf("%d dropped, %d written", n, len(sink.Records()))
	}
}

// The queue bound covers the summary fields and the new record types.
//
// Requirements: 003/FR-002, 003/FR-026
func TestRecordSizes(t *testing.T) {
	long := string(make([]byte, 1000))
	small, big := &CallRecord{CallID: "c"}, &CallRecord{CallID: "c", FromURI: &long, UserAgents: []string{long}, Overflow: map[string]uint64{"X": 1}}
	if small.Size() < 500 || big.Size()-small.Size() < 2000 {
		t.Errorf("sizes %d and %d", small.Size(), big.Size())
	}
	tx := &NonInviteTx{UUID: UUID{1}, FromURI: &long, Detail: make([]byte, 100)}
	if tx.Size() < 1100 || len(tx.Keys()) != 1 || tx.Keys()[0] != "tx:"+tx.UUID.String() {
		t.Errorf("transaction: %d %v", tx.Size(), tx.Keys())
	}
}

// A waiting call is found with its late additions until it is committed,
// also after records were dropped.
//
// Requirements: 004/FR-020
func TestFind(t *testing.T) {
	f := newFixture(t, 10_000, nil)
	add := func(i, n int) *LateAddition {
		return &LateAddition{UUID: UUID{byte(n), 1}, CallUUID: call(i).UUID, Detail: []byte{byte(n)}}
	}
	check := func(when string, i int, want bool, late ...byte) {
		t.Helper()
		c, l := f.q.Find(call(i).UUID)
		if (c != nil) != want || c != nil && c.UUID != call(i).UUID {
			t.Errorf("%s: call %d found: %t", when, i, c != nil)
		}
		var got []byte
		for _, a := range l {
			got = append(got, a.Detail[0])
		}
		if string(got) != string(late) {
			t.Errorf("%s: call %d has additions %v, want %v", when, i, got, late)
		}
	}
	check("empty", 1, false)
	f.q.Push(call(1))
	f.q.Push(add(1, 1))
	f.q.Push(call(2))
	f.q.Push(add(1, 2))
	f.q.Push(add(9, 3)) // its call was stored before
	check("queued", 1, true, 1, 2)
	check("queued", 2, true)
	check("queued", 9, false, 3)
	for i := 10; i < 18; i++ { // the oldest record does not fit any more
		f.q.Push(call(i))
	}
	check("dropped", 1, false, 1, 2)
	check("dropped", 2, true)
	check("dropped", 17, true)
	for f.q.Len() > 1 {
		f.q.mu.Lock()
		f.q.removeHead()
		f.q.mu.Unlock()
	}
	check("one left", 17, true)
	if n := f.q.Drain(t.Context()); n != 0 {
		t.Fatal(n)
	}
	check("stored", 17, false)
	if len(f.q.calls)+len(f.q.late) != 0 {
		t.Errorf("still indexed: %v %v", f.q.calls, f.q.late)
	}
}

// Requirements: 006/FR-034
func TestWaits(t *testing.T) {
	f := newFixture(t, 1<<30, func(n int) bool { return n == 1 })
	rows := &QualityRows{Rows: []QualityRow{{}}}
	if f.q.Waits(rows) {
		t.Error("rows that were not pushed wait")
	}
	f.q.Push(rows)
	f.run()
	for f.sink.calls() == 0 || f.q.Len() > 0 {
		f.settle(t)
		if f.sink.calls() < 2 && !f.q.Waits(rows) {
			t.Fatal("rows do not wait, and were not stored")
		}
		f.clk.Advance(Linger)
	}
	f.stop()
	if f.q.Waits(rows) {
		t.Error("rows wait after they were stored")
	}
}
