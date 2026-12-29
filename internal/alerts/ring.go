// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"math"
	"time"

	"github.com/peker-cloud/aztarn/internal/quality"
)

// slotsOfWindow is how many slots a window has at most (R-02).
const slotsOfWindow = 20

// shape says what a ring keeps.
type shape struct {
	width  time.Duration // of a slot
	slots  int64         // of a window, without the one that fills
	parts  int           // 1, or 2 with the window before
	counts int           // numbers of each slot
	scale  *quality.Scale
}

// shapeOf divides a window. A slot has at least one interval.
func shapeOf(window, interval time.Duration, before bool, counts int, scale *quality.Scale) shape {
	s := shape{width: max(window/slotsOfWindow, interval), parts: 1, counts: counts, scale: scale}
	s.slots = int64((window + s.width - 1) / s.width)
	if before {
		s.parts = 2
	}
	return s
}

func (s *shape) bins() int {
	if s.scale == nil {
		return 0
	}
	return s.scale.Len()
}

// kept is how many slots a ring has: those of its windows, and the one that
// fills.
func (s *shape) kept() int64 { return s.slots*int64(s.parts) + 1 }

// ringOverhead approximates the headers of a ring and its name.
const ringOverhead = 320

// bytes is what a ring takes.
func (s *shape) bytes() int64 {
	return ringOverhead + (s.kept()+int64(s.parts))*int64(8*s.counts+4*s.bins()) + 16*s.kept()
}

// part has the sums of a window.
type part struct {
	counts []int64
	bins   []int32
}

// ring keeps the numbers of one object by slot, and their running sum, so that
// a look at the window does not add them again.
type ring struct {
	at    int64   // number of the slot that fills
	last  int64   // of the last slot with a call
	sums  [2]part // the window, and the one before
	slots []int64
	bins  []int32
	from  []int64 // earliest start of the calls of a slot, unix nanoseconds
	to    []int64 // latest end
}

func newRing(s *shape, at int64) *ring {
	n := s.kept()
	r := &ring{at: at, last: at, slots: make([]int64, n*int64(s.counts)), bins: make([]int32, n*int64(s.bins())), from: make([]int64, n), to: make([]int64, n)}
	for i := range s.parts {
		r.sums[i] = part{make([]int64, s.counts), make([]int32, s.bins())}
	}
	for i := range r.from {
		r.from[i] = math.MaxInt64
	}
	return r
}

// slot returns where the numbers of a slot are.
func (r *ring) slot(s *shape, at int64) (counts []int64, bins []int32, i int64) {
	i = at % s.kept()
	c, b := int64(s.counts), int64(s.bins())
	return r.slots[i*c : (i+1)*c], r.bins[i*b : (i+1)*b], i
}

// move adds a slot to a sum, times 1 or -1.
func (p *part) move(counts []int64, bins []int32, times int64) {
	for i, n := range counts {
		p.counts[i] += times * n
	}
	for i, n := range bins {
		p.bins[i] += int32(times) * n
	}
}

// advance moves the time to a slot. What leaves the window goes to the one
// before, when there is one, and what leaves that one is forgotten.
func (r *ring) advance(s *shape, to int64) {
	if to-r.at >= s.kept() { // nothing is left
		for i := range r.sums[:s.parts] {
			clear(r.sums[i].counts)
			clear(r.sums[i].bins)
		}
		clear(r.slots)
		clear(r.bins)
		clear(r.to)
		for i := range r.from {
			r.from[i] = math.MaxInt64
		}
		r.at = to
		return
	}
	for r.at < to {
		r.at++
		for i := range s.parts { // the last slot of each part, before this step
			counts, bins, _ := r.slot(s, r.at-1-s.slots*int64(i+1)+s.kept())
			r.sums[i].move(counts, bins, -1)
			if i+1 < s.parts {
				r.sums[i+1].move(counts, bins, 1)
			}
		}
		counts, bins, i := r.slot(s, r.at)
		clear(counts)
		clear(bins)
		r.from[i], r.to[i] = math.MaxInt64, 0
	}
}

// add counts a call in a slot. at can be of before, up to a window; older ones
// are not counted.
func (r *ring) add(s *shape, at int64, counts []int64, bin int, from, to int64) {
	at = min(at, r.at)
	if r.at-at > s.slots || at < 0 {
		return
	}
	c, b, i := r.slot(s, at)
	for j, n := range counts {
		c[j] += n
		r.sums[0].counts[j] += n
	}
	if bin >= 0 && len(b) > 0 {
		b[bin]++
		r.sums[0].bins[bin]++
	}
	r.from[i], r.to[i] = min(r.from[i], from), max(r.to[i], to)
	r.last = r.at
}

// span returns the earliest start and the latest end of the calls in the
// window, and when its first slot with calls begins; ok is false without any.
func (r *ring) span(s *shape) (from, to int64, ok bool) {
	from = math.MaxInt64
	for i := range s.slots + 1 {
		if at := r.at - i; at >= 0 {
			_, _, j := r.slot(s, at)
			from, to = min(from, r.from[j]), max(to, r.to[j])
		}
	}
	return from, to, from != math.MaxInt64
}

// percentile is that of quality.Distribution over the bins of a sum.
func (p *part) percentile(scale *quality.Scale, percent int) (value float64, of int64) {
	for _, n := range p.bins {
		of += int64(n)
	}
	if of <= 0 {
		return 0, 0
	}
	need, n := (of*int64(percent)+99)/100, int64(0)
	for i, x := range p.bins {
		if n += int64(x); n >= need {
			return scale.Middle(i), of
		}
	}
	return scale.Middle(len(p.bins) - 1), of
}
