// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package clock

import (
	"container/heap"
	"sync"
	"time"
)

// Fake is a Clock whose time moves only through Advance and AdvanceTo.
// Timers fire in deadline order, and timers with the same deadline fire in
// creation order. Callbacks run synchronously inside Advance with Now equal
// to their deadline. Fake is safe for concurrent use.
type Fake struct {
	mu   sync.Mutex
	now  time.Time
	seq  uint64
	heap fakeHeap
}

// NewFake returns a fake clock set to start.
func NewFake(start time.Time) *Fake { return &Fake{now: start} }

// Now returns the fake time.
func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// Pending returns the number of active timers and tickers.
func (f *Fake) Pending() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.heap)
}

// Next returns the deadline of the earliest active timer or ticker.
func (f *Fake) Next() (time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.heap) == 0 {
		return time.Time{}, false
	}
	return f.heap[0].when, true
}

// Advance moves time forward by d, firing every timer due on the way.
func (f *Fake) Advance(d time.Duration) {
	f.AdvanceTo(f.Now().Add(d))
}

// AdvanceTo moves time forward to t (never backwards), firing every timer
// due on the way.
func (f *Fake) AdvanceTo(t time.Time) {
	for {
		f.mu.Lock()
		if len(f.heap) == 0 || f.heap[0].when.After(t) {
			if t.After(f.now) {
				f.now = t
			}
			f.mu.Unlock()
			return
		}
		e := heap.Pop(&f.heap).(*fakeEntry)
		e.index = -1
		if e.when.After(f.now) {
			f.now = e.when
		}
		now := f.now
		fn := e.fn
		ch := e.ch
		if e.period > 0 { // ticker: schedule the next tick
			e.when = e.when.Add(e.period)
			f.seq++
			e.seq = f.seq
			heap.Push(&f.heap, e)
		}
		f.mu.Unlock()
		if fn != nil {
			fn()
		} else {
			select { // like package time: one buffered value, drop the rest
			case ch <- now:
			default:
			}
		}
	}
}

func (f *Fake) add(d time.Duration, period time.Duration, fn func()) *fakeEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	e := &fakeEntry{f: f, when: f.now.Add(d), period: period, fn: fn, seq: f.seq}
	if fn == nil {
		e.ch = make(chan time.Time, 1)
	}
	heap.Push(&f.heap, e)
	return e
}

// NewTimer returns a timer that fires after d of fake time.
func (f *Fake) NewTimer(d time.Duration) Timer { return fakeTimer{f.add(d, 0, nil)} }

// AfterFunc calls fn inside Advance once d of fake time has passed.
func (f *Fake) AfterFunc(d time.Duration, fn func()) Timer { return fakeTimer{f.add(d, 0, fn)} }

// NewTicker returns a ticker with period d of fake time.
func (f *Fake) NewTicker(d time.Duration) Ticker {
	if d <= 0 {
		panic("clock: non-positive ticker period")
	}
	return fakeTicker{f.add(d, d, nil)}
}

type fakeEntry struct {
	f      *Fake
	when   time.Time
	period time.Duration
	fn     func()
	ch     chan time.Time
	seq    uint64
	index  int
}

// stop removes e from the heap; it reports whether e was active.
func (e *fakeEntry) stop() bool {
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	if e.index < 0 {
		return false
	}
	heap.Remove(&e.f.heap, e.index)
	e.index = -1
	return true
}

func (e *fakeEntry) reset(d, period time.Duration) bool {
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	active := e.index >= 0
	if active {
		heap.Remove(&e.f.heap, e.index)
	}
	e.f.seq++
	e.seq = e.f.seq
	e.when = e.f.now.Add(d)
	e.period = period
	heap.Push(&e.f.heap, e)
	return active
}

type fakeTimer struct{ e *fakeEntry }

func (t fakeTimer) C() <-chan time.Time        { return t.e.ch }
func (t fakeTimer) Stop() bool                 { return t.e.stop() }
func (t fakeTimer) Reset(d time.Duration) bool { return t.e.reset(d, 0) }

type fakeTicker struct{ e *fakeEntry }

func (t fakeTicker) C() <-chan time.Time { return t.e.ch }
func (t fakeTicker) Stop()               { t.e.stop() }
func (t fakeTicker) Reset(d time.Duration) {
	if d <= 0 {
		panic("clock: non-positive ticker period")
	}
	t.e.reset(d, d)
}

type fakeHeap []*fakeEntry

func (h fakeHeap) Len() int { return len(h) }
func (h fakeHeap) Less(i, j int) bool {
	if h[i].when.Equal(h[j].when) {
		return h[i].seq < h[j].seq
	}
	return h[i].when.Before(h[j].when)
}

func (h fakeHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index = i
	h[j].index = j
}

func (h *fakeHeap) Push(x any) {
	e := x.(*fakeEntry)
	e.index = len(*h)
	*h = append(*h, e)
}

func (h *fakeHeap) Pop() any {
	old := *h
	n := len(old)
	e := old[n-1]
	old[n-1] = nil
	*h = old[:n-1]
	return e
}
