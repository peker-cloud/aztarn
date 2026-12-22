// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package writeq

import (
	"context"
	"errors"
	"fmt"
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
