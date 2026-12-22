// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package clocksync

import (
	"time"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Probe bounds (R-11).
const (
	ProbesPerRound  = 8
	DefaultInterval = 5 * time.Minute
	ProbeSpacing    = 50 * time.Millisecond
	ProbeTimeout    = 5 * time.Second
)

// Offset is the estimate from the probe with the lowest round trip.
type Offset struct {
	OffsetNs    int64 // collector clock minus agent clock
	RoundTripNs int64
	At          int64 // t4 of the chosen probe
	Samples     int
}

// Round collects one round of probes. The session sends the probes and
// feeds the replies; the round is complete after ProbesPerRound replies or
// when the caller gives up after ProbeTimeout with the replies it has.
type Round struct {
	sent    [ProbesPerRound]int64
	nsent   int
	best    Offset
	replies int
	base    uint32
}

// NewRound starts a round; ids are base..base+7 so late replies of an
// earlier round are ignored.
func NewRound(base uint32) *Round { return &Round{base: base} }

// Next returns the next probe to send with its t1, or false when all
// probes were sent.
func (r *Round) Next(t1 int64) (*agentv1.ClockProbe, bool) {
	if r.nsent >= ProbesPerRound {
		return nil, false
	}
	r.sent[r.nsent] = t1
	p := &agentv1.ClockProbe{Id: r.base + uint32(r.nsent), T1Ns: t1}
	r.nsent++
	return p, true
}

// Reply records a reply received at t4 and reports whether the round is
// complete. Replies that do not match a sent probe are ignored.
func (r *Round) Reply(rep *agentv1.ClockReply, t4 int64) bool {
	i := int(rep.GetId() - r.base)
	if rep.GetId() < r.base || i >= r.nsent || r.sent[i] != rep.GetT1Ns() || r.sent[i] == 0 {
		return r.Done()
	}
	r.sent[i] = 0 // one reply per probe
	t1, t2, t3 := rep.GetT1Ns(), rep.GetT2Ns(), rep.GetT3Ns()
	rtt := (t4 - t1) - (t3 - t2)
	if rtt < 0 {
		rtt = 0
	}
	off := ((t2 - t1) + (t3 - t4)) / 2
	r.replies++
	if r.best.Samples == 0 || rtt < r.best.RoundTripNs {
		r.best = Offset{OffsetNs: off, RoundTripNs: rtt, At: t4}
	}
	r.best.Samples = r.replies
	return r.Done()
}

// Done reports whether every probe was answered.
func (r *Round) Done() bool { return r.replies >= ProbesPerRound }

// Result returns the estimate; Samples is 0 when no reply arrived.
func (r *Round) Result() Offset { return r.best }
