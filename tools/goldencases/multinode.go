// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"cmp"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// Multi-node cases of the collector (spec 002 T030). Each observation
// point is one pcapng interface named with its node ID; a frame is
// written to every node whose address sends or receives it, stamped with
// that node's clock. The assembly golden stage replays them.

var (
	uaA   = netip.MustParseAddrPort("192.0.2.10:5060")
	uaB   = netip.MustParseAddrPort("198.51.100.20:5060")
	uaB2  = netip.MustParseAddrPort("198.51.100.21:5060")
	pxA   = netip.MustParseAddrPort("203.0.113.10:5060")
	pxB   = netip.MustParseAddrPort("203.0.113.20:5060")
	pxC   = netip.MustParseAddrPort("203.0.113.30:5060")
	link  = 2 * time.Millisecond // delay of every link
	media = map[netip.AddrPort]netip.AddrPort{
		uaA: netip.MustParseAddrPort("192.0.2.10:10000"), uaB: netip.MustParseAddrPort("198.51.100.20:20000"),
		uaB2: netip.MustParseAddrPort("198.51.100.21:20000"),
	}
)

type mnNode struct {
	name string
	addr netip.Addr
	more netip.Addr // another one that it sees, if valid
}

type mnFrame struct {
	node int
	t    time.Time
	data []byte
}

// mnCase is one multi-node case.
type mnCase struct {
	id, desc string
	tags     []string
	reqs     []string
	nodes    []mnNode
	skews    map[string]int64      // node → µs (clock_skews)
	series   map[string][][2]int64 // node → [t_us, offset_us] (clock_offsets)
	drops    map[string][2]int64   // node → from, to in µs (node_drops)
	delay    time.Duration         // of every link, if it is not the usual one
	defs     string                // definitions.json
	build    func(s *mnScenario)
}

type mnScenario struct {
	c      *mnCase
	lost   bool // what is sent is lost after its first node
	unseen bool // what is sent passes by no node
	frames []mnFrame
	ipID   uint16
}

// offset returns a node's clock offset at t (linear in the series).
func (s *mnScenario) offset(node string, t time.Time) time.Duration {
	us := t.Sub(start).Microseconds()
	pts := s.c.series[node]
	if len(pts) == 0 {
		return time.Duration(s.c.skews[node]) * time.Microsecond
	}
	v := pts[len(pts)-1][1]
	if us <= pts[0][0] {
		v = pts[0][1]
	} else {
		for i := 1; i < len(pts); i++ {
			if us < pts[i][0] {
				a, b := pts[i-1], pts[i]
				v = a[1] + (b[1]-a[1])*(us-a[0])/(b[0]-a[0])
				break
			}
		}
	}
	return time.Duration(v) * time.Microsecond
}

func (s *mnScenario) send(t time.Time, src, dst netip.AddrPort, payload []byte) {
	s.ipID++
	b, err := netpkt.Encode(&netpkt.Packet{
		LinkType: netpkt.LinkEthernet, Link: []byte{0x02, 0, 0, 0, 0, 2, 0x02, 0, 0, 0, 0, 1, 0x08, 0x00}, EtherType: netpkt.EtherIPv4,
		IP:      netpkt.IP{Version: 4, Src: src.Addr(), Dst: dst.Addr(), Proto: netpkt.ProtoUDP, TTL: 64, ID: s.ipID},
		UDP:     &netpkt.UDP{SrcPort: src.Port(), DstPort: dst.Port()},
		Payload: payload,
	})
	if err != nil {
		panic(err)
	}
	if s.unseen {
		return
	}
	for i, n := range s.c.nodes {
		switch {
		case n.addr == src.Addr() || n.more == src.Addr():
			s.frames = append(s.frames, mnFrame{i, t.Add(s.offset(n.name, t)), b})
		case n.addr == dst.Addr() || n.more == dst.Addr():
			if s.lost {
				continue
			}
			// The receiver captures it one link delay later.
			at := t.Add(cmp.Or(s.c.delay, link))
			s.frames = append(s.frames, mnFrame{i, at.Add(s.offset(n.name, at)), b})
		}
	}
}

// mnDialog is a call between the caller and a callee.
type mnDialog struct {
	id, callID, fromTag string
}

