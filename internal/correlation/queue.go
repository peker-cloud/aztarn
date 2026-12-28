// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
)

// TickEvery is how often legs leave and changes without a leg are taken.
const TickEvery = time.Second

// Queue feeds an Engine from many goroutines without making them wait.
type Queue struct {
	e    *Engine
	clk  clock.Clock
	legs chan *Leg

	mu sync.Mutex
	// closing are the last summaries of legs that did not fit: without them
	// the engine would believe that the calls go on.
	closing []*Leg
}

// NewQueue returns a queue of size legs.
func NewQueue(e *Engine, clk clock.Clock, size int) *Queue {
	return &Queue{e: e, clk: clk, legs: make(chan *Leg, size)}
}

// Send takes a summary, or drops it and counts it when the queue is full.
// It never waits.
func (q *Queue) Send(l *Leg) {
	select {
	case q.legs <- l:
		return
	default:
	}
	q.e.o.Count("collector_correlation_dropped_total", "queue")
	q.e.Lost(l.ID, q.clk.Now())
	if !l.Closed && !l.Discarded {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.closing) < cap(q.legs) {
		q.closing = append(q.closing, l)
	}
}

// Len is how many summaries wait.
func (q *Queue) Len() int { return len(q.legs) }

// Close ends Run once it has handled what waits. Nobody may Send after it.
func (q *Queue) Close() { close(q.legs) }

// maxBatch is the most legs handled before their changes are told.
const maxBatch = 256

// Run handles legs until Close. changed gets what each of them changed, in
// the order in which it happened.
func (q *Queue) Run(changed func([]Change)) {
	t := q.clk.NewTicker(TickEvery)
	defer t.Stop()
	take := func() {
		if c := q.e.Take(); len(c) > 0 {
			changed(c)
		}
	}
	for {
		select {
		case l, ok := <-q.legs:
			for n := 1; ok && n < maxBatch && len(q.legs) > 0; n++ {
				q.handle(l)
				l, ok = <-q.legs
			}
			if !ok {
				q.rest()
				take()
				return
			}
			q.handle(l)
			if len(q.legs) == 0 {
				q.rest()
			}
		case <-t.C():
			q.rest()
			q.e.Tick(q.clk.Now())
		}
		take()
	}
}

// rest handles the legs that closed while the queue was full.
func (q *Queue) rest() {
	q.mu.Lock()
	list := q.closing
	q.closing = nil
	q.mu.Unlock()
	for _, l := range list {
		q.handle(l)
	}
}

func (q *Queue) handle(l *Leg) {
	start := q.clk.Now()
	q.e.Handle(l, start)
	q.e.o.Took(q.clk.Now().Sub(start))
}
