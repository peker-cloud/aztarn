// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"math"
	"net/netip"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis/emodel"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Phase is what a node counted of a stream in a part of the call. What
// cannot be told for a part is absent.
type Phase struct {
	From, To                time.Time // clock of the collector
	Packets, Bytes, Lost    uint64
	LossPct                 *float64
	MaxBurstLoss            *uint64 // the most packets lost in a row
	Duplicates, OutOfOrder  uint64
	JitterMS                *float64 // at the end, as RFC 3550 defines it
	JitterMeanMS, JitterMax *float64 // over the steps of the series
	Silences                uint64
	SilenceTotal            time.Duration
	SilenceLongest          *time.Duration
}

// Stream is a stream as one node measured it.
type Stream struct {
	Index       int // in the flows of the detail
	Node        string
	Direction   string // writeq.FromCaller, writeq.FromCallee, or empty
	Src, Dst    netip.AddrPort
	MediaIndex  uint32
	SSRC        uint32
	Kind        string // of its media section: audio, video or image
	Codec       string
	PayloadType uint8
	Total       Phase
	Early       *Phase // before the answer; nil without early media
	Answered    *Phase // after it; nil when it had ended or nobody answered
	MOS         Estimate

	rate    uint32
	sources []uint32
}

// Main is the part that the rules and the estimate look at: the conversation,
// or the early media of a call that nobody answered.
func (s *Stream) Main() *Phase {
	if s.Answered != nil {
		return s.Answered
	}
	return &s.Total
}

// Sources of the delay of an estimate.
const (
	DelayMeasured = "measured" // round trips to both ends
	DelayPartial  = "partial"  // round trip to one end only
	DelayAssumed  = "assumed"  // no report allowed to measure it
)

// Estimate is a score from 1 to 5, reported by an end or estimated.
type Estimate struct {
	MOS, R    *float64
	Estimated bool // with the E-model; false: reported in RTCP-XR
	DelayMS   *float64
	DelayFrom string
	Reason    string // why there is no value
}

const (
	bufferMS     = 40 // what the jitter buffer of the receiver is supposed to add
	packetMS     = 20 // of a stream too short to tell
	minPacketMS  = 10
	maxPacketMS  = 200
	maxJitterMS  = 60_000
	maxRoundTrip = 60 * time.Second
)

// Session has the times of the signaling, in milliseconds. Those that need
// a message that nobody captured are absent.
type Session struct {
	RingMS      *int64 // INVITE to the first 18x
	AnswerMS    *int64 // INVITE to the 2xx
	SRDMS       *int64 // session request delay of RFC 6076
	SRDFailed   bool   // of a call that nobody answered
	DurationMS  *int64
	SDDMS       *int64 // session disconnect delay of RFC 6076
	ReleasedBy  *string
	FinalStatus *int
	Reason      *string
	Q850Cause   *int
}

// streams measures every flow of the call.
func (c *Call) streams() []Stream {
	out := make([]Stream, 0, len(c.Detail.GetFlows()))
	for i, f := range c.Detail.GetFlows() {
		snap, st := f.GetSnapshot(), f.GetSnapshot().GetStats()
		if st.GetPackets() == 0 {
			continue
		}
		s := Stream{
			Index: i, Node: f.GetNodeId(), Src: endpoint(snap.GetKey().GetSrc()), Dst: endpoint(snap.GetKey().GetDst()),
			MediaIndex: snap.GetMediaIndex(), SSRC: st.GetSsrc(), PayloadType: uint8(st.GetPayloadType()),
		}
		var k Codec
		s.Kind, k = c.format(s.MediaIndex, s.PayloadType)
		if aside(k.Name) {
			k = c.speech(s.MediaIndex)
		}
		s.Codec, s.rate = k.Name, k.rate
		if r := st.GetClockRate(); r != 0 {
			s.rate = r
		}
		s.Direction = c.direction(snap, &s)
		s.sources = append(s.sources, s.SSRC)
		for _, x := range f.GetSsrcHistory() {
			if x.GetSsrc() != s.SSRC {
				s.sources = append(s.sources, x.GetSsrc())
			}
		}
		c.phases(f, &s)
		out = append(out, s)
	}
	return out
}

