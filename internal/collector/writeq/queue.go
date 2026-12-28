// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package writeq

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// Writer timing (contracts/call-sink.md).
const (
	Linger         = time.Second      // a partial batch waits at most this long
	BackoffMin     = time.Second      // first retry delay
	BackoffMax     = 30 * time.Second // longest retry delay
	AttemptTimeout = 30 * time.Second // deadline of one Write
	PauseRetry     = 5 * time.Second  // delay while the storage pauses writes
	eventEvery     = time.Minute      // at most one write_queue_full event per period
)

// Drop reasons of the queue (collector_drops_total).
const (
	ReasonQueueFull       = "write_queue_full"
	ReasonShutdownTimeout = "shutdown_timeout"
)

// Options configure a queue.
type Options struct {
	MaxBytes int64 // writeq.max_bytes
	Batch    int   // writeq.batch, at most 500
	Clock    clock.Clock
	Metrics  *metrics.Registry
	// Events receives write_queue_full and sink_failing; may be nil.
	Events func(observe.Event)
}

// compactMin is the number of calls from which an empty queue makes its
// indexes again: a map keeps its peak size.
const compactMin = 4096

type entry struct {
	seq  uint64
	r    Record
	size int64
	at   time.Time
}

// Queue holds records until one writer goroutine stores them, in order,
// in batches. It is bounded by encoded bytes: when full, the oldest
// records are dropped (R-13).
type Queue struct {
	sink atomic.Pointer[sinkBox]
	clk  clock.Clock
	reg  *metrics.Registry
	evs  func(observe.Event)

	mu        sync.Mutex
	items     []entry           // seq grows by one from entry to entry
	calls     map[UUID]uint64   // seq of the record of each waiting call
	late      map[UUID][]uint64 // seqs of its waiting late additions
	quality   map[*QualityRows]struct{}
	indexed   int // most calls indexed since the maps were made
	bytes     int64
	max       int64
	batch     int
	seq       uint64
	lastEvent time.Time

	wake    chan struct{}
	failing atomic.Bool
	paused  bool // the last write was refused by the disk limit; writer goroutine only
	sizes   sizeWindow
	gauge   *metrics.Gauge
}

// New returns a queue in front of sink.
func New(sink CallSink, o Options) *Queue {
	if o.Clock == nil {
		o.Clock = clock.Real()
	}
	if o.Metrics == nil {
		o.Metrics = metrics.New()
	}
	q := &Queue{clk: o.Clock, reg: o.Metrics, evs: o.Events, wake: make(chan struct{}, 1), calls: map[UUID]uint64{}, late: map[UUID][]uint64{}, quality: map[*QualityRows]struct{}{}}
	q.SetSink(sink)
	q.gauge = q.reg.Gauge("collector_write_queue_bytes")
	q.SetLimits(o.MaxBytes, o.Batch)
	return q
}

type sinkBox struct{ CallSink }

// SetSink replaces the sink; the next write uses it.
func (q *Queue) SetSink(s CallSink) { q.sink.Store(&sinkBox{s}) }

// SetLimits changes writeq.max_bytes and writeq.batch (SIGHUP).
func (q *Queue) SetLimits(maxBytes int64, batch int) {
	if batch <= 0 || batch > 500 {
		batch = 500
	}
	q.mu.Lock()
	q.max, q.batch = maxBytes, batch
	q.mu.Unlock()
}

