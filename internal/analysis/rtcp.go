// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"cmp"
	"math"
	"slices"
	"time"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Report is what the ends said about one source, in the reports that one
// node captured.
type Report struct {
	Index     int // of the newest one, in the reports of the detail
	Node      string
	SSRC      uint32
	Direction string // of the stream; empty when no node measured it
	Codec     string
	At        time.Time // of the newest one

	Sent *uint64 // packets that the sender says it sent
	// From the receiver. Absent is "not reported".
	Blocks       int // reports of the receiver
	Lost         *int64
	LossPct      *float64
	JitterMS     *float64 // in the newest one
	JitterMeanMS *float64
	JitterMax    *float64
	VoIP         *VoIP
}

// VoIP are the metrics of RFC 3611 in the units that a person reads.
type VoIP struct {
	LossPct, DiscardPct       *float64
	BurstDensity, GapDensity  *float64 // percent of lost or discarded packets
	BurstMS, GapMS            *uint32
	RoundTripMS, EndSystemMS  *uint32
	R, MOSListening, MOSTalks *float64
}

// source gathers the reports about an SSRC on one node.
type source struct {
	out     Report
	sum     float64
	jitters int
	loss    weighted
	lastSeq uint32
	sender  map[uint32]int64 // middle of the NTP time of a sender report: when it was captured
	trips   []float64        // ms, from the node to the receiver and back
}

type weighted struct{ sum, weight float64 }

type sourceKey struct {
	node string
	ssrc uint32
}

// reports reads the RTCP of the call. Two nodes can have captured the same
// report, so each source has only those of the node that has most.
func (c *Call) reports(streams []Stream) (out []Report, trips map[sourceKey]float64) {
	if len(c.Detail.GetRtcp()) == 0 {
		return nil, nil
	}
	all, order := map[sourceKey]*source{}, []sourceKey{}
	about := func(node string, ssrc uint32) *source {
		k := sourceKey{node, ssrc}
		s := all[k]
		if s == nil {
			s = &source{out: Report{Node: node, SSRC: ssrc}, sender: map[uint32]int64{}}
			all[k] = s
			order = append(order, k)
		}
		return s
	}
	rates, bases := map[uint32]uint32{}, map[uint32]*Stream{}
	for i := range streams {
		for _, ssrc := range streams[i].sources {
			rates[ssrc] = cmp.Or(rates[ssrc], streams[i].rate)
			if bases[ssrc] == nil {
				bases[ssrc] = &streams[i]
			}
		}
	}
	index := make([]int, len(c.Detail.GetRtcp()))
	for i := range index {
		index[i] = i
	}
	slices.SortStableFunc(index, func(a, b int) int {
		x, y := c.Detail.GetRtcp()[a], c.Detail.GetRtcp()[b]
		return cmp.Compare(c.corrected(x.GetNodeId(), x.GetReport().GetTsNs()), c.corrected(y.GetNodeId(), y.GetReport().GetTsNs()))
	})
	for _, i := range index {
		r := c.Detail.GetRtcp()[i]
		at := r.GetReport().GetTsNs()
		for _, p := range r.GetReport().GetPackets() {
			if n := p.GetSender(); n != nil {
				s := about(r.GetNodeId(), p.GetSsrc())
				s.out.Sent = new(uint64(n.GetPacketCount()))
				s.seen(c, i, r)
				if mid := uint32(n.GetNtpTimestamp() >> 16); mid != 0 {
					s.sender[mid] = at
				}
			}
			for _, b := range p.GetReports() {
				s := about(r.GetNodeId(), b.GetSsrc())
				s.seen(c, i, r)
				s.block(b.GetFractionLost(), b.GetCumulativeLost(), b.GetHighestSeq(), b.GetJitter(), rates[b.GetSsrc()])
				if sent, ok := s.sender[b.GetLsr()]; ok && b.GetLsr() != 0 {
					trip := time.Duration(at-sent) - time.Duration(float64(b.GetDlsr())/65536*float64(time.Second))
					if trip > -2*time.Millisecond && trip < maxRoundTrip { // the DLSR of an end can be a little long
						s.trips = append(s.trips, max(trip.Seconds()*1000, 0))
					}
				}
			}
			for _, v := range p.GetVoipMetrics() {
				s := about(r.GetNodeId(), v.GetSsrc())
				s.seen(c, i, r)
				s.out.VoIP = voip(v)
			}
		}
	}
	trips = map[sourceKey]float64{}
	best := map[uint32]*source{}
	var ssrcs []uint32
	for _, k := range order {
		s := all[k]
		if len(s.trips) > 0 {
			slices.Sort(s.trips)
			trips[k] = s.trips[len(s.trips)/2]
		}
		old := best[k.ssrc]
		if old == nil {
			ssrcs = append(ssrcs, k.ssrc)
		}
		if old == nil || s.weight() > old.weight() {
			best[k.ssrc] = s
		}
	}
	for _, ssrc := range ssrcs {
		s := best[ssrc]
		if m := bases[ssrc]; m != nil {
			s.out.Direction, s.out.Codec = m.Direction, m.Codec
		}
		s.finish()
		out = append(out, s.out)
	}
	return out, trips
}

