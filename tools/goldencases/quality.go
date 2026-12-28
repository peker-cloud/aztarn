// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/netip"
	"time"
)

// Cases of the analysis (spec 006). A node sees what its address sends and
// receives, as in the other multi-node cases, but here the two sides of a
// server can have their own descriptions and codecs.

var (
	atA     = mnNode{name: "node-a", addr: sigA.Addr()}
	atB     = mnNode{name: "node-b", addr: sigB.Addr()}
	mediaPA = netip.MustParseAddrPort("203.0.113.10:30000") // of the server, towards A
	mediaPB = netip.MustParseAddrPort("203.0.113.10:30002") // and towards B
)

// voice is one direction of the media.
type voice struct {
	pt     uint8
	ptime  int // ms
	size   int // bytes of payload
	ssrc   uint32
	lost   func(i int) bool // between the first node and the next
	skip   func(i int) bool // never sent: a pause of the speaker
	jitter func(i int) time.Duration
	talk   uint32           // who speaks: the audio is only of that one, else all have the same
	from   int              // the first packet of it
	sent   int              // packets that the stream already had
	quiet  func(i int) bool // sent, always with the same payload
}

var (
	pcmu = voice{pt: 0, ptime: 20, size: 160}
	g729 = voice{pt: 18, ptime: 20, size: 20}
)

func (v voice) of(ssrc uint32) voice { v.ssrc = ssrc; return v }

// each tells of every n-th packet.
func each(n int) func(int) bool { return func(i int) bool { return i%n == n-1 } }

func (s *mnScenario) voice(t time.Time, src, dst netip.AddrPort, v voice, length time.Duration) {
	step := time.Duration(v.ptime) * ms
	for i := range int(length / step) {
		at := t.Add(time.Duration(i) * step)
		if v.jitter != nil {
			at = at.Add(v.jitter(i))
		}
		if v.skip != nil && v.skip(i) {
			continue
		}
		s.lost = v.lost != nil && v.lost(i)
		s.send(at, src, dst, rtpPacket(uint16(1000+v.sent+v.from+i), uint32(16000+(v.sent+v.from+i)*v.ptime*8), v.ssrc, v.pt, v.payload(v.from+i)))
		s.lost = false
	}
}

func (v voice) payload(i int) []byte {
	if v.quiet != nil && v.quiet(i) {
		return bytes.Repeat([]byte{0xFF}, v.size)
	}
	if v.talk == 0 {
		return payload(v.size, byte(i))
	}
	b, x := make([]byte, v.size), v.talk<<16|uint32(i+1)
	for k := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[k] = byte(x >> 11)
	}
	return b
}

// both sends media in both directions, B a little later.
func (s *mnScenario) both(t time.Time, a, b netip.AddrPort, from, to voice, length time.Duration) {
	s.voice(t, a, b, from.of(0x11111111), length)
	s.voice(t.Add(5*ms), b, a, to.of(0x22222222), length)
}

func (s *mnScenario) say(t time.Time, d *dialog, fromCaller bool, b []byte) {
	if fromCaller {
		s.send(t, d.a, d.b, b)
	} else {
		s.send(t, d.b, d.a, b)
	}
}

// reply is a response to the caller.
func (s *mnScenario) reply(t time.Time, d *dialog, status, method string, cseq int, body string, extra ...string) {
	s.say(t, d, false, d.msg("SIP/2.0 "+status, method, cseq, true, true, extra, body))
}

func (s *mnScenario) ask(t time.Time, d *dialog, method string, cseq int, body string, extra ...string) {
	if method == "INVITE" {
		extra = append(extra, d.invite...)
	}
	s.say(t, d, true, d.msg(method+" sip:"+d.bob+"@example.com SIP/2.0", method, cseq, true, method != "INVITE" || cseq > 1 && d.hop != "again", extra, body))
}

