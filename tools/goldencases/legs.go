// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"net/netip"
	"strings"
	"time"
)

// Cases of the legs of a call (spec 007, contracts/methods.md). A server
// ends the call of A and starts another one to B, with its own Call-ID.

// anID is a Session-ID; none stands for the side that is not known yet.
const (
	anID = "ab30317f1a784dc48ff824d0d3715d86"
	none = "00000000000000000000000000000000"
)

// legOf is one leg: id gives its Call-ID and tags.
func legOf(id string, from, to netip.AddrPort, invite ...string) *dialog {
	d := newDialog(id)
	d.a, d.b, d.invite = from, to, invite
	return d
}

// bridged is a call through the server: a leg on each side.
func bridged(id string, invite ...string) []*dialog {
	return []*dialog{legOf("in-"+id, uaA, pxA, invite...), legOf("out-"+id, pxA, uaB, invite...)}
}

// withNumbers gives both sides of a call their numbers.
func withNumbers(links []*dialog, caller, callee string) []*dialog {
	for _, d := range links {
		d.alice, d.bob = caller, callee
	}
	return links
}

// bySimilarity turns the method on, which is off at first.
const bySimilarity = `{
  "format": 1,
  "correlation": {
    "methods": {"similarity": true}
  }
}
`

// later is a voice whose packets go on from those that a stream already had.
func later(v voice, sent int) voice {
	v.from, v.sent = 0, sent
	return v
}

// signal runs calls through the server without media.
func (s *mnScenario) signal(t time.Time, links []*dialog, length time.Duration) time.Time {
	none := make([]string, len(links))
	return s.end(s.begin(t, links, none, none).Add(length), links, 2)
}

// hop is a stream between two addresses.
type hop struct{ from, to netip.AddrPort }

var (
	mediaPC = netip.MustParseAddrPort("203.0.113.10:30004") // of the server, towards a third one
	mediaPX = netip.MustParseAddrPort("203.0.113.11:30002") // its other address, towards B
	mediaB2 = netip.MustParseAddrPort("198.51.100.21:20000")
	aToPx   = hop{mediaA, mediaPA}
	pxToB   = hop{mediaPB, mediaB}
	silent  = func(int) bool { return true }
)

func (h hop) back() hop { return hop{h.to, h.from} }

// speaker is somebody's voice in PCMU.
func speaker(n uint32) voice {
	v := pcmu.of(n * 0x11111111)
	v.talk = n
	return v
}

func (v voice) at(i int) voice { v.from = i; return v }

// relay sends the same audio by each of the hops, a millisecond later in the
// next one: what a server does when it does not change the codec.
func (s *mnScenario) relay(t time.Time, v voice, length time.Duration, hops ...hop) {
	for i, h := range hops {
		v.ssrc += uint32(i) << 4
		s.voice(t.Add(time.Duration(i)*ms), h.from, h.to, v, length)
	}
}

// anchored runs a call through the server, which has the media, up to its
// answer.
func (s *mnScenario) anchored(t time.Time, id string, out netip.AddrPort) ([]*dialog, time.Time) {
	links := bridged(id)
	return links, s.begin(t, links, []string{audio(mediaA, 0), audio(out, 0)}, []string{audio(mediaPA, 0), audio(mediaB, 0)})
}

// talk is a conversation of five seconds through the server.
func (s *mnScenario) talk(id string, a, b voice) {
	links, t := s.anchored(start, id, mediaPB)
	s.relay(t, a, 5*time.Second, aToPx, pxToB)
	s.relay(t.Add(5*ms), b, 5*time.Second, pxToB.back(), aToPx.back())
	s.end(t.Add(5*time.Second), links, 2)
}