func newMN(id string) *mnDialog {
	return &mnDialog{id: id, callID: id + "@example.com", fromTag: "f" + id}
}

// route is the path of a request: endpoints from the sender to the
// receiver. label tells forked branches apart after the first hop.
type route struct {
	eps   []netip.AddrPort
	label string
}

func (r route) rev() route {
	out := route{label: r.label + "r"}
	for i := len(r.eps) - 1; i >= 0; i-- {
		out.eps = append(out.eps, r.eps[i])
	}
	return out
}

// branch is the Via branch the sender of hop k uses for a transaction.
func (d *mnDialog) branch(r route, k, cseq int, tx string) string {
	b := fmt.Sprintf("z9hG4bK%s%d%s%d", d.id, cseq, strings.ToLower(tx), k)
	if k > 0 {
		b += r.label
	}
	return b
}

// sipMsg builds one message on hop k of r. A response carries the Vias of
// the request on that hop.
type sipMsg struct {
	start      string
	method     string // CSeq method
	cseq       int
	tx         string // transaction of the branch: the method, INVITE for CANCEL and non-2xx ACK
	fromCallee bool   // a request sent by the callee: tags swapped
	toTag      string
	extra      []string
	body       string
}

func (d *mnDialog) build(r route, k int, m sipMsg) []byte {
	var sb strings.Builder
	sb.WriteString(m.start + "\r\n")
	for j := k; j >= 0; j-- {
		fmt.Fprintf(&sb, "Via: SIP/2.0/UDP %s;branch=%s\r\n", r.eps[j], d.branch(r, j, m.cseq, m.tx))
	}
	from, to := "<sip:5550001@example.com>;tag="+d.fromTag, "<sip:5550002@example.org>"
	if m.toTag != "" {
		to += ";tag=" + m.toTag
	}
	if m.fromCallee {
		from, to = "<sip:5550002@example.org>;tag="+m.toTag, "<sip:5550001@example.com>;tag="+d.fromTag
	}
	fmt.Fprintf(&sb, "Max-Forwards: %d\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d %s\r\n", 70-k, from, to, d.callID, m.cseq, m.method)
	fmt.Fprintf(&sb, "Contact: <sip:%s>\r\n", r.eps[0])
	for _, e := range m.extra {
		sb.WriteString(e + "\r\n")
	}
	if m.body != "" {
		sb.WriteString("Content-Type: application/sdp\r\n")
	}
	fmt.Fprintf(&sb, "Content-Length: %d\r\n\r\n%s", len(m.body), m.body)
	return []byte(sb.String())
}

// request sends a request hop by hop from hop `from` and returns the time
// it reaches the last endpoint. Each proxy answers 100 Trying to INVITEs.
func (s *mnScenario) request(t time.Time, d *mnDialog, r route, from int, m sipMsg) time.Time {
	if m.tx == "" {
		m.tx = m.method
	}
	if m.start == "" {
		m.start = m.method + " sip:5550002@example.org SIP/2.0"
	}
	for k := from; k < len(r.eps)-1; k++ {
		s.send(t, r.eps[k], r.eps[k+1], d.build(r, k, m))
		t = t.Add(link)
		if m.method == "INVITE" && m.toTag == "" && k < len(r.eps)-2 {
			tr := m
			tr.start, tr.toTag, tr.extra, tr.body = "SIP/2.0 100 Trying", "", nil, ""
			s.send(t.Add(time.Millisecond), r.eps[k+1], r.eps[k], d.build(r, k, tr))
		}
		t = t.Add(time.Millisecond) // processing in the proxy
	}
	return t
}

// response sends a response back along r from the last endpoint, down to
// hop `to`, and returns the time it reaches it.
func (s *mnScenario) response(t time.Time, d *mnDialog, r route, to int, m sipMsg) time.Time {
	if m.tx == "" {
		m.tx = m.method
	}
	for k := len(r.eps) - 2; k >= to; k-- {
		s.send(t, r.eps[k+1], r.eps[k], d.build(r, k, m))
		t = t.Add(link + time.Millisecond)
	}
	return t
}

func offer(ep netip.AddrPort) string {
	m := media[ep]
	return fmt.Sprintf("v=0\r\no=- 1000 1 IN IP4 %[1]s\r\ns=-\r\nc=IN IP4 %[1]s\r\nt=0 0\r\nm=audio %[2]d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\n", m.Addr(), m.Port())
}