func (s *source) weight() int {
	n := s.out.Blocks
	if s.out.VoIP != nil {
		n++
	}
	return n
}

func (s *source) seen(c *Call, i int, r *callv1.RtcpReport) {
	s.out.Index, s.out.At = i, when(c.corrected(r.GetNodeId(), r.GetReport().GetTsNs()))
}

// block adds what a receiver reported. The share of its fraction covers the
// packets since its report before.
func (s *source) block(fraction uint32, lost int32, highest, jitter, rate uint32) {
	weight := 1.0
	if s.out.Blocks > 0 {
		weight = float64(int32(highest - s.lastSeq))
	}
	if fraction <= math.MaxUint8 && weight > 0 {
		s.loss.sum += weight * float64(fraction) / 256
		s.loss.weight += weight
	}
	s.lastSeq = highest
	s.out.Blocks++
	s.out.Lost = new(int64(lost))
	if rate == 0 {
		return
	}
	if ms := 1000 * float64(jitter) / float64(rate); plausible(ms) {
		s.sum, s.jitters = s.sum+ms, s.jitters+1
		s.out.JitterMS = &ms
		if s.out.JitterMax == nil || ms > *s.out.JitterMax {
			s.out.JitterMax = &ms
		}
	}
}

func (s *source) finish() {
	if s.loss.weight > 0 {
		s.out.LossPct = new(100 * s.loss.sum / s.loss.weight)
	}
	if s.jitters > 0 {
		s.out.JitterMeanMS = new(s.sum / float64(s.jitters))
	}
}

// voip reads the values of an end. What it could not compute, 127 in R and
// MOS, is out of their ranges.
func voip(v *agentv1.RtcpVoipMetrics) *VoIP {
	share := func(n uint32) *float64 {
		if n > math.MaxUint8 {
			return nil
		}
		return new(100 * float64(n) / 256)
	}
	known := func(n uint32) *uint32 { // 0 is also "not measured"
		if n == 0 || n >= math.MaxUint16 {
			return nil
		}
		return &n
	}
	score := func(n uint32) *float64 {
		if n < 10 || n > 50 {
			return nil
		}
		return new(float64(n) / 10)
	}
	out := &VoIP{
		LossPct: share(v.GetLossRate()), DiscardPct: share(v.GetDiscardRate()),
		BurstDensity: share(v.GetBurstDensity()), GapDensity: share(v.GetGapDensity()),
		BurstMS: known(v.GetBurstDuration()), GapMS: known(v.GetGapDuration()),
		RoundTripMS: known(v.GetRoundTripDelay()), EndSystemMS: known(v.GetEndSystemDelay()),
		MOSListening: score(v.GetMosLq()), MOSTalks: score(v.GetMosCq()),
	}
	if r := v.GetRFactor(); r <= 100 {
		out.R = new(float64(r))
	}
	return out
}

// delay returns the time that the network takes in one direction. A node
// between the ends sees the round trip to each one apart, and both together
// are that of the whole path.
func delay(s *Stream, streams []Stream, trips map[sourceKey]float64) (ms *float64, from string) {
	trip := func(node, direction string) (best float64, ok bool) {
		for i := range streams {
			x := &streams[i]
			if x.Node != node || x.Direction != direction || x.MediaIndex != s.MediaIndex {
				continue
			}
			for _, ssrc := range x.sources {
				if t, has := trips[sourceKey{node, ssrc}]; has {
					best, ok = max(best, t), true
				}
			}
		}
		return best, ok
	}
	there, a := trip(s.Node, s.Direction)
	back, b := trip(s.Node, opposite(s.Direction))
	switch {
	case a && b:
		return new((there + back) / 2), DelayMeasured
	case a || b:
		return new((there + back) / 2), DelayPartial
	}
	return nil, ""
}