var legCases = []mnCase{
	{
		id: "legs-b2bua", desc: "A server that starts another call and copies no header. Its audio passes unchanged: the two legs are linked by it.",
		tags: []string{"legs"}, reqs: []string{"007/FR-015"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) { s.talk("b2bu", speaker(1), speaker(2)) },
	},
	{
		id: "legs-b2bua-two-nodes", desc: "The same, but each leg is seen by one node only, at each phone, and the clock of the second node is 40 ms ahead.",
		tags: []string{"legs", "multi-node", "clock-skew"}, reqs: []string{"007/FR-001", "007/FR-015"}, nodes: []mnNode{atA, atB}, skews: map[string]int64{"node-b": 40000},
		build: func(s *mnScenario) { s.talk("b2b2", speaker(1), speaker(2)) },
	},
	{
		id: "legs-b2bua-silence", desc: "Both sides are in silence for a second and a half before they speak: silence is not compared, and the legs are linked by what comes after.",
		tags: []string{"legs"}, reqs: []string{"007/FR-015"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			a, b := speaker(1), speaker(2)
			a.quiet = func(i int) bool { return i < 75 }
			b.quiet = a.quiet
			s.talk("b2bs", a, b)
		},
	},
	{
		id: "legs-b2bua-only-silence", desc: "Nobody speaks: every payload is the same, and there is nothing to compare.",
		tags: []string{"legs"}, reqs: []string{"007/FR-015", "007/FR-016"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			a, b := speaker(1), speaker(2)
			a.quiet, b.quiet = silent, silent
			s.talk("b2bm", a, b)
		},
	},
	{
		id: "legs-b2bua-two-addresses", desc: "The server has one address towards A and another towards B. An administrator defined both as one host.",
		tags: []string{"legs"}, reqs: []string{"007/FR-015"}, nodes: []mnNode{{name: "node-a", addr: pxA.Addr(), more: mediaPX.Addr()}},
		defs: `{
  "format": 1,
  "correlation": {
    "hosts": [
      {"name": "pbx", "addresses": ["203.0.113.10", "203.0.113.11"]}
    ]
  }
}
`,
		build: func(s *mnScenario) {
			links, t := s.anchored(start, "b2ba", mediaPX)
			s.relay(t, speaker(1), 5*time.Second, aToPx, hop{mediaPX, mediaB})
			s.relay(t.Add(5*ms), speaker(2), 5*time.Second, hop{mediaB, mediaPX}, aToPx.back())
			s.end(t.Add(5*time.Second), links, 2)
		},
	},
	{
		id: "legs-b2bua-queue", desc: "A waits in a queue for eight seconds and hears music, and then the server calls B. The audio of A, which had started long before, goes on in the new leg.",
		tags: []string{"legs"}, reqs: []string{"007/FR-011"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			links := bridged("queu")
			t := s.begin(start, links[:1], []string{audio(mediaA, 0)}, []string{audio(mediaPA, 0)})
			s.relay(t, speaker(1), 13*time.Second, aToPx)
			s.relay(t, speaker(3), 8*time.Second, aToPx.back())
			s.begin(t.Add(8*time.Second-1040*ms), links[1:], []string{audio(mediaPB, 0)}, []string{audio(mediaB, 0)})
			t = t.Add(8 * time.Second)
			s.relay(t.Add(ms), speaker(1).at(400), 5*time.Second, pxToB)
			s.relay(t.Add(2*ms), speaker(2), 5*time.Second, pxToB.back())
			s.voice(t.Add(3*ms), mediaPA, mediaA, later(speaker(2).of(speaker(3).ssrc), 400), 5*time.Second)
			s.end(t.Add(5*time.Second), links, 2)
		},
	},
	{
		id: "legs-shared-recording", desc: "Two callers hear the same recording at the same time, in silence. Each pair of legs has the same audio as the others, so none is linked.",
		tags: []string{"legs"}, reqs: []string{"007/FR-005", "007/FR-015"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			quiet := speaker(1)
			quiet.quiet = silent
			for i, id := range []string{"rec1", "rec2"} {
				at := start.Add(time.Duration(i) * 10 * ms)
				port := func(ep netip.AddrPort) netip.AddrPort { return netip.AddrPortFrom(ep.Addr(), ep.Port()+uint16(100*i)) }
				a, pa, pb, b := port(mediaA), port(mediaPA), port(mediaPB), port(mediaB)
				links := bridged(id)
				t := s.begin(at, links, []string{audio(a, 0), audio(pb, 0)}, []string{audio(pa, 0), audio(b, 0)})
				s.relay(t, quiet, 5*time.Second, hop{a, pa}, hop{pb, b})
				s.relay(t.Add(5*ms), speaker(4), 5*time.Second, hop{b, pb}, hop{pa, a})
				s.end(t.Add(5*time.Second), links, 2)
			}
		},
	},
	{
		id: "legs-transcoding", desc: "PCMU on one side of the server and G.729 on the other: the payloads cannot be compared. An administrator turned similarity on, and it links the legs.",
		tags: []string{"legs"}, reqs: []string{"007/FR-003", "007/FR-016"}, nodes: []mnNode{nodeA}, defs: bySimilarity,
		build: func(s *mnScenario) {
			links := withNumbers(bridged("tran"), "5550101", "5550102")
			t := s.begin(start, links, []string{audio(mediaA, 0), audio(mediaPB, 18)}, []string{audio(mediaPA, 0), audio(mediaB, 18)})
			a, b := g729.of(0x55555555), g729.of(0x66666666)
			a.talk, b.talk = 5, 6
			s.relay(t, speaker(1), 5*time.Second, aToPx)
			s.relay(t.Add(20*ms), a, 5*time.Second, pxToB)
			s.relay(t.Add(5*ms), b, 5*time.Second, pxToB.back())
			s.relay(t.Add(25*ms), speaker(2), 5*time.Second, aToPx.back())
			s.end(t.Add(5*time.Second), links, 2)
		},
	},
	{
		id: "legs-same-number", desc: "Three calls to one number through a server that copies nothing, with similarity on. The first two are of one caller and begin at the same moment: each leg resembles two others as much, and none is linked. The third one, of the same caller two seconds and a half later, is linked.",
		tags: []string{"legs"}, reqs: []string{"007/FR-003", "007/FR-005"}, nodes: []mnNode{nodeA}, defs: bySimilarity,
		build: func(s *mnScenario) {
			for _, x := range []struct {
				id    string
				after time.Duration
			}{{"one1", 0}, {"two2", 10 * ms}, {"six6", 2500 * ms}} {
				s.signal(start.Add(x.after), withNumbers(bridged(x.id), "5550101", "5550102"), 5*time.Second)
			}
		},
	},
	{
		id: "legs-srtp", desc: "The side of A is encrypted with SRTP and the other one is not: the payloads cannot be compared.",
		tags: []string{"legs"}, reqs: []string{"007/FR-016"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			secure := func(ep netip.AddrPort) string {
				return sdp(ep, 1, "RTP/SAVP", []int{0}, "crypto:1 AES_CM_128_HMAC_SHA1_80 inline:"+strings.Repeat("A", 40))
			}
			links := bridged("srtp")
			t := s.begin(start, links, []string{secure(mediaA), audio(mediaPB, 0)}, []string{secure(mediaPA), audio(mediaB, 0)})
			s.relay(t, speaker(5), 5*time.Second, aToPx)
			s.relay(t.Add(ms), speaker(1), 5*time.Second, pxToB)
			s.relay(t.Add(5*ms), speaker(2), 5*time.Second, pxToB.back())
			s.relay(t.Add(6*ms), speaker(6), 5*time.Second, aToPx.back())
			s.end(t.Add(5*time.Second), links, 2)
		},
	},
	{
		id: "legs-blind-transfer", desc: "A talks to B through the server, and B transfers A to C with REFER. The server calls C, and only then ends the leg of B. The audio of A goes on in the third leg.",
		tags: []string{"legs"}, reqs: []string{"007/FR-011", "007/FR-015"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			links, t := s.anchored(start, "blnd", mediaPB)
			s.relay(t, speaker(1), 11*time.Second, aToPx)
			s.relay(t.Add(ms), speaker(1).of(0x11111121), 6*time.Second, pxToB)
			s.relay(t.Add(5*ms), speaker(2), 6*time.Second, pxToB.back(), aToPx.back())
			ab := links[1]
			at := t.Add(4 * time.Second)
			s.say(at, ab, false, ab.msg("REFER sip:"+pxA.String()+" SIP/2.0", "REFER", 1, false, true, []string{"Refer-To: <sip:carol@example.com>"}, ""))
			s.say(at.Add(20*ms), ab, true, ab.msg("SIP/2.0 202 Accepted", "REFER", 1, false, true, nil, ""))
			c := legOf("last-blnd", pxA, uaB2)
			c.bob = "carol"
			s.begin(at.Add(100*ms), []*dialog{c}, []string{audio(mediaPC, 0)}, []string{audio(mediaB2, 0)})
			t = t.Add(6 * time.Second)
			toC := hop{mediaPC, mediaB2}
			s.relay(t.Add(ms), speaker(1).at(300), 5*time.Second, toC)
			s.voice(t.Add(2*ms), mediaB2, mediaPC, speaker(7), 5*time.Second)
			s.voice(t.Add(3*ms), mediaPA, mediaA, later(speaker(7).of(speaker(2).ssrc+16), 300), 5*time.Second)
			s.end(t.Add(200*ms), links[1:], 2)
			s.end(t.Add(5*time.Second), []*dialog{links[0], c}, 2)
		},
	},
	{
		id: "legs-x-cid", desc: "A call through a server that starts another one and copies X-CID. Each leg is seen by one node only.",
		tags: []string{"legs", "multi-node"}, reqs: []string{"007/FR-001", "007/FR-002"}, nodes: []mnNode{atA, atB},
		build: func(s *mnScenario) { s.signal(start, bridged("xcid", "X-CID: 20260115-0001"), 5*time.Second) },
	},
	{
		id: "legs-x-cid-call-id", desc: "A server that writes the Call-ID of the call that it receives in the X-CID of the call that it makes. The first leg has no such header.",
		tags: []string{"legs"}, reqs: []string{"007/FR-002", "007/FR-012"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			in := legOf("in-named", uaA, pxA)
			s.signal(start, []*dialog{in, legOf("out-named", pxA, uaB, "X-CID: "+in.callID)}, 5*time.Second)
		},
	},
	{
		id: "legs-session-id", desc: "A call through a server that starts another one and keeps the Session-ID of RFC 7989, whose sides are written in the other order on the second leg.",
		tags: []string{"legs"}, reqs: []string{"007/FR-002"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			links := bridged("sess")
			links[0].invite = []string{"Session-ID: " + anID + ";remote=" + none}
			links[1].invite = []string{"Session-ID: " + none + ";remote=" + anID}
			s.signal(start, links, 5*time.Second)
		},
	},
	{
		id: "legs-constant-header", desc: "A server that puts the same X-CID in every call. Two calls at the same time are linked at first; when the value comes back ten seconds after both ended, it is known to be constant and the link is withdrawn.",
		tags: []string{"legs"}, reqs: []string{"007/FR-014"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			const same = "X-CID: pbx-1"
			one, two := legOf("one-cons", uaA, pxA, same), legOf("two-cons", pxA, uaB, same)
			s.signal(start, []*dialog{one}, 5*time.Second)
			t := s.signal(start.Add(2*time.Second), []*dialog{two}, 5*time.Second)
			t = s.signal(t.Add(10*time.Second), []*dialog{legOf("three-cons", uaA, pxA, same)}, 3*time.Second)
			s.signal(t.Add(time.Second), []*dialog{legOf("four-cons", pxA, uaB, same)}, 3*time.Second)
		},
	},
	{
		id: "legs-second-carrier", desc: "A server whose first carrier answers 503 tries a second one: three legs with one X-CID.",
		tags: []string{"legs"}, reqs: []string{"007/FR-002", "007/FR-004"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			const id = "X-CID: 20260115-0002"
			in, first, second := legOf("in-2car", uaA, pxA, id), legOf("one-2car", pxA, uaB, id), legOf("two-2car", pxA, uaB2, id)
			s.ask(start, in, "INVITE", 1, "")
			s.ask(start.Add(4*ms), first, "INVITE", 1, "")
			s.reply(start.Add(60*ms), first, "503 Service Unavailable", "INVITE", 1, "")
			s.ask(start.Add(70*ms), first, "ACK", 1, "")
			s.ask(start.Add(80*ms), second, "INVITE", 1, "")
			s.reply(start.Add(200*ms), second, "180 Ringing", "INVITE", 1, "")
			s.reply(start.Add(204*ms), in, "180 Ringing", "INVITE", 1, "")
			s.reply(start.Add(1000*ms), second, "200 OK", "INVITE", 1, "")
			s.reply(start.Add(1004*ms), in, "200 OK", "INVITE", 1, "")
			s.ask(start.Add(1030*ms), in, "ACK", 1, "")
			s.ask(start.Add(1034*ms), second, "ACK", 1, "")
			s.end(start.Add(6*time.Second), []*dialog{in, second}, 2)
		},
	},
	{
		id: "legs-attended-transfer", desc: "A talks to B, calls C, and transfers B to C: the new call of B names with Replaces the one between A and C.",
		tags: []string{"legs", "multi-node"}, reqs: []string{"007/FR-002"}, nodes: []mnNode{atA, {name: "node-b", addr: uaB.Addr(), more: uaB2.Addr()}},
		build: func(s *mnScenario) {
			none := []string{""}
			ab, ac := legOf("talk-atxf", uaA, uaB), legOf("asks-atxf", uaA, uaB2)
			ac.bob = "carol"
			s.begin(start, []*dialog{ab}, none, none)
			t := s.begin(start.Add(4*time.Second), []*dialog{ac}, none, none).Add(3 * time.Second)
			s.ask(t, ab, "REFER", 2, "", "Refer-To: <sip:carol@example.com?Replaces="+ac.callID+"%3Bto-tag%3D"+ac.toTag+"%3Bfrom-tag%3D"+ac.fromTag+">", "Referred-By: <sip:alice@example.org>")
			s.reply(t.Add(20*ms), ab, "202 Accepted", "REFER", 2, "")
			bc := legOf("last-atxf", uaB, uaB2, "Replaces: "+ac.callID+";to-tag="+ac.toTag+";from-tag="+ac.fromTag)
			bc.alice, bc.bob = "bob", "carol"
			t = s.begin(t.Add(60*ms), []*dialog{bc}, none, none)
			s.end(t.Add(50*ms), []*dialog{ab}, 3)
			s.end(t.Add(80*ms), []*dialog{ac}, 2)
			s.end(t.Add(5*time.Second), []*dialog{bc}, 2)
		},
	},
	{
		id: "legs-proxy-same-call-id", desc: "A proxy keeps the Call-ID: it is one call, also with an X-CID, and there is nothing to link.",
		tags: []string{"legs"}, reqs: []string{"007/FR-002"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			links := through("prox")
			links[0].invite = []string{"X-CID: 20260115-0003"}
			links[1].invite = links[0].invite
			s.signal(start, links, 5*time.Second)
		},
	},
	{
		id: "legs-conference", desc: "Four people call a conference whose server gives them the same X-CID: one group of four legs.",
		tags: []string{"legs"}, reqs: []string{"007/FR-004"}, nodes: []mnNode{nodeA},
		build: func(s *mnScenario) {
			const room = "X-CID: 20260115-room-7"
			for i, from := range []netip.AddrPort{uaA, uaB, uaB2, netip.MustParseAddrPort("192.0.2.14:5060")} {
				d := legOf([]string{"one", "two", "three", "four"}[i]+"-conf", from, pxA, room)
				d.bob = "room-7"
				s.signal(start.Add(time.Duration(i)*2*time.Second), []*dialog{d}, 12*time.Second-time.Duration(i)*time.Second)
			}
		},
	},
}