// direction uses that of the flow, and otherwise who announced the address
// where the stream arrives.
func (c *Call) direction(snap *agentv1.FlowSnapshot, s *Stream) string {
	side := -1
	switch snap.GetDirection() {
	case agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER:
		side = c.offerer
	case agentv1.Direction_DIRECTION_ANSWERER_TO_OFFERER:
		side = 1 - c.offerer
	default:
		for _, l := range c.Links {
			for i := range l.Agreements {
				for who, list := range l.Agreements[i].Media {
					if slices.ContainsFunc(list, func(m Section) bool { return m.Addr == s.Dst }) {
						side = 1 - who
					}
				}
			}
		}
	}
	return directionName(side)
}

func directionName(side int) string {
	switch side {
	case Caller:
		return writeq.FromCaller
	case Callee:
		return writeq.FromCallee
	}
	return ""
}

func opposite(direction string) string {
	switch direction {
	case writeq.FromCaller:
		return writeq.FromCallee
	case writeq.FromCallee:
		return writeq.FromCaller
	}
	return ""
}

// phases splits a stream at the answer. The counters of the early part are
// those of the last snapshot before it, so the limit has the precision of a
// batch of the agent, and that of a step for the jitter.
func (c *Call) phases(f *callv1.Flow, s *Stream) {
	st, early := f.GetSnapshot().GetStats(), f.GetAtAnswer()
	s.Total = c.phase(s.Node, st, nil)
	ser := f.GetSeries()
	jitter(&s.Total, ser, 0, math.MaxInt64)
	if early.GetPackets() == 0 {
		if c.Answer != 0 && s.Total.To.UnixNano() > c.Answer {
			s.Answered = new(s.Total)
		}
		return
	}
	first := c.phase(s.Node, early, nil)
	s.Early = &first
	// The answer in the clock of the node.
	split := early.GetLastAtNs()
	jitter(s.Early, ser, 0, split)
	if st.GetPackets() <= early.GetPackets() {
		return
	}
	rest := c.phase(s.Node, st, early)
	s.Answered = &rest
	jitter(s.Answered, ser, split, math.MaxInt64)
}

// phase reads the counters, without what was counted before.
func (c *Call) phase(node string, st, before *agentv1.RtpStats) Phase {
	less := func(a, b uint64) uint64 { return a - min(a, b) }
	p := Phase{
		From: when(c.corrected(node, st.GetFirstAtNs())), To: when(c.corrected(node, st.GetLastAtNs())),
		Packets: less(st.GetPackets(), before.GetPackets()), Bytes: less(st.GetBytes(), before.GetBytes()), Lost: less(st.GetLost(), before.GetLost()),
		Duplicates: less(st.GetDuplicates(), before.GetDuplicates()), OutOfOrder: less(st.GetOutOfOrder(), before.GetOutOfOrder()),
		Silences: less(st.GetSilenceCount(), before.GetSilenceCount()), SilenceTotal: time.Duration(max(st.GetSilenceTotalNs()-before.GetSilenceTotalNs(), 0)),
	}
	if before != nil {
		p.From = when(c.corrected(node, before.GetLastAtNs()))
	}
	// The largest of both parts belongs to the second one only when it grew.
	if before == nil || st.GetMaxBurstLoss() > before.GetMaxBurstLoss() || p.Lost == 0 {
		n := st.GetMaxBurstLoss()
		if p.Lost == 0 {
			n = 0
		}
		p.MaxBurstLoss = &n
	}
	if before == nil || st.GetSilenceLongestNs() > before.GetSilenceLongestNs() || p.Silences == 0 {
		n := time.Duration(st.GetSilenceLongestNs())
		if p.Silences == 0 {
			n = 0
		}
		p.SilenceLongest = &n
	}
	p.LossPct = percent(p.Lost, p.Packets)
	if ms := st.JitterMs; ms != nil && plausible(*ms) {
		p.JitterMS = new(*ms)
	}
	return p
}

func plausible(ms float64) bool { return ms >= 0 && ms < maxJitterMS } // false for NaN

func percent(lost, packets uint64) *float64 {
	if packets+lost == 0 {
		return nil
	}
	return new(100 * float64(lost) / float64(packets+lost))
}

