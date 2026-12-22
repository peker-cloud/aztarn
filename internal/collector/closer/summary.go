// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"bytes"
	"cmp"
	"math"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/sdp"
	"github.com/peker-cloud/aztarn/internal/sip"
)

// Limits of the summary fields (spec 003 data-model.md, Call summary row),
// in bytes of UTF-8. The detail block keeps the original values.
const (
	maxCallID     = 1024
	maxURI        = 1024
	maxUser       = 256
	maxReason     = 256
	maxDigits     = 64
	maxNodes      = 32
	maxNodeID     = 256
	maxAgents     = 8
	maxAgent      = 256
	maxCodecs     = 16
	maxCodec      = 64
	maxOverflow   = 64 // names; the rest is counted as "other"
	maxOverflowID = 32
)

// clean makes s storable as text: valid UTF-8 without NUL characters, cut
// at a character boundary when it is longer than limit bytes.
func clean(s string, limit int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "\uFFFD")
	}
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// text is a cleaned optional value: nil when it is empty.
func text(s string, limit int) *string { return opt(clean(s, limit)) }

// digits returns the digits form of a user part and its reverse: visual
// separators (RFC 3966) and one leading + removed. Both are nil when the
// user part is not a number.
func digits(user string) (form, rev *string) {
	b := make([]byte, 0, len(user))
	for i, c := range []byte(user) {
		switch {
		case c >= '0' && c <= '9':
			b = append(b, c)
		case c == '+' && i == 0, c == '-', c == '.', c == '(', c == ')', c == ' ':
		default:
			return nil, nil
		}
	}
	if len(b) == 0 || len(b) > maxDigits {
		return nil, nil
	}
	f := string(b)
	slices.Reverse(b)
	r := string(b)
	return &f, &r
}

// parsers are reused: a parsed message and its SDP are several KiB.
var parsers = sync.Pool{New: func() any { return new(parser) }}

type parser struct {
	msg  sip.Message
	body sdp.Session
}

// summary fills the fields of spec 003 R-12 from the ordered hops and the
// flows of a closed call. "Caller" is always the side of the From header
// in the record's caller field.
func summary(r *writeq.CallRecord, c *assembly.Call) {
	r.CallerDigits, r.CallerRev = digits(assembly.UserPart(c.FromURI))
	r.CalleeDigits, r.CalleeRev = digits(assembly.UserPart(c.ToURI))
	if c.FinalStatus >= 100 && c.FinalStatus <= 699 {
		st := c.FinalStatus
		r.FinalStatus = &st
	}
	invites := initialInvites(c)
	times(r, c, invites)
	path(r, invites)
	caller := callerTag(c, invites)
	r.ReleasedBy = releasedBy(c, r, invites, caller)
	offeredByCaller := messages(r, c, caller)
	r.RTPFwd, r.RTPRev = totals(c, offeredByCaller)
}

func millis(ns int64) *int64 {
	if ns < 0 {
		return nil // the clocks of the nodes contradict each other
	}
	ms := ns / int64(time.Millisecond)
	return &ms
}

// initialInvites returns the INVITE hops that open the call, in order.
// After a challenge only those of the last attempt count.
func initialInvites(c *assembly.Call) []*assembly.Hop {
	var out []*assembly.Hop
	for _, h := range c.Hops {
		if h.Key.Method != "INVITE" || h.ToTag != "" || h.Retransmission {
			continue
		}
		if len(out) > 0 && out[0].Key.CSeq != h.Key.CSeq {
			if h.Key.CSeq < out[0].Key.CSeq {
				continue
			}
			out = out[:0]
		}
		out = append(out, h)
	}
	return out
}

func times(r *writeq.CallRecord, c *assembly.Call, invites []*assembly.Hop) {
	if c.AnsweredNS != 0 {
		at := c.AnsweredNS
		for _, h := range c.Hops {
			if isResponse(h, "INVITE") && h.Key.Status/100 == 2 && (len(invites) == 0 || h.Key.CSeq == invites[0].Key.CSeq) {
				at = h.First().CorrectedNS
				break
			}
		}
		t := nsTime(at)
		r.AnswerAt = &t
		r.DurationMS = millis(c.LastNS - at)
	}
	if len(invites) == 0 {
		return // the start was not observed
	}
	for _, h := range c.Hops {
		if isResponse(h, "INVITE") && h.Key.CSeq == invites[0].Key.CSeq &&
			(h.Key.Status == 180 || h.Key.Status == 183 || h.Key.Status == 200) {
			r.SetupMS = millis(h.First().CorrectedNS - invites[0].First().CorrectedNS)
			return
		}
	}
}

func isResponse(h *assembly.Hop, method string) bool {
	return !h.IsRequest && h.Key.CSeqMethod == method
}

