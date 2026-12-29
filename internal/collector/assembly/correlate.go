// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/sdp"
)

// Phase says when a correlation summary was sent.
type Phase string

// Summary phases (research R-13).
const (
	PhaseStart  Phase = "start"
	PhaseChange Phase = "change"
	PhaseClose  Phase = "close"
)

// Summary is what correlation (007) receives about a call (FR-021): all that
// is known of it, and the fingerprints that arrived since the last one.
type Summary struct {
	Phase Phase
	Leg   correlation.Leg // without its day, which the collector decides
	At    time.Time       // when the call closed, or now
}

// Correlator receives call summaries at start, on changes of its media or its
// state (at most once per call per second) and at close. A multi-collector
// deployment can extend it to share summaries.
type Correlator interface {
	Summary(s Summary)
}

// NopCorrelator is the default: it does nothing.
type NopCorrelator struct{}

// Summary implements Correlator.
func (NopCorrelator) Summary(Summary) {}

// Limits of what a summary takes from a call.
const (
	maxLegInvites = 8
	maxLegDialogs = 16
	maxLegFlows   = 32
	maxStreams    = 64 // announced endpoints whose formats are kept
)

// signals are the moments of a call that correlation compares.
type signals struct {
	ringing, refer, end int64 // corrected; 0 when not seen
}

// told is what the last summary said besides the media.
type told struct {
	signals
	answered int64
	dialogs  int
	invites  int
	cseq     uint32
}

// note keeps the moments that a new message gives, and tells whether a
// summary has something new to say.
func (c *Call) note(m *ingest.SIP, corrected int64) {
	initial := m.CSeqMethod == "INVITE" && (m.CSeq == c.initialCSeq || c.initialCSeq == 0)
	switch {
	case !m.IsRequest && initial && m.Status >= 180 && m.Status <= 183 && c.signals.ringing == 0:
		c.signals.ringing = corrected
	case m.IsRequest && m.Method == "REFER" && c.signals.refer == 0:
		c.signals.refer = corrected
	}
	switch c.State {
	case Terminating, Failed, Closed:
		if c.signals.end == 0 {
			c.signals.end = corrected
		}
	case Trying, Early, Confirmed: // also after a challenge: the call goes on
		c.signals.end = 0
	}
	now := told{signals: c.signals, answered: c.AnsweredNS, dialogs: len(c.Dialogs), invites: c.told.invites, cseq: c.initialCSeq}
	if m.IsRequest && m.Method == "INVITE" && len(m.ToTag) == 0 {
		now.invites++
	}
	if now != c.told {
		c.told, c.media = now, true
	}
}

// stream is what an SDP says of the media that an endpoint receives.
type stream struct {
	encrypted bool
	codecs    []codec
}

type codec struct {
	pt   uint8
	name string
}

func (c *Call) noteStream(ep netip.AddrPort, m *sdp.Media) {
	if _, ok := c.streams[ep]; !ok && len(c.streams) >= maxStreams {
		return
	}
	if c.streams == nil {
		c.streams = map[netip.AddrPort]stream{}
	}
	s := stream{encrypted: m.Crypto || m.Fingerprint || strings.Contains(strings.ToUpper(string(m.Proto)), "SAVP")}
	for _, pt := range m.Formats() {
		if name := m.Encoding(pt); name != "" {
			s.codecs = append(s.codecs, codec{pt, strings.ToUpper(name)})
		}
	}
	c.streams[ep] = s
}

// codecOf is the codec that a stream carries, and whether it is encrypted:
// by what its receiver announced, or its sender.
func (c *Call) codecOf(src, dst netip.AddrPort, pt uint8) (name string, encrypted bool) {
	for _, ep := range []netip.AddrPort{dst, src} {
		s, ok := c.streams[ep]
		if !ok {
			continue
		}
		encrypted = encrypted || s.encrypted
		if i := slices.IndexFunc(s.codecs, func(x codec) bool { return x.pt == pt }); i >= 0 && name == "" {
			name = s.codecs[i].name
		}
	}
	return name, encrypted
}

// summary builds the call's summary for a phase.
func (s *Shard) summary(c *Call, p Phase, now time.Time) Summary {
	l := correlation.Leg{
		ID: correlation.ID(c.UUID), CallID: c.CallID, Nodes: slices.Clone(c.Nodes),
		Start: c.FirstNS, Ringing: c.signals.ringing, Answer: c.AnsweredNS, End: c.signals.end, Refer: c.signals.refer,
		Trunk: c.named.TrunkIn, Caller: c.named.Caller, Callee: c.named.Callee, Src: c.Src, Dst: c.Dst,
		Tenants: [2]string{c.named.Tenant, c.named.TenantOut}, Trunks: [2]string{c.named.TrunkIn, c.named.TrunkOut},
		Closed: p == PhaseClose, Discarded: c.CloseReason == CloseEvicted, Prints: c.prints,
	}
	c.prints = nil
	if l.Closed {
		now = c.ClosedAt
		if l.End == 0 {
			l.End = c.LastNS
		}
	}
	if src, dst := c.Path(); src.IsValid() {
		l.Src, l.Dst = src, dst
	}
	for _, h := range c.InitialInvites() {
		if len(l.Invites) < maxLegInvites {
			l.Invites = append(l.Invites, correlation.Message{Seq: h.Seq, Raw: h.First().Raw})
		}
	}
	for _, d := range c.Dialogs[:min(len(c.Dialogs), maxLegDialogs)] {
		l.Dialogs = append(l.Dialogs, correlation.Tags{From: d.FromTag, To: d.ToTag})
	}
	for _, f := range c.Flows[:min(len(c.Flows), maxLegFlows)] {
		x := correlation.Flow{Node: f.Node, Src: f.Key.Src, Dst: f.Key.Dst}
		x.Codec, x.Encrypted = c.codecOf(x.Src, x.Dst, uint8(f.Snapshot.GetStats().GetPayloadType()))
		for _, q := range f.Snapshot.GetStats().GetSilenceRecent() {
			at, _ := s.d.Corrector.Correct(f.Node, q.GetStartNs())
			x.Silences = append(x.Silences, correlation.Pause{Start: at, Length: q.GetLengthNs()})
		}
		l.Flows = append(l.Flows, x)
	}
	return Summary{Phase: p, Leg: l, At: now}
}
