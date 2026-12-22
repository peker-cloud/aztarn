// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package writeq

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
)

// MemSink keeps written records in memory, idempotent by key. Limit
// bounds the records and keys kept (0: unbounded, for tests); beyond it
// the oldest are forgotten. It is the collector's sink until 003.
type MemSink struct {
	Limit int

	mu      sync.Mutex
	records []Record
	keys    map[string]struct{}
	order   []string
	writes  map[string]int // successful writes per key, duplicates included
	fail    error
}

// NewMemSink returns an empty sink keeping at most limit records.
func NewMemSink(limit int) *MemSink {
	return &MemSink{Limit: limit, keys: map[string]struct{}{}, writes: map[string]int{}}
}

// Write stores the records whose keys are new.
func (m *MemSink) Write(_ context.Context, batch []Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	for _, r := range batch {
		fresh := false
		for _, k := range r.Keys() {
			if m.Limit == 0 {
				m.writes[k]++
			}
			if _, ok := m.keys[k]; !ok {
				fresh = true
				m.keys[k] = struct{}{}
				m.order = append(m.order, k)
			}
		}
		if fresh {
			m.records = append(m.records, r)
		}
	}
	if m.Limit > 0 {
		if n := len(m.records) - m.Limit; n > 0 {
			m.records = append([]Record(nil), m.records[n:]...)
		}
		if n := len(m.order) - 4*m.Limit; n > 0 {
			for _, k := range m.order[:n] {
				delete(m.keys, k)
			}
			m.order = append([]string(nil), m.order[n:]...)
		}
	}
	return nil
}

// Ready fails while SetFail is set.
func (m *MemSink) Ready(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fail
}

// SetFail makes writes and Ready fail with err; nil restores them.
func (m *MemSink) SetFail(err error) {
	m.mu.Lock()
	m.fail = err
	m.mu.Unlock()
}

// Records returns the stored records.
func (m *MemSink) Records() []Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Record(nil), m.records...)
}

// Stored returns how many times key was written successfully, duplicates
// included (unbounded sinks only).
func (m *MemSink) Stored(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.writes[key]
}

// ErrInjected is the failure SlowSink injects.
var ErrInjected = errors.New("writeq: injected sink failure")

// SlowSink wraps a sink with a write latency and injected failures, for
// benchmarks and failure tests (R-13).
type SlowSink struct {
	Sink    CallSink
	Latency time.Duration
	Clock   clock.Clock
	// Fail is asked before each write; true fails it with ErrInjected.
	Fail func() bool
}

// Write waits Latency, then fails or writes through.
func (s *SlowSink) Write(ctx context.Context, batch []Record) error {
	if s.Latency > 0 {
		c := s.Clock
		if c == nil {
			c = clock.Real()
		}
		t := c.NewTimer(s.Latency)
		defer t.Stop()
		select {
		case <-t.C():
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if s.Fail != nil && s.Fail() {
		return ErrInjected
	}
	return s.Sink.Write(ctx, batch)
}

// Ready is the wrapped sink's.
func (s *SlowSink) Ready(ctx context.Context) error { return s.Sink.Ready(ctx) }
