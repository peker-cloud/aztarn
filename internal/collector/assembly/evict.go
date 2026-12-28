// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"container/heap"
	"fmt"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// evictClass orders calls for eviction at limits.active_calls (R-08).
type evictClass int

const (
	// evictTrying: no response beyond 100 yet. Only counted when evicted.
	evictTrying evictClass = iota
	// evictProgressed: early, failed, terminating and partial calls.
	// Stored with reason evicted.
	evictProgressed
	// evictEstablished: answered calls. A new call never evicts them;
	// only a lowered limit does, after every other call.
	evictEstablished
	evictClasses
)

func (c *Call) class() evictClass {
	switch {
	case c.State == Trying && c.FinalStatus == 0:
		return evictTrying
	case c.State == Confirmed && !c.Partial:
		return evictEstablished
	}
	return evictProgressed
}

// evictor holds every active call by class, oldest first.
type evictor struct {
	h   [evictClasses]evictHeap
	seq uint64
}

// update places a call in the heap of its current class.
func (e *evictor) update(c *Call) {
	class := c.class()
	if c.evictIdx > 0 {
		if c.evictClass == class {
			return
		}
		e.remove(c)
	} else {
		e.seq++
		c.seq = e.seq
	}
	c.evictClass = class
	heap.Push(&e.h[class], c)
}

func (e *evictor) remove(c *Call) {
	if c.evictIdx > 0 {
		heap.Remove(&e.h[c.evictClass], c.evictIdx-1)
	}
}

// next returns the call to evict, looking at classes up to last.
func (e *evictor) next(last evictClass) *Call {
	for class := range last + 1 {
		if h := e.h[class]; len(h) > 0 {
			return h[0]
		}
	}
	return nil
}

// evictHeap orders calls by creation; Call.evictIdx is the index plus one
// (0: in no heap).
type evictHeap []*Call

func (h evictHeap) Len() int           { return len(h) }
func (h evictHeap) Less(i, j int) bool { return h[i].seq < h[j].seq }
func (h evictHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].evictIdx, h[j].evictIdx = i+1, j+1
}

func (h *evictHeap) Push(x any) {
	c := x.(*Call)
	c.evictIdx = len(*h) + 1
	*h = append(*h, c)
}

func (h *evictHeap) Pop() any {
	old := *h
	c := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	c.evictIdx = 0
	return c
}

// CapEventEvery is how often a shard records AZ-1162 at most.
const CapEventEvery = time.Minute

// admit makes room for a new call. It returns false when the cap is
// reached and only established calls are left: the message is dropped.
func (s *Shard) admit(it *ingest.Item, initial bool, now time.Time) bool {
	if len(s.calls) < s.cfg.Limits.ActiveCalls {
		return true
	}
	s.capReached(now)
	if c := s.evict.next(evictProgressed); c != nil {
		s.evictCall(c, now)
		return true
	}
	s.drop(ReasonActiveCallsCap)
	if initial && s.d.Dropped != nil {
		s.d.Dropped(it)
	}
	return false
}

// shrink evicts down to a lowered limit, established calls last.
func (s *Shard) shrink(now time.Time) {
	if len(s.calls) > s.cfg.Limits.ActiveCalls {
		s.capReached(now)
	}
	for len(s.calls) > s.cfg.Limits.ActiveCalls {
		s.evictCall(s.evict.next(evictEstablished), now)
	}
}

// evictCall removes a call at the cap: a trying call is only counted, any
// other is closed with reason evicted and stored.
func (s *Shard) evictCall(c *Call, now time.Time) {
	stored := c.class() != evictTrying
	s.d.Metrics.Counter("collector_evicted_total", strconv.FormatBool(stored)).Inc()
	if stored {
		s.CloseCall(c, CloseEvicted, now)
		return
	}
	s.release(c, CloseEvicted, now)
	if s.d.Evicted != nil {
		s.d.Evicted(c)
	}
	s.announceEnd(c, CloseEvicted, now)
}

func (s *Shard) capReached(now time.Time) {
	if s.d.Events == nil || (!s.capEvent.IsZero() && now.Sub(s.capEvent) < CapEventEvery) {
		return
	}
	s.capEvent = now
	s.d.Events(observe.Event{
		Type: observe.EventCapReached, Subject: fmt.Sprintf("limits.active_calls, shard %d", s.id),
		Value: float64(len(s.calls)), Threshold: float64(s.cfg.Limits.ActiveCalls), Unit: "items", At: now,
	})
}

// release removes a call from the shard and sets its final state.
func (s *Shard) release(c *Call, reason string, now time.Time) {
	if s.calls[c.CallID] == c {
		delete(s.calls, c.CallID)
		s.active.Add(-1)
	}
	delete(s.dirty, c)
	s.timers.remove(c)
	s.looks.remove(c)
	c.look = looked{}
	if c.presence != nil {
		s.d.Moved(c.presence, nil)
		c.presence = nil
	}
	s.evict.remove(c)
	for _, ep := range c.Media {
		s.unannounce(c, ep)
	}
	s.order(c)
	c.named.set = nil // the order may be another one
	s.name(c)
	c.Outcome, c.State, c.CloseReason = c.State, Closed, reason
	c.ClosedAt = now
	for _, f := range c.Flows {
		f.Series.release()
	}
}

// announceEnd removes a released call from the live index and tells the
// live subscribers and the correlator that it ended.
func (s *Shard) announceEnd(c *Call, reason string, now time.Time) {
	row := c.Row()
	prev := s.part.Delete(row.CallUUID)
	s.publish(&live.Event{Type: live.CallClosed, CallUUID: row.CallUUID, NodeIDs: row.NodeIDs, Row: row, Prev: prev, Reason: reason, At: now})
	s.d.Correlator.Summary(s.summary(c, PhaseClose, now))
}
