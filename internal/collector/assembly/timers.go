// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import "container/heap"

// timers holds one moment per active call, rounded up to the second,
// in a min-heap (R-08). A call is moved when its moment changes and
// removed when it closes, so a closed call is never referenced from
// here. Only the shard goroutine uses it.
type timers struct{ h callHeap }

// The timers of a call: when it closes, and when it is looked at next (006
// R-07).
const (
	timerClose = iota
	timerLook
	timerKinds
)

// timer is the place of a call in one of the timers.
type timer struct {
	sec int64 // Unix seconds
	idx int   // position plus one; 0 when it is not there
}

func newTimers(kind int) *timers { return &timers{callHeap{kind: kind}} }

const nsPerSecond = int64(1_000_000_000)

// schedule sets c's moment to atNS (rounded up to the second).
func (t *timers) schedule(c *Call, atNS int64) {
	sec := (atNS + nsPerSecond - 1) / nsPerSecond
	x := &c.timers[t.h.kind]
	if x.idx > 0 {
		if x.sec != sec {
			x.sec = sec
			heap.Fix(&t.h, x.idx-1)
		}
		return
	}
	x.sec = sec
	heap.Push(&t.h, c)
}

// remove drops c's moment.
func (t *timers) remove(c *Call) {
	if i := c.timers[t.h.kind].idx; i > 0 {
		heap.Remove(&t.h, i-1)
	}
}

// due removes and passes to fn each call whose moment is at or before
// nowNS, earliest first.
func (t *timers) due(nowNS int64, fn func(*Call)) {
	now := nowNS / nsPerSecond
	for len(t.h.calls) > 0 && t.h.calls[0].timers[t.h.kind].sec <= now {
		fn(heap.Pop(&t.h).(*Call))
	}
}

// len is the number of scheduled calls.
func (t *timers) len() int { return len(t.h.calls) }

// callHeap orders calls by one of their timers.
type callHeap struct {
	kind  int
	calls []*Call
}

func (h *callHeap) Len() int { return len(h.calls) }
func (h *callHeap) Less(i, j int) bool {
	return h.calls[i].timers[h.kind].sec < h.calls[j].timers[h.kind].sec
}

func (h *callHeap) Swap(i, j int) {
	h.calls[i], h.calls[j] = h.calls[j], h.calls[i]
	h.calls[i].timers[h.kind].idx, h.calls[j].timers[h.kind].idx = i+1, j+1
}

func (h *callHeap) Push(x any) {
	c := x.(*Call)
	h.calls = append(h.calls, c)
	c.timers[h.kind].idx = len(h.calls)
}

func (h *callHeap) Pop() any {
	n := len(h.calls) - 1
	c := h.calls[n]
	h.calls[n] = nil
	h.calls = h.calls[:n]
	c.timers[h.kind].idx = 0
	return c
}