// jitter fills the mean and the largest value of the steps between two
// moments of the clock of the node. The step that has the limit counts after
// it.
func jitter(p *Phase, s *callv1.StreamSeries, from, to int64) {
	step := int64(s.GetStepMs()) * int64(time.Millisecond)
	sum, n, largest := 0.0, 0, -1.0
	for i, us := range s.GetJitterUs() {
		end := s.GetStartNs() + int64(i+1)*step
		if us < 0 || i >= len(s.GetPackets()) || s.GetPackets()[i] == 0 || end <= from || end > to && to != math.MaxInt64 {
			continue
		}
		ms := float64(us) / 1000
		sum, n, largest = sum+ms, n+1, max(largest, ms)
	}
	if n > 0 {
		p.JitterMeanMS, p.JitterMax = new(sum/float64(n)), &largest
	} else if p.JitterMS != nil { // shorter than a step, or without a series
		p.JitterMeanMS, p.JitterMax = p.JitterMS, p.JitterMS
	}
	if p.JitterMS != nil && p.JitterMax != nil && *p.JitterMS > *p.JitterMax && to == math.MaxInt64 {
		p.JitterMax = p.JitterMS
	}
}

// estimate gives the score of a stream at the point where it was measured.
// trip is the delay of the network in one direction.
func (s *Stream) estimate(trip *float64, from string) Estimate {
	e := Estimate{Estimated: true}
	if s.Kind != KindAudio {
		return Estimate{Reason: ReasonNotVoice}
	}
	k, ok := emodel.Lookup(s.Codec)
	if !ok {
		return Estimate{Reason: ReasonCodec}
	}
	p := s.Main()
	if p.LossPct == nil {
		return Estimate{Reason: ReasonNoMediaPoint}
	}
	delay := float64(bufferMS) + s.packetTime()
	e.DelayFrom = DelayAssumed
	if trip != nil {
		delay += *trip
		e.DelayFrom = from
	}
	r := emodel.R(k, *p.LossPct, delay)
	e.R, e.MOS, e.DelayMS = &r, new(emodel.MOS(r)), &delay
	return e
}

// packetTime is how much voice a packet has, in whole tens of milliseconds.
func (s *Stream) packetTime() float64 {
	n := s.Total.Packets + s.Total.Lost
	d := s.Total.To.Sub(s.Total.From) - s.Total.SilenceTotal
	if n < 10 || d <= 0 {
		return packetMS
	}
	ms := 10 * math.Round(d.Seconds()*1000/float64(n-1)/10)
	return min(max(ms, minPacketMS), maxPacketMS)
}

// session measures the signaling (FR-005).
func (c *Call) session() Session {
	r := c.Rec
	s := Session{DurationMS: r.DurationMS, ReleasedBy: r.ReleasedBy, FinalStatus: r.FinalStatus, Reason: r.ReleaseReason, Q850Cause: r.Q850Cause}
	if len(c.Messages) == 0 {
		return s
	}
	var invite, bye *Message
	for i := range c.Messages {
		m := &c.Messages[i]
		switch {
		case m.Repeated:
		case invite == nil && m.Method == "INVITE" && !r.Partial:
			invite = m
		case bye == nil && m.Method == "BYE":
			bye = m
		case invite != nil && m.Response("INVITE") && m.Side != invite.Side:
			switch {
			case m.Status > 100 && m.Status < 200:
				if m.Status >= 180 && s.RingMS == nil {
					s.RingMS = between(invite, m)
				}
				if s.SRDMS == nil {
					s.SRDMS = between(invite, m)
				}
			case m.Status/100 == 2:
				if s.AnswerMS == nil {
					s.AnswerMS = between(invite, m)
				}
				if s.SRDMS == nil {
					s.SRDMS = between(invite, m)
				}
			case m.Status >= 400 && m.Status != 401 && m.Status != 402 && m.Status != 407 && s.SRDMS == nil:
				s.SRDMS = between(invite, m)
			}
		case bye != nil && m.Response("BYE") && m.Status/100 == 2 && s.SDDMS == nil:
			s.SDDMS = between(bye, m)
		}
	}
	s.SRDFailed = s.SRDMS != nil && r.AnswerAt == nil
	return s
}

// between is the time from a request to its answer on one node, the first
// that saw both, so that no clock is compared with another.
func between(a, b *Message) *int64 {
	for _, x := range a.Hop.GetObservations() {
		for _, y := range b.Hop.GetObservations() {
			if x.GetNodeId() == y.GetNodeId() && y.GetCorrectedNs() >= x.GetCorrectedNs() {
				return new((y.GetCorrectedNs() - x.GetCorrectedNs()) / int64(time.Millisecond))
			}
		}
	}
	if b.At < a.At {
		return nil // the clocks contradict each other
	}
	return new((b.At - a.At) / int64(time.Millisecond))
}
