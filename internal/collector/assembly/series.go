// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Bounds of a series (spec 006 R-02).
const (
	MaxPoints = 240
	minPoints = 8
	pointSize = 16 // bytes

	// DefaultSeriesStep and DefaultSeriesBytes are the defaults of
	// analysis.series_step and analysis.series_max_bytes.
	DefaultSeriesStep  = 5 * time.Second
	DefaultSeriesBytes = 96 << 20
	// maxStep keeps a step in the 32 bits of its milliseconds.
	maxStep = int64(math.MaxUint32/2) * int64(time.Millisecond)
)

// SeriesBudget bounds the memory of all the series of the collector. The
// shards share it.
type SeriesBudget struct {
	max, used atomic.Int64
	bytes     *metrics.Gauge
	refused   *metrics.Counter
}

// NewSeriesBudget returns a budget of maxBytes; 0 keeps no series.
func NewSeriesBudget(maxBytes int64, reg *metrics.Registry) *SeriesBudget {
	b := &SeriesBudget{bytes: reg.Gauge("collector_series_bytes"), refused: reg.Counter("collector_series_refused_total")}
	b.max.Store(maxBytes)
	return b
}

// SetMax changes the limit (SIGHUP). Series over it stay until their call
// ends.
func (b *SeriesBudget) SetMax(maxBytes int64) { b.max.Store(maxBytes) }

// take reserves room for n points.
func (b *SeriesBudget) take(n int) bool {
	size := int64(n * pointSize)
	if b.used.Add(size) > b.max.Load() {
		b.used.Add(-size)
		return false
	}
	b.bytes.Add(float64(size))
	return true
}

func (b *SeriesBudget) give(n int) {
	b.used.Add(-int64(n * pointSize))
	b.bytes.Add(-float64(n * pointSize))
}

// newSeries returns an empty series, or nil when the budget has no room.
func (b *SeriesBudget) newSeries(step time.Duration) *Series {
	if !b.take(minPoints) {
		b.refused.Inc()
		return nil
	}
	return &Series{budget: b, held: minPoints, step: int64(step), pts: make([]point, 0, minPoints)}
}

// point is what a step added. jitter is the largest value in microseconds
// plus one, 0 when it is not known; its highest bit says that the difference
// covers a jump of the counters.
type point struct {
	packets, bytes uint32
	lost           int32
	jitter         uint32
}

const gapBit = 1 << 31

func (p *point) add(q point) {
	p.packets, p.bytes = sum32(p.packets, q.packets), sum32(p.bytes, q.bytes)
	p.lost = int32(min(max(int64(p.lost)+int64(q.lost), math.MinInt32), math.MaxInt32))
	p.jitter = max(p.jitter&^gapBit, q.jitter&^gapBit) | (p.jitter|q.jitter)&gapBit
}

func sum32(a, b uint32) uint32 { return uint32(min(uint64(a)+uint64(b), math.MaxUint32)) }

// Series is a stream over time, as differences between the cumulative
// counters that the agent sends. At MaxPoints neighbors join and the step
// doubles, so a long call is never cut. A nil series was not kept. Its times
// are of the clock of the node.
type Series struct {
	budget *SeriesBudget
	held   int // points reserved in the budget
	start  int64
	step   int64
	pts    []point

	// The last snapshot.
	packets, bytes, lost uint64
	last, silence        int64
}

