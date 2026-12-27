// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package lab writes calls as the collector stores them, for the tests of the
// analysis.
package lab

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Start of the calls, on the clock of the collector.
var Start = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC).UnixNano()

const (
	A = "192.0.2.10"    // the caller
	B = "198.51.100.20" // the callee
	S = "203.0.113.5"   // a server between them
)

// Sides of a call.
const (
	Caller = iota
	Callee
)

// MS is a moment, in milliseconds since the start.
func MS(n int64) int64 { return Start + n*int64(time.Millisecond) }

func when(ns int64) time.Time { return time.Unix(0, ns).UTC() }

// Lab writes a call as the collector stores it.
type Lab struct {
	t       *testing.T
	Rec     *writeq.CallRecord
	Detail  *callv1.CallDetail
	Nodes   []string // that see the messages
	CSeq    uint32
	Contact string    // of the requests, when it has one
	Path    [2]string // addresses of the caller and the callee in SIP
	branch  int
}

// New returns a call without messages.
func New(t *testing.T) *Lab {
	return &Lab{
		t: t, Nodes: []string{"edge"}, CSeq: 1, Path: [2]string{A, B},
		Rec:    &writeq.CallRecord{CallID: "call@example.com", FromURI: new("sip:1001@example.com"), ToURI: new("sip:1002@example.org"), FirstAt: when(Start)},
		Detail: &callv1.CallDetail{Schema: callv1.Schema_SCHEMA_V1},
	}
}

func ep(a netip.AddrPort) *agentv1.Endpoint {
	return &agentv1.Endpoint{Ip: a.Addr().AsSlice(), Port: uint32(a.Port())}
}

// At is an address with its port.
func At(ip string, port uint16) netip.AddrPort {
	return netip.AddrPortFrom(netip.MustParseAddr(ip), port)
}

// Media is a session description with one section.
func Media(ip string, port int, formats string, lines ...string) string {
	kind, proto := "audio", "RTP/AVP"
	switch {
	case formats == "t38":
		kind, proto = "image", "udptl"
	case strings.HasPrefix(formats, "video "):
		kind, formats = "video", strings.TrimPrefix(formats, "video ")
	}
	s := fmt.Sprintf("v=0\r\no=- 1 1 IN IP4 %[1]s\r\ns=-\r\nc=IN IP4 %[1]s\r\nt=0 0\r\nm=%[2]s %[3]d %[4]s %[5]s\r\n", ip, kind, port, proto, formats)
	for _, l := range lines {
		s += "a=" + l + "\r\n"
	}
	return s
}

// Say adds a message: a method, or a status with the method it answers, such
// as "200 INVITE". side is who sends it.
func (l *Lab) Say(t int64, side int, line, body string) *callv1.Hop {
	l.t.Helper()
	uri := [2]string{*l.Rec.FromURI, *l.Rec.ToURI}
	tag := [2]string{";tag=caller", ";tag=callee"}
	from, to := Caller, Callee
	h := &callv1.Hop{Seq: uint32(len(l.Detail.Hops) + 1), Key: &callv1.HopKey{CseqNum: l.CSeq}}
	status, method, isAnswer := strings.Cut(line, " ")
	first := ""
	if isAnswer {
		n, _ := strconv.Atoi(status)
		h.Key.Status, h.Key.CseqMethod = new(uint32(n)), method
		first = "SIP/2.0 " + status + " Text"
		h.Key.ToTag = []byte("callee")
		if side == Caller { // the request came from the callee
			from, to = Callee, Caller
			h.Key.ToTag = []byte("caller")
		}
	} else {
		method = line
		h.Key.Method, h.Key.CseqMethod = &method, method
		first = method + " " + uri[1-side] + " SIP/2.0"
		if side == Callee {
			from, to = Callee, Caller
		}
	}
	toTag := tag[to]
	if method == "INVITE" && !isAnswer && l.Rec.AnswerAt == nil {
		toTag = ""
	}
	l.branch++
	h.Key.ViaBranch = fmt.Appendf(nil, "z9hG4bK%d", l.branch)
	raw := fmt.Sprintf("%s\r\nVia: SIP/2.0/UDP %s:5060;branch=%s\r\nFrom: <%s>%s\r\nTo: <%s>%s\r\nCall-ID: %s\r\nCSeq: %d %s\r\n",
		first, l.Path[side], h.Key.ViaBranch, uri[from], tag[from], uri[to], toTag, l.Rec.CallID, l.CSeq, method)
	if l.Contact != "" && !isAnswer {
		raw += "Contact: <sip:" + l.Contact + ">\r\n"
	}
	if body != "" {
		raw += "Content-Type: application/sdp\r\n"
	}
	raw += fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
	for _, n := range l.Nodes {
		h.Observations = append(h.Observations, &callv1.Observation{
			NodeId: n, CaptureNs: MS(t) + l.shift(n), CorrectedNs: MS(t), Src: ep(At(l.Path[side], 5060)), Dst: ep(At(l.Path[1-side], 5060)),
			Transport: agentv1.Transport_TRANSPORT_UDP, Raw: []byte(raw),
		})
	}
	l.Detail.Hops = append(l.Detail.Hops, h)
	if status == "200" && method == "INVITE" && l.Rec.AnswerAt == nil {
		l.Rec.AnswerAt = new(when(MS(t)))
	}
	l.ends(t)
	return h
}

func (l *Lab) ends(t int64) {
	if x := when(MS(t)); x.After(l.Rec.LastAt) {
		l.Rec.LastAt = x
	}
	if l.Rec.AnswerAt != nil {
		l.Rec.DurationMS = new(l.Rec.LastAt.Sub(*l.Rec.AnswerAt).Milliseconds())
	}
}