func resp(status int, phrase, method string, cseq int, toTag string) sipMsg {
	return sipMsg{start: fmt.Sprintf("SIP/2.0 %d %s", status, phrase), method: method, cseq: cseq, toTag: toTag}
}

// basicCall runs INVITE, 180, 200, ACK, then a BYE from the caller after
// talk, along r, and returns the end time.
func (s *mnScenario) basicCall(t time.Time, d *mnDialog, r route, talk time.Duration) time.Time {
	callee := r.eps[len(r.eps)-1]
	t = s.request(t, d, r, 0, sipMsg{method: "INVITE", cseq: 1, body: offer(r.eps[0])})
	s.response(t.Add(100*time.Millisecond), d, r, 0, resp(180, "Ringing", "INVITE", 1, "t"+d.id))
	ok := resp(200, "OK", "INVITE", 1, "t"+d.id)
	ok.body = offer(callee)
	t = s.response(t.Add(2*time.Second), d, r, 0, ok)
	s.request(t.Add(5*time.Millisecond), d, r, 0, sipMsg{method: "ACK", cseq: 1, toTag: "t" + d.id})
	t = s.request(t.Add(talk), d, r, 0, sipMsg{method: "BYE", cseq: 2, toTag: "t" + d.id})
	return s.response(t.Add(5*time.Millisecond), d, r, 0, resp(200, "OK", "BYE", 2, "t"+d.id))
}

var (
	nodeA = mnNode{name: "node-a", addr: pxA.Addr()}
	nodeB = mnNode{name: "node-b", addr: pxB.Addr()}
	nodeC = mnNode{name: "node-c", addr: pxC.Addr()}
	reqs  = []string{"002/FR-005", "002/FR-007", "002/FR-008", "002/FR-009"}
)