// add places what a snapshot adds in the step of its last packet.
func (s *Series) add(st *agentv1.RtpStats) {
	if s == nil || st.GetPackets() == 0 || st.GetPackets() == s.packets && st.GetLastAtNs() == s.last {
		return
	}
	if st.GetPackets() < s.packets { // the counters began again
		s.packets, s.bytes, s.lost, s.last, s.silence = 0, 0, 0, 0, 0
	}
	if len(s.pts) == 0 {
		s.start = st.GetFirstAtNs()
	}
	from := s.last
	if from == 0 {
		from = st.GetFirstAtNs()
	}
	p := point{packets: diff32(st.GetPackets(), s.packets), bytes: diff32(st.GetBytes(), s.bytes)}
	p.lost = int32(min(max(int64(st.GetLost())-int64(s.lost), math.MinInt32), math.MaxInt32))
	if ms := st.JitterMs; ms != nil && *ms >= 0 {
		p.jitter = uint32(min(*ms*1000+0.5, gapBit-2)) + 1
	}
	// A silence between packets is not a jump: the agent counted it.
	if st.GetLastAtNs()-from-(st.GetSilenceTotalNs()-s.silence) > s.step {
		p.jitter |= gapBit
	}
	s.packets, s.bytes, s.lost = st.GetPackets(), st.GetBytes(), st.GetLost()
	s.last, s.silence = st.GetLastAtNs(), st.GetSilenceTotalNs()
	s.pts[s.at(s.last)].add(p)
}

func diff32(a, b uint64) uint32 {
	if a < b {
		return 0
	}
	return uint32(min(a-b, math.MaxUint32))
}

// at returns the position of a time, which exists afterwards.
func (s *Series) at(ns int64) int {
	for {
		i := max(ns-s.start, 0) / s.step
		if s.step >= maxStep {
			i = min(i, int64(s.held)-1) // a clock that jumped by years
		}
		if i < MaxPoints && s.room(int(i)+1) {
			if n := int(i) + 1; n > len(s.pts) {
				s.pts = s.pts[:n] // points not used yet are zero
			}
			return int(i)
		}
		s.join()
	}
}

// room makes place for n points, if the budget has it.
func (s *Series) room(n int) bool {
	if n <= s.held {
		return true
	}
	want := s.held
	for want < n {
		want = min(2*want, MaxPoints)
	}
	if !s.budget.take(want - s.held) {
		return false
	}
	s.held = want
	pts := make([]point, len(s.pts), want)
	copy(pts, s.pts)
	s.pts = pts
	return true
}

// join adds each pair of neighbors and doubles the step.
func (s *Series) join() {
	n := (len(s.pts) + 1) / 2
	for i := range n {
		p := s.pts[2*i]
		if 2*i+1 < len(s.pts) {
			p.add(s.pts[2*i+1])
		}
		s.pts[i] = p
	}
	clear(s.pts[n:])
	s.pts, s.step = s.pts[:n], 2*s.step
}

// release gives the memory back to the budget. The points can still be read.
func (s *Series) release() {
	if s != nil && s.held > 0 {
		s.budget.give(s.held)
		s.held = 0
	}
}

// clone copies the points, outside the budget.
func (s *Series) clone() *Series {
	if s == nil {
		return nil
	}
	n := *s
	n.pts, n.held = slices.Clone(s.pts), 0
	return &n
}

// Steps returns only when there were packets, or nil when no point was kept.
func (s *Series) Steps() *callv1.StreamSeries {
	if s == nil || len(s.pts) == 0 {
		return nil
	}
	p := &callv1.StreamSeries{StartNs: s.start, StepMs: uint32(s.step / int64(time.Millisecond)), Packets: make([]uint32, len(s.pts))}
	for i := range s.pts {
		p.Packets[i] = s.pts[i].packets
	}
	return p
}

// Proto returns the columns of the detail block, or nil when no point was
// kept.
func (s *Series) Proto() *callv1.StreamSeries {
	if s == nil || len(s.pts) == 0 {
		return nil
	}
	n := len(s.pts)
	p := &callv1.StreamSeries{
		StartNs: s.start, StepMs: uint32(s.step / int64(time.Millisecond)),
		Packets: make([]uint32, n), Bytes: make([]uint32, n), Lost: make([]int32, n), JitterUs: make([]int32, n),
	}
	for i, x := range s.pts {
		p.Packets[i], p.Bytes[i], p.Lost[i], p.JitterUs[i] = x.packets, x.bytes, x.lost, int32(x.jitter&^gapBit)-1
		if x.jitter&gapBit != 0 {
			p.Gap = append(p.Gap, uint32(i))
		}
	}
	return p
}
