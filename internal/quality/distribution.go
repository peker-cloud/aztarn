// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"math"
	"slices"
	"sort"
)

// growth is how much wider each range of a distribution is than the one
// before it. The middle of a range is at most 9.6 % away from any value in it.
const growth = 1.2

// Scale divides the values of a measurement into ranges, the same ones in
// every installation, so that distributions can always be added.
type Scale struct {
	low  []float64 // where each range begins
	high float64   // where the last one ends
	zero bool      // the first range only has the value 0
	step float64   // ranges of the same width around low; 0: growing ones
}

func growing(first, high float64, n int, zero bool) *Scale {
	s := &Scale{high: high, zero: zero}
	if zero {
		s.low = append(s.low, 0)
	}
	for v := first; len(s.low) < n; v *= growth {
		s.low = append(s.low, v)
	}
	return s
}

func even(first, step float64, n int) *Scale {
	s := &Scale{step: step}
	for i := range n {
		s.low = append(s.low, first+float64(i)*step-step/2)
	}
	s.high = s.low[n-1] + step
	return s
}

// Scales of the distributions (R-12).
var (
	SetupScale  = growing(10, 10*math.Pow(growth, 51), 51, false)   // milliseconds
	JitterScale = growing(0.1, 0.1*math.Pow(growth, 51), 51, false) // milliseconds
	LossScale   = growing(0.01, 100, 52, true)                      // percent
	MOSScale    = even(1, 0.1, 41)                                  // 1.0 to 5.0
)

// Len is the number of ranges.
func (s *Scale) Len() int { return len(s.low) }

// Position returns the range of a value. The first and last ones also take
// what is outside of the scale.
func (s *Scale) Position(v float64) int {
	if s.zero && v > 0 && v < s.low[1] {
		return 1
	}
	return max(sort.Search(len(s.low), func(i int) bool { return s.low[i] > v })-1, 0)
}

// Range returns where a range begins and ends.
func (s *Scale) Range(i int) (from, to float64) {
	switch {
	case s.zero && i == 0:
		return 0, 0
	case i == len(s.low)-1:
		return s.low[i], s.high
	}
	return s.low[i], s.low[i+1]
}

// Middle is the value that stands for a range.
func (s *Scale) Middle(i int) float64 {
	from, to := s.Range(i)
	if s.step != 0 {
		return math.Round((from+to)/2/s.step) / math.Round(1/s.step)
	}
	return math.Sqrt(from * to)
}

// Bin is how many values a range has.
type Bin struct {
	At int
	N  int64
}

// Distribution counts values by range, ordered and without empty ones. A
// difference can have negative counts.
type Distribution []Bin

// Count adds n values to a range.
func (d *Distribution) Count(at int, n int64) {
	i, ok := slices.BinarySearchFunc(*d, at, func(b Bin, at int) int { return b.At - at })
	switch {
	case !ok && n != 0:
		*d = slices.Insert(*d, i, Bin{at, n})
	case ok && (*d)[i].N+n == 0:
		*d = slices.Delete(*d, i, i+1)
	case ok:
		(*d)[i].N += n
	}
}

// Add adds another distribution, times: 1, or -1 to take it away.
func (d *Distribution) Add(o Distribution, times int64) {
	for _, b := range o {
		d.Count(b.At, times*b.N)
	}
}

// Total is how many values there are.
func (d Distribution) Total() (n int64) {
	for _, b := range d {
		n += b.N
	}
	return n
}

// Percentile returns the range of the smallest value with at least p percent
// of the values up to it. ok is false without values.
func (d Distribution) Percentile(p int64) (at int, ok bool) {
	total := d.Total()
	if total <= 0 {
		return 0, false
	}
	need := (total*p + 99) / 100
	var n int64
	for _, b := range d {
		if n += b.N; n >= need {
			return b.At, true
		}
	}
	return d[len(d)-1].At, true
}