// path sets the source and destination: the sender of the first INVITE and
// the receiver of the last hop that continues it.
func path(r *writeq.CallRecord, invites []*assembly.Hop) {
	if len(invites) == 0 {
		return
	}
	first := invites[0].First()
	src, dst := first.Src, first.Dst
	for _, h := range invites[1:] {
		if o := h.First(); o.Src.Addr() == dst.Addr() && o.Dst.Addr() != src.Addr() {
			dst = o.Dst
		}
	}
	r.Src, r.Dst = address(src), address(dst)
}

func address(a netip.AddrPort) *netip.AddrPort {
	if !a.IsValid() {
		return nil
	}
	a = netip.AddrPortFrom(a.Addr().Unmap(), a.Port())
	return &a
}

// callerTag returns the From tag of the side in the record's caller field:
// that of the first INVITE, or of the message that created the call when
// its start was not observed.
func callerTag(c *assembly.Call, invites []*assembly.Hop) string {
	if len(invites) > 0 {
		return invites[0].FromTag
	}
	tag, arrival := "", uint64(math.MaxUint64)
	for _, h := range c.Hops {
		for i := range h.Observations {
			if a := h.Observations[i].Arrival; a < arrival || tag == "" {
				tag, arrival = h.FromTag, a
			}
		}
	}
	return tag
}

// releasedBy tells who ended the call: the sender of the BYE or CANCEL, or
// of the final response that refused it. A refusal that comes from before
// the last observed element of the path was sent by the network. Any other
// end, such as a timeout, is not known.
func releasedBy(c *assembly.Call, r *writeq.CallRecord, invites []*assembly.Hop, caller string) *string {
	who := func(s string) *string { return &s }
	for _, h := range c.Hops {
		if h.Key.Method != "BYE" || caller == "" {
			continue
		}
		if h.FromTag == caller {
			return who(writeq.ReleasedByCaller)
		}
		return who(writeq.ReleasedByCallee)
	}
	if c.AnsweredNS != 0 {
		return nil
	}
	if c.Cancelled() {
		return who(writeq.ReleasedByCaller)
	}
	if c.FinalStatus < 300 || r.Dst == nil {
		return nil
	}
	for _, h := range c.Hops {
		if isResponse(h, "INVITE") && h.Key.Status == c.FinalStatus && h.Key.CSeq == invites[0].Key.CSeq {
			if h.First().Src.Addr().Unmap() == r.Dst.Addr() {
				return who(writeq.ReleasedByCallee)
			}
			return who(writeq.ReleasedByNetwork)
		}
	}
	return nil
}

// messages reads the User-Agents and the negotiated codecs from the raw
// messages, and reports whether the caller sent the first SDP.
func messages(r *writeq.CallRecord, c *assembly.Call, caller string) (offeredByCaller bool) {
	p := parsers.Get().(*parser)
	defer func() {
		*p = parser{} // do not keep the call's messages
		parsers.Put(p)
	}()
	offeredByCaller = true
	var n negotiation
	for _, h := range c.Hops {
		if h.Retransmission {
			continue
		}
		raw := h.First().Raw
		if _, err := sip.Parse(raw, &p.msg, sip.Limits{MaxMessageBytes: len(raw) + 1}, false); err != nil {
			continue
		}
		if ua := clean(string(p.msg.UserAgent), maxAgent); ua != "" && len(r.UserAgents) < maxAgents && !slices.Contains(r.UserAgents, ua) {
			r.UserAgents = append(r.UserAgents, ua)
		}
		if len(p.msg.Body) == 0 || !bytes.Contains(bytes.ToLower(p.msg.ContentType), []byte("application/sdp")) ||
			sdp.Parse(p.msg.Body, &p.body) != nil {
			continue
		}
		sender := h.FromTag
		if !h.IsRequest {
			sender = h.ToTag
		}
		if !n.seen {
			n.seen = true
			offeredByCaller = sender == caller
		}
		if n.answer(sender, h.Key.CSeq) {
			r.Codecs = codecs(r.Codecs, &p.body)
		}
	}
	return offeredByCaller
}

// negotiation tells the answers of the offer/answer exchanges of a call
// from the offers. The hops of one message, and a 200 that repeats the SDP
// of a 183, count as the same offer or answer.
type negotiation struct {
	seen     bool
	offerer  string // tag that sent the last offer
	answered bool
	cseq     uint32 // of the last answer
}

func (n *negotiation) answer(sender string, cseq uint32) bool {
	switch {
	case n.offerer == "": // the first SDP
	case !n.answered:
		if sender == n.offerer {
			return false
		}
		n.answered, n.cseq = true, cseq
		return true
	case cseq == n.cseq: // the same exchange, possibly another branch of a fork
		return sender != n.offerer
	}
	n.offerer, n.answered = sender, false
	return false
}