// Again adds the message of a hop once more, as a retransmission.
func (l *Lab) Again(t int64, h *callv1.Hop) {
	x := &callv1.Hop{Seq: uint32(len(l.Detail.Hops) + 1), Key: h.Key, Retransmission: true}
	for _, o := range h.Observations {
		x.Observations = append(x.Observations, &callv1.Observation{
			NodeId: o.NodeId, CaptureNs: MS(t) + l.shift(o.NodeId), CorrectedNs: MS(t), Src: o.Src, Dst: o.Dst, Transport: o.Transport, Raw: o.Raw,
		})
	}
	l.Detail.Hops = append(l.Detail.Hops, x)
	l.ends(t)
}

// Clock says that the clock of a node is ahead, as it measured itself.
func (l *Lab) Clock(node string, offset time.Duration) {
	l.Detail.Corrections = append(l.Detail.Corrections, &callv1.ClockCorrection{NodeId: node, OffsetNs: int64(offset), Source: callv1.CorrectionSource_CORRECTION_SOURCE_MEASURED, Confidence: 1})
}

func (l *Lab) shift(node string) int64 {
	for _, c := range l.Detail.Corrections {
		if c.NodeId == node {
			return c.OffsetNs
		}
	}
	return 0
}

// Answered is a call from 0 to end that is answered after one second, with
// media at ports 10000 and 20000.
func (l *Lab) Answered(formats string, lines ...string) {
	l.Say(0, Caller, "INVITE", Media(A, 10000, formats, lines...))
	l.Say(200, Callee, "180 INVITE", "")
	l.Say(1000, Callee, "200 INVITE", Media(B, 20000, formats, lines...))
	l.Say(1050, Caller, "ACK", "")
}

func (l *Lab) Bye(t int64) {
	l.CSeq++
	l.Say(t, Caller, "BYE", "")
	l.Say(t+30, Callee, "200 BYE", "")
}

// Stream adds what a node counted between two moments, in packets of 20 ms.
// Of these, lost ones did not arrive.
func (l *Lab) Stream(node string, src, dst netip.AddrPort, side int, from, to int64, lost uint64) *callv1.Flow {
	dir := agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER
	if side == Callee {
		dir = agentv1.Direction_DIRECTION_ANSWERER_TO_OFFERER
	}
	total := uint64((to-from)/20) + 1
	st := &agentv1.RtpStats{
		Packets: total - lost, Received: total - lost, Expected: total, Lost: lost, Bytes: 172 * (total - lost), Ssrc: uint32(0x1000 * (side + 1)),
		FirstAtNs: MS(from) + l.shift(node), LastAtNs: MS(to) + l.shift(node), ClockRate: 8000, JitterMs: new(1.5),
	}
	if lost > 0 {
		st.MaxBurstLoss = 1
	}
	f := &callv1.Flow{NodeId: node, Snapshot: &agentv1.FlowSnapshot{Key: &agentv1.FlowKey{Src: ep(src), Dst: ep(dst)}, Direction: dir, Stats: st}}
	l.Detail.Flows = append(l.Detail.Flows, f)
	l.ends(to)
	return f
}

// Both adds the two directions of a conversation between the ends.
func (l *Lab) Both(node string, from, to int64) (there, back *callv1.Flow) {
	return l.Stream(node, At(A, 10000), At(B, 20000), Caller, from, to, 0), l.Stream(node, At(B, 20000), At(A, 10000), Callee, from, to, 0)
}

// Print adds the fingerprint of the first packets of a flow.
func (l *Lab) Print(f *callv1.Flow, first uint32) {
	l.Detail.Fingerprints = append(l.Detail.Fingerprints, &agentv1.Fingerprint{Key: f.Snapshot.Key, FirstSeq: first, FirstTimestamp: 160 * first, Hashes: []uint64{1, 2, 3}})
}

// RTCP adds a report that a node captured.
func (l *Lab) RTCP(node string, t int64, p ...*agentv1.RtcpPacket) {
	l.Detail.Rtcp = append(l.Detail.Rtcp, &callv1.RtcpReport{NodeId: node, Form: callv1.RtcpForm_RTCP_FORM_BINARY, Report: &agentv1.RtcpReport{TsNs: MS(t) + l.shift(node), Packets: p}})
}

// Defaults are the definitions of a new installation.
func Defaults() *definitions.Set { return definitions.Compile(&definitions.Document{Format: 1}) }

// Cover says how a node is known to see both directions between two addresses.
func (l *Lab) Cover(node, a, b string, basis callv1.CoverageBasis) {
	x, y := netip.MustParseAddr(a), netip.MustParseAddr(b)
	l.Detail.Coverage = append(l.Detail.Coverage, &callv1.Coverage{NodeId: node, Address: x.AsSlice(), Peer: y.AsSlice(), Basis: basis})
}

// ReInvite changes what was agreed on, with the descriptions of the caller,
// who asks, and the callee.
func (l *Lab) ReInvite(t int64, caller, callee string) {
	l.CSeq++
	l.Say(t, Caller, "INVITE", caller)
	l.Say(t+50, Callee, "200 INVITE", callee)
	l.Say(t+100, Caller, "ACK", "")
}

// Drop says that a node dropped data between two moments.
func (l *Lab) Drop(node string, from, to int64) {
	l.Detail.NodeDrops = append(l.Detail.NodeDrops, &callv1.NodeDrop{NodeId: node, FromNs: MS(from), ToNs: MS(to), Reason: "queue_full"})
}
