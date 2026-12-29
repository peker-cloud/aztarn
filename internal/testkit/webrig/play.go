// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webrig

import (
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// The two sides of a call that a test plays.
const (
	Alice = "192.0.2.10:5060"
	Bob   = "198.51.100.20:5060"
)

// Message is a SIP message that a node captured.
type Message struct {
	Node     string // node-a when empty
	HEP      bool   // a HEP source sent it
	At       time.Time
	Src, Dst string // Alice and Bob when empty
	First    string // its first line
	CallID   string
	CSeq     string   // such as 1 INVITE
	Branch   string   // of the Via; without it, one for each CSeq
	From, To string   // the headers; without them, those of two numbers
	More     []string // other headers
	Body     string
}

// Raw writes the message.
func (m Message) Raw() string {
	if m.From == "" {
		m.From = "<sip:5550001@example.com>;tag=a"
	}
	if m.To == "" {
		m.To = "<sip:5550002@example.com>"
		if strings.HasPrefix(m.First, "SIP/") && !strings.Contains(m.First, " 100 ") || strings.HasPrefix(m.First, "BYE") {
			m.To += ";tag=b"
		}
	}
	if m.Branch == "" {
		m.Branch = strings.ReplaceAll(m.CSeq, " ", "-")
	}
	h := append([]string{
		m.First, "Via: SIP/2.0/UDP " + Alice + ";branch=z9hG4bK-" + m.Branch, "From: " + m.From, "To: " + m.To, "Call-ID: " + m.CallID, "CSeq: " + m.CSeq,
	}, m.More...)
	return strings.Join(append(h, fmt.Sprintf("Content-Length: %d", len(m.Body)), "", m.Body), "\r\n")
}

// Play gives messages to the collector as if agents, or HEP sources, had
// captured them.
func (r *Rig) Play(list ...Message) {
	r.t.Helper()
	address := func(s, without string) netip.AddrPort {
		if s == "" {
			s = without
		}
		return netip.MustParseAddrPort(s)
	}
	for _, m := range list {
		if m.Node == "" {
			m.Node = "node-a"
		}
		from := ingest.SourceAgent
		if m.HEP {
			from = ingest.SourceHEP
		}
		it, err := ingest.NewSIP(from, m.Node, m.At.UnixNano(), address(m.Src, Alice), address(m.Dst, Bob), agentv1.Transport_TRANSPORT_UDP, []byte(m.Raw()))
		if err != nil {
			r.t.Fatal(err)
		}
		r.Give(it)
	}
}

// Give hands anything that an agent can send to the collector.
func (r *Rig) Give(it ingest.Item) {
	r.t.Helper()
	if err := r.Router.Route(r.t.Context(), it); err != nil {
		r.t.Fatal(err)
	}
}

// Until waits for something that the collector does by itself.
func (r *Rig) Until(what string, done func() bool) {
	r.t.Helper()
	for end := time.Now().Add(15 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatal("not in time: " + what)
		}
	}
}

// Live waits until a call in progress has n messages, and returns its UUID.
func (r *Rig) Live(callID string, n int) (uuid string) {
	r.t.Helper()
	r.Until("the messages of the call", func() bool {
		rows, _ := r.Hub.Query(nil, access.Everything(), 1000)
		for _, x := range rows {
			if x.CallID == callID && x.Hops == n {
				uuid = x.CallUUID
			}
		}
		return uuid != ""
	})
	return uuid
}

// Media is a stream that a node measured.
type Media struct {
	Node, CallID string
	Src, Dst     string
	At           time.Time
	For          time.Duration // one second when zero
	SSRC         uint32
	Packets      uint64
	Lost         uint64  // of those that were expected
	Jitter       float64 // milliseconds; 1.5 when zero
	Back         bool    // from the callee
	CNAME        string  // with one, there is a report of its sender too
}

// PlayMedia gives a stream to the collector as if an agent had measured it.
func (r *Rig) PlayMedia(m Media) {
	r.t.Helper()
	end := func(s string) *agentv1.Endpoint {
		a := netip.MustParseAddrPort(s)
		return &agentv1.Endpoint{Ip: a.Addr().AsSlice(), Port: uint32(a.Port())}
	}
	jitter, way := 1.5, agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER
	if m.Back {
		way = agentv1.Direction_DIRECTION_ANSWERER_TO_OFFERER
	}
	if m.Jitter != 0 {
		jitter = m.Jitter
	}
	if m.For == 0 {
		m.For = time.Second
	}
	key := &agentv1.FlowKey{Src: end(m.Src), Dst: end(m.Dst)}
	it, err := ingest.FromFlowSnapshot(m.Node, &agentv1.FlowSnapshot{
		Key: key, CallId: []byte(m.CallID), Direction: way,
		Stats: &agentv1.RtpStats{
			Packets: m.Packets, Received: m.Packets, Expected: m.Packets + m.Lost, Lost: m.Lost, Ssrc: m.SSRC, FirstAtNs: m.At.UnixNano(), LastAtNs: m.At.Add(m.For).UnixNano(), ClockRate: 8000, JitterMs: &jitter,
		},
	})
	if err != nil {
		r.t.Fatal(err)
	}
	r.Give(it)
	if m.CNAME == "" {
		return
	}
	it, err = ingest.FromRTCP(ingest.SourceAgent, m.Node, "", &agentv1.RtcpReport{
		TsNs: m.At.Add(m.For).UnixNano(), Src: key.Src, Dst: key.Dst, Flow: key, CallId: []byte(m.CallID),
		Packets: []*agentv1.RtcpPacket{{Type: 200, Ssrc: m.SSRC, Sender: &agentv1.RtcpSenderInfo{PacketCount: uint32(m.Packets)}}, {Type: 202, Ssrc: m.SSRC, Cname: &m.CNAME}},
	})
	if err != nil {
		r.t.Fatal(err)
	}
	r.Give(it)
}