// codecs adds the codecs of the active streams of an answer. Events and
// comfort noise are payload formats, not codecs.
func codecs(list []string, s *sdp.Session) []string {
	for i := range s.Media() {
		m := &s.Media()[i]
		if m.Port == 0 {
			continue
		}
		for _, pt := range m.Formats() {
			name := strings.ToUpper(clean(m.Encoding(pt), maxCodec))
			switch name {
			case "", "TELEPHONE-EVENT", "CN":
				continue
			}
			if len(list) < maxCodecs && !slices.Contains(list, name) {
				list = append(list, name)
			}
		}
	}
	return list
}

// totals returns the RTP counters per direction. They come from the node
// that saw the most packets of that direction: the sum of nodes would
// count the same packet twice.
func totals(c *assembly.Call, offeredByCaller bool) (fwd, rev *writeq.RTPTotals) {
	forward := agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER
	if !offeredByCaller {
		forward = agentv1.Direction_DIRECTION_ANSWERER_TO_OFFERER
	}
	for _, node := range c.Nodes {
		byDir := map[bool][]*agentv1.FlowSnapshot{}
		for _, f := range c.Flows {
			if f.Node == node && f.Snapshot.GetStats().GetPackets() > 0 {
				is := f.Snapshot.GetDirection() == forward
				byDir[is] = append(byDir[is], f.Snapshot)
			}
		}
		for is, best := range map[bool]**writeq.RTPTotals{true: &fwd, false: &rev} {
			if t := nodeTotals(byDir[is]); t != nil && (*best == nil || t.Packets > (*best).Packets) {
				*best = t
			}
		}
	}
	return fwd, rev
}

// nodeTotals adds the flows of one direction on one node. Two flows of the
// same media section at the same time are one stream seen before and after
// a relay, so only the larger counts; flows that follow each other (the
// media moved) are added. The jitter is that of the flow with most packets.
func nodeTotals(flows []*agentv1.FlowSnapshot) *writeq.RTPTotals {
	slices.SortStableFunc(flows, func(a, b *agentv1.FlowSnapshot) int {
		return cmp.Or(cmp.Compare(a.GetMediaIndex(), b.GetMediaIndex()), cmp.Compare(a.GetStats().GetFirstAtNs(), b.GetStats().GetFirstAtNs()))
	})
	var kept []*agentv1.FlowSnapshot
	end := int64(0)
	for _, f := range flows {
		st := f.GetStats()
		if n := len(kept) - 1; n >= 0 && kept[n].GetMediaIndex() == f.GetMediaIndex() && st.GetFirstAtNs() < end {
			if st.GetPackets() > kept[n].GetStats().GetPackets() {
				kept[n] = f
			}
			end = max(end, st.GetLastAtNs())
			continue
		}
		kept, end = append(kept, f), st.GetLastAtNs()
	}
	if len(kept) == 0 {
		return nil
	}
	t, largest := &writeq.RTPTotals{}, uint64(0)
	for _, f := range kept {
		st := f.GetStats()
		t.Packets += st.GetPackets()
		t.Bytes += st.GetBytes()
		t.Lost += st.GetLost()
		if st.GetPackets() > largest {
			largest, t.JitterUS = st.GetPackets(), nil
			if ms := st.JitterMs; ms != nil && *ms >= 0 && *ms < math.MaxInt32 {
				us := int64(math.Round(*ms * 1000))
				t.JitterUS = &us
			}
		}
	}
	return t
}

// bounded copies the counters of messages that were not kept, within the
// limits of the stored row.
func bounded(overflow map[string]uint64) map[string]uint64 {
	if len(overflow) == 0 {
		return nil
	}
	names := make([]string, 0, len(overflow))
	for k := range overflow {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make(map[string]uint64, len(names))
	for _, k := range names {
		name := clean(k, maxOverflowID)
		if _, ok := out[name]; name != k || !ok && len(out) >= maxOverflow {
			name = "other"
		}
		out[name] += overflow[k]
	}
	return out
}

// nodeIDs returns the first nodes of a call, as stored in its row.
func nodeIDs(nodes []string) []string {
	out := make([]string, 0, min(len(nodes), maxNodes))
	for _, n := range nodes[:min(len(nodes), maxNodes)] {
		out = append(out, clean(n, maxNodeID))
	}
	return out
}

// stored returns the corrections of a row: one per stored node at most.
func stored(corr []clockcorr.Record) []writeq.Correction {
	var out []writeq.Correction
	for _, k := range corr[:min(len(corr), maxNodes)] {
		out = append(out, writeq.Correction{Node: clean(k.NodeID, maxNodeID), OffsetNS: k.OffsetNS, Source: string(k.Source), Confidence: k.Confidence})
	}
	return out
}