// Push queues r, dropping the oldest records while it does not fit.
func (q *Queue) Push(r Record) {
	size := int64(r.Size())
	now := q.clk.Now()
	q.mu.Lock()
	dropped := 0
	for len(q.items) > 0 && q.bytes+size > q.max {
		q.removeHead()
		dropped++
	}
	q.seq++
	q.items = append(q.items, entry{seq: q.seq, r: r, size: size, at: now})
	switch r := r.(type) {
	case *CallRecord:
		q.calls[r.UUID] = q.seq
	case *LateAddition:
		q.late[r.CallUUID] = append(q.late[r.CallUUID], q.seq)
	case *QualityRows:
		q.quality[r] = struct{}{}
	}
	q.bytes += size
	q.indexed = max(q.indexed, len(q.calls))
	bytes, maxB := q.bytes, q.max
	event := dropped > 0 && now.Sub(q.lastEvent) >= eventEvery
	if event {
		q.lastEvent = now
	}
	q.mu.Unlock()
	q.gauge.Set(float64(bytes))
	if dropped > 0 {
		q.reg.Counter("collector_drops_total", ReasonQueueFull).Add(uint64(dropped))
		if event && q.evs != nil {
			q.evs(observe.Event{Type: observe.EventWriteQueueFull, Subject: "writeq", Value: float64(bytes), Threshold: float64(maxB), Unit: "bytes", At: now})
		}
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// removeHead removes the oldest entry; q.mu is held.
func (q *Queue) removeHead() {
	e := q.items[0]
	switch r := e.r.(type) {
	case *CallRecord:
		if q.calls[r.UUID] == e.seq {
			delete(q.calls, r.UUID)
		}
	case *LateAddition: // the oldest one of its call
		if l := q.late[r.CallUUID]; len(l) > 1 {
			q.late[r.CallUUID] = l[1:]
		} else {
			delete(q.late, r.CallUUID)
		}
	case *QualityRows:
		delete(q.quality, r)
	}
	q.bytes -= e.size
	q.items[0] = entry{}
	q.items = q.items[1:]
}

// Find returns the record of a call that waits to be stored, nil without
// one, and its waiting late additions. A record leaves the queue only after
// it was committed, so a reader that does not find it here can find it in
// the storage. The records must not be changed.
func (q *Queue) Find(id UUID) (*CallRecord, []*LateAddition) {
	q.mu.Lock()
	defer q.mu.Unlock()
	at := func(seq uint64) Record { return q.items[seq-q.items[0].seq].r }
	var c *CallRecord
	if seq, ok := q.calls[id]; ok {
		c = at(seq).(*CallRecord)
	}
	var late []*LateAddition
	for _, seq := range q.late[id] {
		late = append(late, at(seq).(*LateAddition))
	}
	return c, late
}

// Waits reports whether rows are in the queue. They leave it only after they
// were committed, or when they are dropped.
func (q *Queue) Waits(r *QualityRows) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, ok := q.quality[r]
	return ok
}

// Len returns the number of queued records.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// Fill returns the queued bytes as a fraction of writeq.max_bytes.
func (q *Queue) Fill() float64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.max <= 0 {
		return 0
	}
	return float64(q.bytes) / float64(q.max)
}

// Failing reports whether the last write attempt failed.
func (q *Queue) Failing() bool { return q.failing.Load() }

// Ready reports whether the sink can take writes: the last attempt did
// not fail and the sink says it is ready.
func (q *Queue) Ready(ctx context.Context) error {
	if q.failing.Load() {
		return errSinkFailing
	}
	return q.sink.Load().Ready(ctx)
}

type sinkError string

func (e sinkError) Error() string { return string(e) }

const errSinkFailing = sinkError("writeq: the last write failed")

// peek returns the head batch and whether it is due: full, older than
// Linger, or force.
func (q *Queue) peek(force bool) ([]entry, time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return nil, -1
	}
	n := min(len(q.items), q.batch)
	if !force && n < q.batch {
		if wait := Linger - q.clk.Now().Sub(q.items[0].at); wait > 0 {
			return nil, wait
		}
	}
	return append([]entry(nil), q.items[:n]...), 0
}

// done removes the written entries still at the head (some may have been
// dropped while the batch was written).
func (q *Queue) done(last uint64) {
	q.mu.Lock()
	for len(q.items) > 0 && q.items[0].seq <= last {
		q.removeHead()
	}
	if len(q.items) == 0 {
		q.items = nil // let the backing array go
		if q.indexed > compactMin {
			q.calls, q.late, q.indexed = map[UUID]uint64{}, map[UUID][]uint64{}, 0
		}
	}
	bytes := q.bytes
	q.mu.Unlock()
	q.gauge.Set(float64(bytes))
}

// Run writes batches until ctx ends. A failed batch is retried with
// backoff from 1 s to 30 s; records keep queuing meanwhile.
func (q *Queue) Run(ctx context.Context) {
	backoff := BackoffMin
	for {
		batch, wait := q.peek(false)
		if batch == nil {
			if !q.sleep(ctx, wait, true) {
				return
			}
			continue
		}
		if q.write(ctx, batch) {
			backoff = BackoffMin
			continue
		}
		if q.paused {
			// The storage answers at once and says when space is back.
			backoff = BackoffMin
			if !q.sleep(ctx, PauseRetry, false) {
				return
			}
			continue
		}
		if !q.sleep(ctx, backoff, false) {
			return
		}
		backoff = min(2*backoff, BackoffMax)
	}
}