// begin runs INVITE, 180, 200 and ACK along the links of a call, answered
// after a second. offers and answers are the descriptions on each link.
func (s *mnScenario) begin(t time.Time, links []*dialog, offers, answers []string) time.Time {
	for i, d := range links {
		at := t.Add(time.Duration(i) * 4 * ms)
		s.ask(at, d, "INVITE", 1, offers[i])
	}
	for i := range links {
		k := len(links) - 1 - i
		at := time.Duration(i) * 4 * ms
		s.reply(t.Add(100*ms+at), links[k], "180 Ringing", "INVITE", 1, "")
		s.reply(t.Add(1000*ms+at), links[k], "200 OK", "INVITE", 1, answers[k])
	}
	for i, d := range links {
		s.ask(t.Add(1030*ms+time.Duration(i)*4*ms), d, "ACK", 1, "")
	}
	return t.Add(1040 * ms)
}

func (s *mnScenario) end(t time.Time, links []*dialog, cseq int) time.Time {
	for i, d := range links {
		s.ask(t.Add(time.Duration(i)*4*ms), d, "BYE", cseq, "")
	}
	for i := range links {
		s.reply(t.Add(30*ms+time.Duration(i)*4*ms), links[len(links)-1-i], "200 OK", "BYE", cseq, "")
	}
	return t.Add(200 * ms)
}

func audio(ep netip.AddrPort, pts ...int) string { return sdp(ep, 1, "RTP/AVP", pts) }

// direct is a call between A and B without a server, up to its answer.
func (s *mnScenario) direct(t time.Time, id string, pts ...int) ([]*dialog, time.Time) {
	links := []*dialog{newDialog(id)}
	return links, s.begin(t, links, []string{audio(mediaA, pts...)}, []string{audio(mediaB, pts...)})
}

// through is the same call on both sides of a server.
func through(id string) []*dialog {
	x, y := newDialog(id), newDialog(id)
	x.b, y.a = pxA, pxA
	y.hop = "p"
	return []*dialog{x, y}
}

// receiverReport of what the receiver lost of a stream.
func receiverReport(from, of uint32, fraction float64, lost, highest, jitter uint32) []byte {
	b := make([]byte, 32)
	b[0], b[1] = 0x81, 201
	binary.BigEndian.PutUint16(b[2:], 7)
	binary.BigEndian.PutUint32(b[4:], from)
	binary.BigEndian.PutUint32(b[8:], of)
	binary.BigEndian.PutUint32(b[12:], lost&0xFFFFFF)
	b[12] = byte(fraction * 256)
	binary.BigEndian.PutUint32(b[16:], highest)
	binary.BigEndian.PutUint32(b[20:], jitter)
	return b
}

