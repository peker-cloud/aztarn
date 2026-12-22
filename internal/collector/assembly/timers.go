// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import "container/heap"

// timers holds one deadline per active call, rounded up to the second,
// in a min-heap (R-08). A call is moved when its deadline changes and
// removed when it closes, so a closed call is never referenced from
// here. Only the shard goroutine uses it.
type timers struct{ h callHeap }

func newTimers() *timers { return &timers{} }

const nsPerSecond = int64(1_000_000_000)

// schedule sets c's deadline to atNS (rounded up to the second).
func (t *timers) schedule(c *Call, atNS int64) {
	sec := (atNS + nsPerSecond - 1) / nsPerSecond
	if c.timerIdx > 0 {
		if c.timerSec != sec {
			c.timerSec = sec
			heap.Fix(&t.h, c.timerIdx-1)
		}
		return
	}
	c.timerSec = sec
	heap.Push(&t.h, c)
}

// remove drops c's deadline.
func (t *timers) remove(c *Call) {
	if c.timerIdx > 0 {
		heap.Remove(&t.h, c.timerIdx-1)
	}
}

// due removes and passes to fn each call whose deadline is at or before
// nowNS, earliest first.
func (t *timers) due(nowNS int64, fn func(*Call)) {
	now := nowNS / nsPerSecond
	for len(t.h) > 0 && t.h[0].timerSec <= now {
		fn(heap.Pop(&t.h).(*Call))
	}
}

// len is the number of scheduled calls.
func (t *timers) len() int { return len(t.h) }

// callHeap orders calls by deadline; Call.timerIdx is the index plus one
// (0: not scheduled).
type callHeap []*Call

func (h callHeap) Len() int           { return len(h) }
func (h callHeap) Less(i, j int) bool { return h[i].timerSec < h[j].timerSec }
func (h callHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].timerIdx, h[j].timerIdx = i+1, j+1
}

func (h *callHeap) Push(x any) {
	c := x.(*Call)
	c.timerIdx = len(*h) + 1
	*h = append(*h, c)
}

func (h *callHeap) Pop() any {
	old := *h
	c := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	c.timerIdx = 0
	return c
}