var mnCases = []mnCase{
	{
		id: "two-node-skew-40ms", desc: "A call through two proxies whose capture clocks differ by 40 ms; the ACK follows the 200 OK after correction.",
		tags: []string{"multi-node", "clock-skew"}, reqs: reqs, nodes: []mnNode{nodeA, nodeB}, skews: map[string]int64{"node-b": 40000},
		build: func(s *mnScenario) {
			s.basicCall(start, newMN("2n40"), route{eps: []netip.AddrPort{uaA, pxA, pxB, uaB}}, 5*time.Second)
		},
	},
	{
		id: "three-node-skew-50ms", desc: "A call through three proxies with clock offsets of +30 ms and -50 ms against the first.",
		tags: []string{"multi-node", "clock-skew"}, reqs: reqs, nodes: []mnNode{nodeA, nodeB, nodeC},
		skews: map[string]int64{"node-b": 30000, "node-c": -50000},
		build: func(s *mnScenario) {
			s.basicCall(start, newMN("3n50"), route{eps: []netip.AddrPort{uaA, pxA, pxB, pxC, uaB}}, 5*time.Second)
		},
	},
	{
		id: "clock-drift", desc: "A 20-second call through two proxies; the second node's clock drifts by 1 ms per second and its measured offsets are interpolated.",
		tags: []string{"multi-node", "clock-skew"}, reqs: reqs, nodes: []mnNode{nodeA, nodeB},
		series: map[string][][2]int64{"node-b": {{0, 0}, {30000000, 30000}}},
		build: func(s *mnScenario) {
			s.basicCall(start, newMN("drft"), route{eps: []netip.AddrPort{uaA, pxA, pxB, uaB}}, 20*time.Second)
		},
	},
	{
		id: "clock-step", desc: "The second node's clock steps by 200 ms in the middle of a call; values on each side of the step are not interpolated.",
		tags: []string{"multi-node", "clock-skew"}, reqs: append(reqs, "002/FR-010"), nodes: []mnNode{nodeA, nodeB},
		series: map[string][][2]int64{"node-b": {{0, 0}, {5000000, 0}, {5000001, 200000}}},
		build: func(s *mnScenario) {
			s.basicCall(start, newMN("step"), route{eps: []netip.AddrPort{uaA, pxA, pxB, uaB}}, 8*time.Second)
		},
	},
	{
		id: "forked-invite", desc: "A proxy forks an INVITE to two contacts; both ring, the second answers and the first is cancelled.",
		tags: []string{"forked"}, reqs: []string{"002/FR-005", "002/FR-008"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			d := newMN("fork")
			r1 := route{eps: []netip.AddrPort{uaA, pxA, uaB}, label: "x"}
			r2 := route{eps: []netip.AddrPort{uaA, pxA, uaB2}, label: "y"}
			inv := sipMsg{method: "INVITE", cseq: 1, body: offer(uaA)}
			t := s.request(start, d, r1, 0, inv)
			s.request(start.Add(link+time.Millisecond), d, r2, 1, inv)
			s.response(t.Add(80*time.Millisecond), d, r1, 0, resp(180, "Ringing", "INVITE", 1, "t1fork"))
			s.response(t.Add(90*time.Millisecond), d, r2, 0, resp(180, "Ringing", "INVITE", 1, "t2fork"))
			ok := resp(200, "OK", "INVITE", 1, "t2fork")
			ok.body = offer(uaB2)
			t = s.response(t.Add(1500*time.Millisecond), d, r2, 0, ok)
			s.request(t.Add(-2*time.Millisecond), d, r1, 1, sipMsg{method: "CANCEL", tx: "INVITE", cseq: 1})
			s.response(t.Add(3*time.Millisecond), d, r1, 1, resp(200, "OK", "CANCEL", 1, ""))
			rt := resp(487, "Request Terminated", "INVITE", 1, "t1fork")
			rt.tx = "INVITE"
			s.response(t.Add(4*time.Millisecond), d, r1, 1, rt)
			s.request(t.Add(7*time.Millisecond), d, r1, 1, sipMsg{method: "ACK", tx: "INVITE", cseq: 1, toTag: "t1fork"})
			s.request(t.Add(5*time.Millisecond), d, r2, 0, sipMsg{method: "ACK", cseq: 1, toTag: "t2fork"})
			t = s.request(t.Add(4*time.Second), d, r2, 0, sipMsg{method: "BYE", cseq: 2, toTag: "t2fork"})
			s.response(t, d, r2, 0, resp(200, "OK", "BYE", 2, "t2fork"))
		},
	},
	{
		id: "cancel-race", desc: "The caller cancels while the callee answers: the 200 OK crosses the CANCEL, the call is confirmed and then ended with a BYE.",
		tags: []string{}, reqs: []string{"002/FR-005", "002/FR-008"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			d := newMN("racx")
			r := route{eps: []netip.AddrPort{uaA, pxA, uaB}}
			t := s.request(start, d, r, 0, sipMsg{method: "INVITE", cseq: 1, body: offer(uaA)})
			s.response(t.Add(100*time.Millisecond), d, r, 0, resp(180, "Ringing", "INVITE", 1, "tracx"))
			cancelAt := t.Add(3 * time.Second)
			s.request(cancelAt, d, r, 0, sipMsg{method: "CANCEL", tx: "INVITE", cseq: 1})
			ok := resp(200, "OK", "INVITE", 1, "tracx")
			ok.body = offer(uaB)
			end := s.response(cancelAt.Add(time.Millisecond), d, r, 0, ok)
			s.response(cancelAt.Add(4*time.Millisecond), d, r, 0, resp(200, "OK", "CANCEL", 1, ""))
			s.request(end.Add(5*time.Millisecond), d, r, 0, sipMsg{method: "ACK", cseq: 1, toTag: "tracx"})
			t = s.request(end.Add(50*time.Millisecond), d, r, 0, sipMsg{method: "BYE", cseq: 2, toTag: "tracx"})
			s.response(t, d, r, 0, resp(200, "OK", "BYE", 2, "tracx"))
		},
	},
	{
		id: "challenge-then-invite", desc: "The callee challenges the first INVITE with 401; the caller sends a new INVITE with a higher CSeq and the same Call-ID, which is answered.",
		tags: []string{}, reqs: []string{"002/FR-005"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			d := newMN("auth")
			r := route{eps: []netip.AddrPort{uaA, pxA, uaB}}
			t := s.request(start, d, r, 0, sipMsg{method: "INVITE", cseq: 1, body: offer(uaA)})
			ch := resp(401, "Unauthorized", "INVITE", 1, "tch")
			ch.extra = []string{`WWW-Authenticate: Digest realm="example.org", nonce="0a1b2c3d"`}
			t = s.response(t.Add(20*time.Millisecond), d, r, 0, ch)
			s.request(t.Add(time.Millisecond), d, r, 0, sipMsg{method: "ACK", tx: "INVITE", cseq: 1, toTag: "tch"})
			inv := sipMsg{method: "INVITE", cseq: 2, body: offer(uaA), extra: []string{`Authorization: Digest username="5550001", realm="example.org", nonce="0a1b2c3d", uri="sip:5550002@example.org", response="00112233445566778899aabbccddeeff"`}}
			t = s.request(t.Add(30*time.Millisecond), d, r, 0, inv)
			ok := resp(200, "OK", "INVITE", 2, "tauth")
			ok.body = offer(uaB)
			t = s.response(t.Add(1200*time.Millisecond), d, r, 0, ok)
			s.request(t.Add(5*time.Millisecond), d, r, 0, sipMsg{method: "ACK", cseq: 2, toTag: "tauth"})
			t = s.request(t.Add(3*time.Second), d, r, 0, sipMsg{method: "BYE", cseq: 3, toTag: "tauth"})
			s.response(t, d, r, 0, resp(200, "OK", "BYE", 3, "tauth"))
		},
	},
	{
		id: "retransmissions-vs-duplicates", desc: "An INVITE retransmitted after 500 ms through two proxies: copies on both nodes merge, the retransmission on the same node is a separate hop.",
		tags: []string{"multi-node"}, reqs: []string{"002/FR-007"}, nodes: []mnNode{nodeA, nodeB},
		build: func(s *mnScenario) {
			d := newMN("rtx1")
			r := route{eps: []netip.AddrPort{uaA, pxA, pxB, uaB}}
			inv := sipMsg{method: "INVITE", start: "INVITE sip:5550002@example.org SIP/2.0", tx: "INVITE", cseq: 1, body: offer(uaA)}
			// The first INVITE is lost after node-b: no 100 comes back from the callee.
			s.send(start, uaA, pxA, d.build(r, 0, inv))
			s.send(start.Add(3*time.Millisecond), pxA, pxB, d.build(r, 1, inv))
			// Retransmission from the caller after T1, forwarded again.
			s.send(start.Add(500*time.Millisecond), uaA, pxA, d.build(r, 0, inv))
			s.send(start.Add(503*time.Millisecond), pxA, pxB, d.build(r, 1, inv))
			t := s.request(start.Add(506*time.Millisecond), d, r, 2, inv)
			ok := resp(200, "OK", "INVITE", 1, "trtx1")
			ok.body = offer(uaB)
			t = s.response(t.Add(time.Second), d, r, 0, ok)
			s.request(t.Add(5*time.Millisecond), d, r, 0, sipMsg{method: "ACK", cseq: 1, toTag: "trtx1"})
			t = s.request(t.Add(2*time.Second), d, r, 0, sipMsg{method: "BYE", cseq: 2, toTag: "trtx1"})
			s.response(t, d, r, 0, resp(200, "OK", "BYE", 2, "trtx1"))
		},
	},
	{
		id: "partial-call", desc: "A HEP source starts sending in the middle of a call: a re-INVITE and a BYE for a Call-ID whose INVITE was not seen make a partial call, uncorrected.",
		tags: []string{"hep"}, reqs: []string{"002/FR-005"}, nodes: []mnNode{{name: "hep-a", addr: pxA.Addr()}},
		build: func(s *mnScenario) {
			d := newMN("part")
			r := route{eps: []netip.AddrPort{uaA, pxA, uaB}}
			t := s.request(start, d, r, 0, sipMsg{method: "INVITE", cseq: 5, toTag: "tpart", body: offer(uaA)})
			ok := resp(200, "OK", "INVITE", 5, "tpart")
			ok.body = offer(uaB)
			t = s.response(t.Add(50*time.Millisecond), d, r, 0, ok)
			s.request(t.Add(5*time.Millisecond), d, r, 0, sipMsg{method: "ACK", cseq: 5, toTag: "tpart"})
			t = s.request(t.Add(2*time.Second), d, r.rev(), 0, sipMsg{method: "BYE", cseq: 9, fromCallee: true, toTag: "tpart"})
			s.response(t, d, r.rev(), 0, sipMsg{start: "SIP/2.0 200 OK", method: "BYE", cseq: 9, fromCallee: true, toTag: "tpart"})
		},
	},
	{
		id: "hep-node-estimated", desc: "Three calls through an agent node and a HEP-only node whose clock is 30 ms ahead; the HEP node's offset is estimated from messages seen on both.",
		tags: []string{"multi-node", "clock-skew", "hep"}, reqs: []string{"002/FR-007", "002/FR-009"},
		nodes: []mnNode{nodeA, {name: "hep-b", addr: pxB.Addr()}}, skews: map[string]int64{"hep-b": 30000},
		build: func(s *mnScenario) {
			t := start
			for _, id := range []string{"hep1", "hep2", "hep3"} {
				t = s.basicCall(t, newMN(id), route{eps: []netip.AddrPort{uaA, pxA, pxB, uaB}}, 3*time.Second).Add(time.Second)
			}
		},
	},
}