var qualityCases = []mnCase{
	{
		id: "two-points-loss-between", desc: "A call between two servers with a node on each: node-a sends every packet and one in twenty does not reach node-b, in one direction.",
		tags: []string{"multi-node"}, reqs: []string{"006/FR-001", "006/FR-007"}, nodes: []mnNode{atA, atB}, delay: 20 * ms,
		build: func(s *mnScenario) {
			links, t := s.direct(start, "tpls", 0)
			lossy := pcmu
			lossy.lost = each(20)
			s.both(t, mediaA, mediaB, lossy, pcmu, 12*time.Second)
			s.end(t.Add(12*time.Second), links, 2)
		},
	},
	{
		id: "loss-after-last-point", desc: "The only node sees every packet leave, and the receiver reports by RTCP that it lost 8 %: the loss is after the last observation point.",
		reqs: []string{"006/FR-002", "006/FR-007"}, nodes: []mnNode{atA},
		build: func(s *mnScenario) {
			links, t := s.direct(start, "lalp", 0)
			s.both(t, mediaA, mediaB, pcmu, pcmu, 12*time.Second)
			for i := uint32(1); i <= 2; i++ {
				at := t.Add(time.Duration(i) * 5 * time.Second)
				s.send(at, rtcpPort(mediaB), rtcpPort(mediaA), receiverReport(0x22222222, 0x11111111, 0.08, 20*i, 1000+250*i, 40))
				s.send(at.Add(10*ms), rtcpPort(mediaA), rtcpPort(mediaB), receiverReport(0x11111111, 0x22222222, 0, 0, 1000+250*i, 16))
			}
			s.end(t.Add(12*time.Second), links, 2)
		},
	},
	{
		id: "g729-loss", desc: "A G.729 call that loses one packet in fifty from the callee: the estimated MOS uses the reference values of G.729.",
		reqs: []string{"006/FR-001", "006/FR-003"}, nodes: []mnNode{atB, atA}, delay: 20 * ms,
		build: func(s *mnScenario) {
			links, t := s.direct(start, "g729", 18)
			lossy := g729
			lossy.lost = each(50)
			s.both(t, mediaA, mediaB, g729, lossy, 12*time.Second)
			s.end(t.Add(12*time.Second), links, 2)
		},
	},
	{
		id: "fax-t38", desc: "A voice call that changes to a T.38 fax after four seconds: MOS and the rules about voice do not apply to the fax.",
		reqs: []string{"006/FR-001", "006/FR-003"}, nodes: []mnNode{atA},
		build: func(s *mnScenario) {
			links, t := s.direct(start, "faxt", 0)
			s.both(t, mediaA, mediaB, pcmu, pcmu, 4*time.Second)
			t = t.Add(4 * time.Second)
			fax := func(ep netip.AddrPort) string {
				return fmt.Sprintf("v=0\r\no=- 1000 2 IN IP4 %[1]s\r\ns=-\r\nc=IN IP4 %[1]s\r\nt=0 0\r\nm=image %[2]d udptl t38\r\na=T38FaxVersion:0\r\n", ep.Addr(), ep.Port())
			}
			s.ask(t, links[0], "INVITE", 2, fax(mediaA))
			s.reply(t.Add(30*ms), links[0], "200 OK", "INVITE", 2, fax(mediaB))
			s.ask(t.Add(60*ms), links[0], "ACK", 2, "")
			for i := range 300 { // UDPTL: a number and one page fragment, not RTP
				b := append([]byte{0, byte(i), 0x26, 0x40}, payload(36, byte(i))...)
				s.send(t.Add(100*ms+time.Duration(i)*40*ms), mediaA, mediaB, b)
			}
			s.end(t.Add(13*time.Second), links, 3)
		},
	},
	{
		id: "loss-in-one-minute", desc: "A call of three minutes that loses one packet in eight for thirty seconds of its second minute, and none in the rest.",
		reqs: []string{"006/FR-001", "006/FR-004"}, nodes: []mnNode{atB},
		build: func(s *mnScenario) {
			links, t := s.direct(start, "lmin", 18)
			slow := g729
			slow.ptime, slow.size = 40, 40
			lossy := slow
			lossy.skip = func(i int) bool { return i >= 1750 && i < 2500 && i%8 == 7 } // lost before the only node
			s.both(t, mediaA, mediaB, lossy, slow, 180*time.Second)
			s.end(t.Add(180*time.Second), links, 2)
		},
	},
	{
		id: "no-media", desc: "Two calls between the same addresses: the first has media, so the node is known to see it; the second is answered and has none.",
		reqs: []string{"006/FR-008", "006/FR-025"}, nodes: []mnNode{atA},
		build: func(s *mnScenario) {
			links, t := s.direct(start, "nmd1", 0)
			s.both(t, mediaA, mediaB, pcmu, pcmu, 5*time.Second)
			t = s.end(t.Add(5*time.Second), links, 2)
			links, t = s.direct(t.Add(2*time.Second), "nmd2", 0)
			s.end(t.Add(15*time.Second), links, 2)
		},
	},
	{
		id: "direct-media", desc: "The node is a proxy that sees all the signaling; the media goes directly between the phones. Without having seen it, nothing is said about it.",
		reqs: []string{"006/FR-025"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			links := through("dirm")
			t := s.begin(start, links, []string{audio(mediaA, 0), audio(mediaA, 0)}, []string{audio(mediaB, 0), audio(mediaB, 0)})
			s.both(t, mediaA, mediaB, pcmu, pcmu, time.Second) // passes by no node
			s.end(t.Add(15*time.Second), links, 2)
		},
	},
	{
		id: "direct-media-known-phone", desc: "A phone first calls through the server, which relays its media, and then has a call whose media goes directly: that the phone is known does not make the second path known.",
		reqs: []string{"006/FR-025"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			links := through("dkp1")
			t := s.begin(start, links, []string{audio(mediaA, 0), audio(mediaPB, 0)}, []string{audio(mediaPA, 0), audio(mediaB, 0)})
			s.both(t, mediaA, mediaPA, pcmu, pcmu, 5*time.Second)
			s.both(t.Add(2*ms), mediaPB, mediaB, pcmu, pcmu, 5*time.Second)
			t = s.end(t.Add(5*time.Second), links, 2)
			links = through("dkp2")
			t = s.begin(t.Add(2*time.Second), links, []string{audio(mediaA, 0), audio(mediaA, 0)}, []string{audio(mediaB, 0), audio(mediaB, 0)})
			s.end(t.Add(15*time.Second), links, 2)
		},
	},
	{
		id: "one-direction-observed", desc: "Each side has one address for the signaling and another for the media. The media of the callee takes a route that the node cannot see: it is not one-way media.",
		reqs: []string{"006/FR-025"}, nodes: []mnNode{{name: "node-a", addr: sigA.Addr(), more: netip.MustParseAddr("192.0.2.11")}},
		build: func(s *mnScenario) {
			a, b := netip.MustParseAddrPort("192.0.2.11:10000"), netip.MustParseAddrPort("198.51.100.21:20000")
			links := []*dialog{newDialog("odob")}
			t := s.begin(start, links, []string{audio(a, 0)}, []string{audio(b, 0)})
			s.voice(t, a, b, pcmu.of(0x11111111), 15*time.Second)
			s.unseen = true
			s.voice(t, b, a, pcmu.of(0x22222222), 15*time.Second)
			s.unseen = false
			s.end(t.Add(15*time.Second), links, 2)
		},
	},
	{
		id: "signaling-only", desc: "Only a HEP source sends the signaling of the call: there is no measurement of its media.",
		tags: []string{"hep"}, reqs: []string{"006/FR-025"}, nodes: []mnNode{{name: "hep-a", addr: pxA.Addr()}},
		build: func(s *mnScenario) {
			links := through("sigo")
			t := s.begin(start, links, []string{audio(mediaA, 0), audio(mediaPB, 0)}, []string{audio(mediaPA, 0), audio(mediaB, 0)})
			s.end(t.Add(15*time.Second), links, 2)
		},
	},
	{
		id: "node-drops-data", desc: "The media of the callee stops while the node drops data: what is missing can be on the node, so it is not one-way media.",
		reqs: []string{"006/FR-025"}, nodes: []mnNode{atA}, drops: map[string][2]int64{"node-a": {5_000_000, 13_000_000}},
		build: func(s *mnScenario) {
			links, t := s.direct(start, "drop", 0)
			gap := pcmu
			gap.skip = func(i int) bool { return i >= 150 }
			s.both(t, mediaA, mediaB, pcmu, gap, 16*time.Second)
			s.end(t.Add(16*time.Second), links, 2)
		},
	},
	{
		id: "silence-suppression", desc: "Comfort noise was agreed on and the callee is silent for twenty of its thirty-six seconds: it is neither loss nor one-way media.",
		reqs: []string{"006/FR-001", "006/FR-025"}, nodes: []mnNode{atA},
		build: func(s *mnScenario) {
			links, t := s.direct(start, "sils", 0, 13)
			s.voice(t, mediaA, mediaB, pcmu.of(0x11111111), 36*time.Second)
			talk := pcmu.of(0x22222222)
			s.voice(t.Add(5*ms), mediaB, mediaA, talk, 3*time.Second)
			// The number goes on without a gap; the timestamp jumps.
			for i := range 650 {
				k := 150 + i
				s.send(t.Add(23*time.Second+time.Duration(i)*20*ms), mediaB, mediaA, rtpPacket(uint16(1000+k), uint32(16000+(k+1000)*160), talk.ssrc, 0, payload(160, byte(i))))
			}
			s.end(t.Add(36*time.Second), links, 2)
		},
	},
	{
		id: "ack-timeout", desc: "The callee answers and repeats its 200 for 32 seconds, no ACK arrives, and it ends the call.",
		reqs: []string{"006/FR-008"}, nodes: []mnNode{atB},
		build: func(s *mnScenario) {
			d := newDialog("ackt")
			s.ask(start, d, "INVITE", 1, audio(mediaA, 0))
			s.reply(start.Add(100*ms), d, "180 Ringing", "INVITE", 1, "")
			at, wait := start.Add(time.Second), 500*ms
			for at.Before(start.Add(33 * time.Second)) {
				s.reply(at, d, "200 OK", "INVITE", 1, audio(mediaB, 0))
				at = at.Add(wait)
				wait = min(2*wait, 4*time.Second)
			}
			s.say(start.Add(33*time.Second), d, false, d.msg("BYE sip:alice@example.org SIP/2.0", "BYE", 1, false, true, nil, ""))
		},
	},
	{
		id: "negotiation-failure", desc: "The callee has none of the codecs of the offer and answers 488.",
		reqs: []string{"006/FR-008"}, nodes: []mnNode{atA},
		build: func(s *mnScenario) {
			d := newDialog("nego")
			s.ask(start, d, "INVITE", 1, audio(mediaA, 9))
			s.reply(start.Add(20*ms), d, "100 Trying", "INVITE", 1, "")
			s.reply(start.Add(60*ms), d, "488 Not Acceptable Here", "INVITE", 1, "")
			s.ask(start.Add(80*ms), d, "ACK", 1, "")
		},
	},
	{
		id: "auth-loop", desc: "The credentials are never accepted: five INVITEs in a row, each challenged, and a 403.",
		reqs: []string{"006/FR-008"}, nodes: []mnNode{atB},
		build: func(s *mnScenario) {
			d := newDialog("auth")
			d.hop = "again"
			for i := range 5 {
				t := start.Add(time.Duration(i) * 100 * ms)
				var extra []string
				if i > 0 {
					extra = []string{fmt.Sprintf(`Proxy-Authorization: Digest username="5550001", realm="example.com", nonce="n%d", uri="sip:bob@example.com", response="00112233445566778899aabbccddeeff"`, i)}
				}
				s.ask(t, d, "INVITE", i+1, audio(mediaA, 0), extra...)
				s.reply(t.Add(20*ms), d, "407 Proxy Authentication Required", "INVITE", i+1, "", fmt.Sprintf(`Proxy-Authenticate: Digest realm="example.com", nonce="n%d"`, i+1))
				s.ask(t.Add(40*ms), d, "ACK", i+1, "")
			}
			t := start.Add(500 * ms)
			s.ask(t, d, "INVITE", 6, audio(mediaA, 0))
			s.reply(t.Add(20*ms), d, "403 Forbidden", "INVITE", 6, "")
			s.ask(t.Add(40*ms), d, "ACK", 6, "")
		},
	},
	{
		id: "short-call", desc: "Media in one direction for three seconds: too short to tell.",
		reqs: []string{"006/FR-025"}, nodes: []mnNode{atA},
		build: func(s *mnScenario) {
			links, t := s.direct(start, "shrt", 0)
			s.voice(t, mediaA, mediaB, pcmu.of(0x11111111), 3*time.Second)
			s.end(t.Add(3*time.Second), links, 2)
		},
	},
	{
		id: "high-jitter", desc: "The packets of the caller arrive in groups of ten, as through a busy wireless network: jitter without loss.",
		reqs: []string{"006/FR-001", "006/FR-008"}, nodes: []mnNode{atB},
		build: func(s *mnScenario) {
			links, t := s.direct(start, "jitt", 0)
			grouped := pcmu
			grouped.jitter = func(i int) time.Duration {
				return time.Duration(9-i%10)*20*ms + time.Duration(i%10)*100*time.Microsecond
			}
			s.both(t, mediaA, mediaB, grouped, pcmu, 12*time.Second)
			s.end(t.Add(12*time.Second), links, 2)
		},
	},
	{
		id: "slow-setup", desc: "The first ringing comes nine seconds after the INVITE.",
		reqs: []string{"006/FR-005", "006/FR-008"}, nodes: []mnNode{atA},
		build: func(s *mnScenario) {
			d := newDialog("slow")
			links := []*dialog{d}
			s.ask(start, d, "INVITE", 1, audio(mediaA, 0))
			s.reply(start.Add(20*ms), d, "100 Trying", "INVITE", 1, "")
			s.reply(start.Add(9*time.Second), d, "180 Ringing", "INVITE", 1, "")
			s.reply(start.Add(11*time.Second), d, "200 OK", "INVITE", 1, audio(mediaB, 0))
			s.ask(start.Add(11*time.Second+30*ms), d, "ACK", 1, "")
			t := start.Add(11*time.Second + 40*ms)
			s.both(t, mediaA, mediaB, pcmu, pcmu, 3*time.Second)
			s.end(t.Add(3*time.Second), links, 2)
		},
	},
	{
		id: "transcoding", desc: "A server has G.711 every 20 ms on one side and G.729 every 40 ms on the other: half of the packets is what is expected there, not loss.",
		reqs: []string{"006/FR-001", "006/FR-003"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			links := through("trnc")
			t := s.begin(start, links, []string{audio(mediaA, 0), audio(mediaPB, 18)}, []string{audio(mediaPA, 0), audio(mediaB, 18)})
			far := g729
			far.ptime, far.size = 40, 40
			s.both(t, mediaA, mediaPA, pcmu, pcmu, 12*time.Second)
			s.voice(t.Add(20*ms), mediaPB, mediaB, far.of(0x33333333), 12*time.Second)
			s.voice(t.Add(25*ms), mediaB, mediaPB, far.of(0x44444444), 12*time.Second)
			s.end(t.Add(12*time.Second), links, 2)
		},
	},
	{
		id: "one-way-returns", desc: "In the middle of the call, twelve seconds of what the callee sends are lost before the node: it is one-way media with an end, and half of the packets.",
		reqs: []string{"006/FR-008", "006/FR-025"}, nodes: []mnNode{atA},
		build: func(s *mnScenario) {
			links, t := s.direct(start, "owrt", 0)
			gap := pcmu
			gap.skip = func(i int) bool { return i >= 200 && i < 800 }
			s.both(t, mediaA, mediaB, pcmu, gap, 24*time.Second)
			s.end(t.Add(24*time.Second), links, 2)
		},
	},
	{
		id: "two-trunks-one-call-id", desc: "A call that comes from one trunk and goes to another through a server that keeps its Call-ID: it belongs to both. The rules of the outgoing trunk write the called number, and the general ones the calling number.",
		reqs: []string{"006/FR-022", "006/FR-023", "006/FR-030"}, nodes: []mnNode{nodeA}, defs: twoCarriers,
		build: func(s *mnScenario) {
			links := numbered(through("twot"))
			t := s.begin(start, links, []string{audio(mediaA, 0), audio(mediaPB, 0)}, []string{audio(mediaPA, 0), audio(mediaB, 0)})
			s.both(t, mediaA, mediaPA, pcmu, pcmu, 3*time.Second)
			s.both(t.Add(2*ms), mediaPB, mediaB, pcmu, pcmu, 3*time.Second)
			s.end(t.Add(3*time.Second), links, 2)
		},
	},
	{
		id: "retry-second-carrier", desc: "The first carrier answers 503 and the server tries a second one, which answers: the outgoing trunk is that of the second. A second call is refused by both and goes to the last one tried.",
		reqs: []string{"006/FR-022"}, nodes: []mnNode{nodeA}, defs: twoCarriers,
		build: func(s *mnScenario) {
			try := func(id string) (in, one, two *dialog) {
				links := numbered(through(id))
				again := *links[1]
				again.b, again.hop, again.toTag = netip.MustParseAddrPort("198.51.100.40:5060"), "q", "c"+id
				return links[0], links[1], &again
			}
			refuse := func(t time.Time, d *dialog) {
				s.reply(t, d, "503 Service Unavailable", "INVITE", 1, "")
				s.ask(t.Add(5*ms), d, "ACK", 1, "")
			}
			in, one, two := try("rtr1")
			s.ask(start, in, "INVITE", 1, audio(mediaA, 0))
			s.reply(start.Add(2*ms), in, "100 Trying", "INVITE", 1, "")
			s.ask(start.Add(4*ms), one, "INVITE", 1, audio(mediaPB, 0))
			refuse(start.Add(60*ms), one)
			s.ask(start.Add(80*ms), two, "INVITE", 1, audio(mediaPB, 0))
			for i, d := range []*dialog{two, in} {
				s.reply(start.Add(200*ms+time.Duration(i)*4*ms), d, "180 Ringing", "INVITE", 1, "")
				s.reply(start.Add(1200*ms+time.Duration(i)*4*ms), d, "200 OK", "INVITE", 1, []string{audio(mediaB, 0), audio(mediaPA, 0)}[i])
			}
			in.toTag = two.toTag
			s.ask(start.Add(1230*ms), in, "ACK", 1, "")
			s.ask(start.Add(1234*ms), two, "ACK", 1, "")
			t := start.Add(1240 * ms)
			s.both(t, mediaA, mediaPA, pcmu, pcmu, 2*time.Second)
			s.both(t.Add(2*ms), mediaPB, mediaB, pcmu, pcmu, 2*time.Second)
			t = s.end(t.Add(2*time.Second), []*dialog{in, two}, 2).Add(time.Second)

			in, one, two = try("rtr2")
			s.ask(t, in, "INVITE", 1, audio(mediaA, 0))
			s.ask(t.Add(4*ms), one, "INVITE", 1, audio(mediaPB, 0))
			refuse(t.Add(60*ms), one)
			s.ask(t.Add(80*ms), two, "INVITE", 1, audio(mediaPB, 0))
			refuse(t.Add(140*ms), two)
			refuse(t.Add(150*ms), in)
		},
	},
	{
		id: "early-media-missing", desc: "The carrier announces media before the answer with a 183, and its trunk says that it sends it, but five seconds pass without any. After the answer there is media in both directions.",
		reqs: []string{"006/FR-008", "006/FR-022"}, nodes: []mnNode{nodeA}, defs: `{
  "format": 1,
  "trunks": [
    {"name": "carrier-b", "matches": [{"network": "198.51.100.0/24"}], "early_media_expected": true}
  ]
}
`,
		build: func(s *mnScenario) {
			links := through("emms")
			offers, answers := []string{audio(mediaA, 0), audio(mediaPB, 0)}, []string{audio(mediaPA, 0), audio(mediaB, 0)}
			for i, d := range links {
				s.ask(start.Add(time.Duration(i)*4*ms), d, "INVITE", 1, offers[i])
				s.reply(start.Add(108*ms-time.Duration(i)*4*ms), d, "183 Session Progress", "INVITE", 1, answers[i])
				s.reply(start.Add(5108*ms-time.Duration(i)*4*ms), d, "200 OK", "INVITE", 1, answers[i])
				s.ask(start.Add(5130*ms+time.Duration(i)*4*ms), d, "ACK", 1, "")
			}
			t := start.Add(5140 * ms)
			s.both(t, mediaA, mediaPA, pcmu, pcmu, 3*time.Second)
			s.both(t.Add(2*ms), mediaPB, mediaB, pcmu, pcmu, 3*time.Second)
			s.end(t.Add(3*time.Second), links, 2)
		},
	},
}

// numbered gives both sides of a call a number.
func numbered(links []*dialog) []*dialog {
	for _, d := range links {
		d.alice, d.bob = "05550001", "0005550002"
	}
	return links
}

// twoCarriers are a customer and two carriers. One of them writes the called
// numbers its own way.
const twoCarriers = `{
  "format": 1,
  "trunks": [
    {"name": "customer", "label": "Customer", "matches": [{"network": "192.0.2.0/24"}]},
    {"name": "carrier-b", "label": "Carrier B", "matches": [{"network": "198.51.100.20", "ports": ["5060"]}],
     "numbers": [{"side": "callee", "prefix": "000", "remove": 3, "add": "99"}]},
    {"name": "carrier-c", "label": "Carrier C", "matches": [{"network": "198.51.100.40"}]},
    {"name": "everything-else", "priority": 1, "matches": [{"network": "198.51.0.0/16"}]}
  ],
  "destinations": [{"name": "abroad", "prefixes": ["00"]}, {"name": "national", "prefixes": ["99", "995"]}],
  "numbers": [{"side": "both", "prefix": "0", "min_length": 8, "max_length": 8, "remove": 1, "add": "99"}]
}
`