// sleep waits d, or until a record is queued when wakeable (d < 0 waits
// only for that); a retry backoff is not cut short by new records. It
// reports false when ctx ended.
func (q *Queue) sleep(ctx context.Context, d time.Duration, wakeable bool) bool {
	var tc <-chan time.Time
	if d >= 0 {
		t := q.clk.NewTimer(d)
		defer t.Stop()
		tc = t.C()
	}
	var wake <-chan struct{}
	if wakeable {
		wake = q.wake
	}
	select {
	case <-ctx.Done():
		return false
	case <-wake:
		return true
	case <-tc:
		return true
	}
}

func (q *Queue) write(ctx context.Context, batch []entry) bool {
	recs := make([]Record, len(batch))
	for i := range batch {
		recs[i] = batch[i].r
	}
	actx, cancel := context.WithTimeout(ctx, AttemptTimeout)
	start := q.clk.Now()
	err := q.sink.Load().Write(actx, recs)
	cancel()
	elapsed := q.clk.Now().Sub(start).Seconds()
	if err != nil && ctx.Err() != nil {
		return false // stopped during the write: Drain writes the batch again
	}
	q.paused = err != nil && failReason(err) == reasonPaused
	if q.paused { // a pause is not a failure of the sink (003 R-10)
		q.failing.Store(false)
		q.reg.Counter("collector_storage_retries_total", reasonPaused).Inc()
		return false
	}
	if err != nil {
		q.reg.Histogram("collector_write_seconds", "error").Observe(elapsed)
		reason := failReason(err)
		if reason == reasonUnavailable {
			q.reg.Counter("collector_storage_retries_total", reason).Inc()
		}
		if !q.failing.Swap(true) && q.evs != nil {
			q.evs(observe.Event{Type: observe.EventSinkFailing, Subject: "sink", Value: 1, Reason: reason, Detail: err.Error(), At: q.clk.Now()})
		}
		return false
	}
	q.reg.Histogram("collector_write_seconds", "ok").Observe(elapsed)
	q.reg.Histogram("collector_write_batch_records").Observe(float64(len(batch)))
	q.failing.Store(false)
	for i := range recs {
		if c, ok := recs[i].(*CallRecord); ok {
			q.reg.Gauge("collector_storage_bytes_per_call").Set(q.sizes.add(c.Size()))
		}
	}
	q.done(batch[len(batch)-1].seq)
	return true
}

// Reasons a batch is written again (collector_storage_retries_total) or an
// event names; the sink counts duplicate itself.
const (
	reasonUnavailable = "unavailable"
	reasonPaused      = "paused"
	reasonRefused     = "refused" // the storage answered with an error
)

// failReason reads the reason that errors of the storage interface name.
func failReason(err error) string {
	if r, ok := errors.AsType[interface {
		error
		Reason() string
	}](err); ok {
		return r.Reason()
	}
	return reasonRefused
}

// callWindow is the number of calls in collector_storage_bytes_per_call.
const callWindow = 10_000

// sizeWindow averages the sizes of the last callWindow calls. Only the
// writer goroutine uses it.
type sizeWindow struct {
	sizes []int32
	next  int
	sum   int64
}

func (w *sizeWindow) add(n int) float64 {
	if len(w.sizes) < callWindow {
		w.sizes = append(w.sizes, 0)
	}
	w.sum += int64(n) - int64(w.sizes[w.next])
	w.sizes[w.next] = int32(n)
	w.next = (w.next + 1) % callWindow
	return float64(w.sum) / float64(len(w.sizes))
}

// Drain writes what is queued until it is empty or ctx ends, without
// waiting for full batches; records left, at the end or because the disk
// limit pauses writes, are dropped and counted
// (shutdown_timeout). It returns the number dropped. Run must have
// returned.
func (q *Queue) Drain(ctx context.Context) int {
	backoff := BackoffMin
	for {
		batch, _ := q.peek(true)
		if batch == nil {
			return 0
		}
		if q.write(ctx, batch) {
			backoff = BackoffMin
			continue
		}
		if q.paused {
			break // the limits are no longer measured during a stop
		}
		if !q.sleep(ctx, backoff, false) {
			break
		}
		backoff = min(2*backoff, BackoffMax)
	}
	q.mu.Lock()
	n := len(q.items)
	q.items, q.bytes = nil, 0
	clear(q.calls)
	clear(q.late)
	q.mu.Unlock()
	q.gauge.Set(0)
	if n > 0 {
		q.reg.Counter("collector_drops_total", ReasonShutdownTimeout).Add(uint64(n))
	}
	return n
}