// writeMultiNode writes the multi-node cases under root.
func writeMultiNode(root string, cases []mnCase) {
	for i := range cases {
		c := &cases[i]
		s := &mnScenario{c: c}
		c.build(s)
		sort.SliceStable(s.frames, func(a, b int) bool { return s.frames[a].t.Before(s.frames[b].t) })
		dir := filepath.Join(root, c.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fail(err)
		}
		f, err := os.Create(filepath.Join(dir, "capture.pcapng"))
		if err != nil {
			fail(err)
		}
		pw, err := pcapio.NewWriter(f, pcapio.WriterOptions{Comments: []string{"synthetic multi-node traffic generated by aztarn"}})
		if err != nil {
			fail(err)
		}
		ifs := make([]int, len(c.nodes))
		for k, n := range c.nodes {
			if ifs[k], err = pw.AddInterface(pcapio.Interface{LinkType: netpkt.LinkEthernet, SnapLen: 65535, Name: n.name}); err != nil {
				fail(err)
			}
		}
		for _, fr := range s.frames {
			if err := pw.WritePacket(&pcapio.Packet{Interface: ifs[fr.node], Time: fr.t, Data: fr.data}); err != nil {
				fail(err)
			}
		}
		if err := pw.Flush(); err != nil {
			fail(err)
		}
		f.Close()
		var y strings.Builder
		fmt.Fprintf(&y, "id: %s\ndescription: %q\ntags: [%s]\norigin: synthetic\nrequirements: [%s]\nprofiles: [conservative, standard, strict]\n",
			c.id, c.desc, strings.Join(c.tags, ", "), strings.Join(c.reqs, ", "))
		if len(c.skews) > 0 {
			var kv []string
			for _, n := range c.nodes {
				if v, ok := c.skews[n.name]; ok {
					kv = append(kv, fmt.Sprintf("%s: %d", n.name, v))
				}
			}
			fmt.Fprintf(&y, "clock_skews: {%s}\n", strings.Join(kv, ", "))
		}
		if len(c.series) > 0 {
			y.WriteString("clock_offsets:\n")
			for _, n := range c.nodes {
				pts, ok := c.series[n.name]
				if !ok {
					continue
				}
				var ps []string
				for _, p := range pts {
					ps = append(ps, fmt.Sprintf("{t_us: %d, offset_us: %d}", p[0], p[1]))
				}
				fmt.Fprintf(&y, "  %s: [%s]\n", n.name, strings.Join(ps, ", "))
			}
		}
		if len(c.drops) > 0 {
			y.WriteString("node_drops:\n")
			for _, n := range c.nodes {
				if d, ok := c.drops[n.name]; ok {
					fmt.Fprintf(&y, "  %s: [{from_us: %d, to_us: %d}]\n", n.name, d[0], d[1])
				}
			}
		}
		y.WriteString("reviewed: false\nreviewed_by: \"\"\n")
		if c.defs != "" {
			if err := os.WriteFile(filepath.Join(dir, "definitions.json"), []byte(c.defs), 0o644); err != nil {
				fail(err)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "case.yaml")); os.IsNotExist(err) {
			if err := os.WriteFile(filepath.Join(dir, "case.yaml"), []byte(y.String()), 0o644); err != nil {
				fail(err)
			}
		}
		fmt.Printf("goldencases: %s: %d frames on %d nodes\n", c.id, len(s.frames), len(c.nodes))
	}
}
