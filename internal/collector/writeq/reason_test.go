// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package writeq

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

type namedError string

func (e namedError) Error() string  { return "sink: " + string(e) }
func (e namedError) Reason() string { return string(e) }

type errSink struct{ err error }

func (s *errSink) Write(context.Context, []Record) error { return s.err }
func (s *errSink) Ready(context.Context) error           { return s.err }

// The event and the retry counter tell why a batch was not written.
//
// Requirements: 003/FR-024
func TestFailureReason(t *testing.T) {
	for _, c := range []struct {
		err    error
		reason string
		counts bool
	}{
		{fmt.Errorf("write: %w", namedError("unavailable")), "unavailable", true},
		{namedError("paused"), "paused", true},
		{errors.New("a value the storage refused"), "refused", false},
	} {
		reg := metrics.New()
		var evs []observe.Event
		q := New(&errSink{c.err}, Options{MaxBytes: 1 << 20, Clock: clock.NewFake(t0), Metrics: reg, Events: func(e observe.Event) { evs = append(evs, e) }})
		q.Push(call(1))
		batch, _ := q.peek(true)
		for range 2 {
			if q.write(t.Context(), batch) {
				t.Fatal("written")
			}
		}
		if c.reason == "paused" { // a pause is not a failure
			if len(evs) != 0 || q.Failing() {
				t.Errorf("paused: failing %v, events %+v", q.Failing(), evs)
			}
			evs = []observe.Event{{Reason: c.reason, Detail: c.err.Error()}}
		}
		if len(evs) != 1 || evs[0].Reason != c.reason || evs[0].Detail != c.err.Error() {
			t.Errorf("%v: events %+v", c.err, evs)
		}
		if !c.counts {
			continue
		}
		if n := reg.Counter("collector_storage_retries_total", c.reason).Value(); n != 2 {
			t.Errorf("%s: %d retries counted", c.reason, n)
		}
	}
}

// Requirements: 003/FR-024
func TestBytesPerCall(t *testing.T) {
	var w sizeWindow
	for range callWindow {
		w.add(100)
	}
	if got := w.add(100 + callWindow); got != 101 {
		t.Errorf("average %v, want 101: the oldest call leaves the window", got)
	}
	reg := metrics.New()
	q := New(NewMemSink(10), Options{MaxBytes: 1 << 20, Clock: clock.NewFake(t0), Metrics: reg})
	q.Push(call(1))
	q.Push(&AggregateRows{Rows: make([]AggregateRow, 3)})
	batch, _ := q.peek(true)
	if !q.write(t.Context(), batch) {
		t.Fatal("not written")
	}
	if got := reg.Gauge("collector_storage_bytes_per_call").Value(); got != float64(call(1).Size()) {
		t.Errorf("gauge %v, want %d", got, call(1).Size())
	}
}

// pausedSink refuses writes while it is paused.
type pausedSink struct {
	paused atomic.Bool
	tries  chan struct{}
	stored chan int
}

func (s *pausedSink) Write(_ context.Context, r []Record) error {
	if s.paused.Load() {
		s.tries <- struct{}{}
		return namedError("paused")
	}
	s.stored <- len(r)
	return nil
}
func (s *pausedSink) Ready(context.Context) error { return nil }

// A paused queue tries again every PauseRetry, without a growing delay, so
// that writes resume within a minute; at a stop it does not wait.
//
// Requirements: 003/FR-012
func TestPause(t *testing.T) {
	clk := clock.NewFake(t0)
	s := &pausedSink{tries: make(chan struct{}), stored: make(chan int)}
	s.paused.Store(true)
	reg := metrics.New()
	q := New(s, Options{MaxBytes: 1 << 20, Batch: 1, Clock: clk, Metrics: reg})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); q.Run(ctx) }()
	q.Push(call(1))
	<-s.tries
	for i := range 8 {
		for clk.Pending() == 0 {
			runtime.Gosched()
		}
		if i == 7 {
			s.paused.Store(false)
		}
		clk.Advance(PauseRetry)
		if i < 7 {
			<-s.tries
		}
	}
	if n := <-s.stored; n != 1 || q.Failing() {
		t.Errorf("%d records stored, failing %v", n, q.Failing())
	}
	cancel()
	<-done

	s = &pausedSink{tries: make(chan struct{}, 1)}
	s.paused.Store(true)
	q = New(s, Options{MaxBytes: 1 << 20, Batch: 1, Clock: clk, Metrics: reg})
	q.Push(call(1))
	if n := q.Drain(t.Context()); n != 1 {
		t.Errorf("%d records dropped at the stop, want 1", n)
	}
}
