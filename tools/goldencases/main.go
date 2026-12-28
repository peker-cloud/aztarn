// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command goldencases writes the synthetic captures of the capture agent's
// golden cases (spec 001 Testing Requirements) and the collector's
// multi-node cases (spec 002) into testdata/golden. Each
// case is a deterministic scenario between documentation addresses; run
// `make golden-add CASE=testdata/golden/<case>` afterwards to produce the
// expected files, then review them.
package main

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/synth"
)

var (
	start   = time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	sigA    = netip.MustParseAddrPort("192.0.2.10:5060")
	sigB    = netip.MustParseAddrPort("198.51.100.20:5060")
	mediaA  = netip.MustParseAddrPort("192.0.2.10:10000")
	mediaB  = netip.MustParseAddrPort("198.51.100.20:20000")
	ms      = time.Millisecond
	payload = func(n int, seed byte) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = seed + byte(i*7)
		}
		return b
	}
)

// scenario collects frames; they are sorted by time before writing.
type scenario struct {
	frames []synth.Frame
	ipID   uint16
}

func (s *scenario) add(t time.Time, p *netpkt.Packet) {
	s.ipID++
	p.LinkType, p.EtherType = netpkt.LinkEthernet, netpkt.EtherIPv4
	p.Link = []byte{0x02, 0, 0, 0, 0, 2, 0x02, 0, 0, 0, 0, 1, 0x08, 0x00}
	p.IP.Version, p.IP.TTL, p.IP.ID = 4, 64, s.ipID
	b, err := netpkt.Encode(p)
	if err != nil {
		panic(err)
	}
	s.frames = append(s.frames, synth.Frame{Time: t, Data: b})
}

func (s *scenario) udp(t time.Time, src, dst netip.AddrPort, b []byte) {
	s.add(t, &netpkt.Packet{
		IP:  netpkt.IP{Src: src.Addr(), Dst: dst.Addr(), Proto: netpkt.ProtoUDP},
		UDP: &netpkt.UDP{SrcPort: src.Port(), DstPort: dst.Port()}, Payload: b,
	})
}

func (s *scenario) tcp(t time.Time, src, dst netip.AddrPort, seq uint32, flags uint16, b []byte) {
	s.add(t, &netpkt.Packet{
		IP:  netpkt.IP{Src: src.Addr(), Dst: dst.Addr(), Proto: netpkt.ProtoTCP},
		TCP: &netpkt.TCP{SrcPort: src.Port(), DstPort: dst.Port(), Seq: seq, Flags: flags | netpkt.TCPAck, Window: 65535}, Payload: b,
	})
}

// dialog holds one call's identifiers.
type dialog struct {
	callID, fromTag, toTag string
	a, b                   netip.AddrPort // signalling
	transport              string
	hop                    string   // sets the branch of a hop between servers apart
	alice, bob             string   // user parts
	invite                 []string // further headers of its INVITEs
}

func newDialog(id string) *dialog {
	return &dialog{callID: id + "@example.com", fromTag: "a" + id[:4], toTag: "b" + id[:4], a: sigA, b: sigB, transport: "UDP", alice: "alice", bob: "bob"}
}

// msg builds a SIP message. fromCaller is the direction of the request
// (responses go the other way); withTo adds the To tag.
func (d *dialog) msg(start, method string, cseq int, fromCaller, withTo bool, extra []string, body string) []byte {
	var sb strings.Builder
	sb.WriteString(start + "\r\n")
	via := d.a
	if !fromCaller {
		via = d.b
	}
	fmt.Fprintf(&sb, "Via: SIP/2.0/%s %s;branch=z9hG4bK%s%s%d%s\r\n", d.transport, via, d.fromTag, d.hop, cseq, method)
	from, to := "<sip:"+d.alice+"@example.org>;tag="+d.fromTag, "<sip:"+d.bob+"@example.com>"
	if withTo {
		to += ";tag=" + d.toTag
	}
	if !fromCaller && !strings.HasPrefix(start, "SIP/") {
		// A request from the callee: the tags are swapped.
		from, to = "<sip:"+d.bob+"@example.com>;tag="+d.toTag, "<sip:"+d.alice+"@example.org>;tag="+d.fromTag
	}
	fmt.Fprintf(&sb, "From: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %d %s\r\n", from, to, d.callID, cseq, method)
	fmt.Fprintf(&sb, "Contact: <sip:%s>\r\nMax-Forwards: 70\r\n", via)
	for _, e := range extra {
		sb.WriteString(e + "\r\n")
	}
	if body != "" {
		sb.WriteString("Content-Type: application/sdp\r\n")
	}
	fmt.Fprintf(&sb, "Content-Length: %d\r\n\r\n%s", len(body), body)
	return []byte(sb.String())
}

func sdp(ep netip.AddrPort, version int, proto string, pts []int, attrs ...string) string {
	var fm []string
	for _, p := range pts {
		fm = append(fm, fmt.Sprint(p))
	}
	s := fmt.Sprintf("v=0\r\no=- 1000 %d IN IP4 %s\r\ns=-\r\nc=IN IP4 %s\r\nt=0 0\r\nm=audio %d %s %s\r\n",
		version, ep.Addr(), ep.Addr(), ep.Port(), proto, strings.Join(fm, " "))
	for _, p := range pts {
		switch p {
		case 0:
			s += "a=rtpmap:0 PCMU/8000\r\n"
		case 8:
			s += "a=rtpmap:8 PCMA/8000\r\n"
		case 9:
			s += "a=rtpmap:9 G722/8000\r\n"
		case 13:
			s += "a=rtpmap:13 CN/8000\r\n"
		case 18:
			s += "a=rtpmap:18 G729/8000\r\n"
		case 101:
			s += "a=rtpmap:101 telephone-event/8000\r\n"
		}
	}
	for _, a := range attrs {
		s += "a=" + a + "\r\n"
	}
	return s
}

// sendSIP sends a SIP message over UDP in the right direction.
func (s *scenario) sip(t time.Time, d *dialog, fromCaller bool, b []byte) {
	if fromCaller {
		s.udp(t, d.a, d.b, b)
	} else {
		s.udp(t, d.b, d.a, b)
	}
}

// rtpStream sends n packets every 20 ms. skip drops sequence offsets;
// each packet's sequence, SSRC and payload type come from at.
type rtpOpts struct {
	n        int
	seq      uint16
	ts       uint32
	ssrc     uint32
	pt       uint8
	skip     map[int]bool
	ssrcAt   int // from this index the SSRC changes (0: never)
	ptAt     int // from this index the payload type is ptAfter
	ptAfter  uint8
	jitterMs func(i int) int
}

func rtpPacket(seq uint16, ts, ssrc uint32, pt uint8, body []byte) []byte {
	b := make([]byte, 12+len(body))
	b[0], b[1] = 0x80, pt
	binary.BigEndian.PutUint16(b[2:], seq)
	binary.BigEndian.PutUint32(b[4:], ts)
	binary.BigEndian.PutUint32(b[8:], ssrc)
	copy(b[12:], body)
	return b
}

func (s *scenario) rtp(t time.Time, src, dst netip.AddrPort, o rtpOpts) {
	ssrc, pt, seq := o.ssrc, o.pt, o.seq
	for i := range o.n {
		if o.ssrcAt > 0 && i == o.ssrcAt {
			ssrc, seq = ssrc+0x1111, seq+5000
		}
		if o.ptAt > 0 && i == o.ptAt {
			pt = o.ptAfter
		}
		at := t.Add(time.Duration(i) * 20 * ms)
		if o.jitterMs != nil {
			at = at.Add(time.Duration(o.jitterMs(i)) * ms)
		}
		if !o.skip[i] {
			s.udp(at, src, dst, rtpPacket(seq, o.ts+uint32(i*160), ssrc, pt, payload(160, byte(i))))
		}
		seq++
	}
}

func rtcpSR(ssrc, packets, octets uint32) []byte {
	b := make([]byte, 28)
	b[0], b[1] = 0x80, 200
	binary.BigEndian.PutUint16(b[2:], 6)
	binary.BigEndian.PutUint32(b[4:], ssrc)
	binary.BigEndian.PutUint64(b[8:], 0xE6A1B2C300000000)
	binary.BigEndian.PutUint32(b[16:], 1000)
	binary.BigEndian.PutUint32(b[20:], packets)
	binary.BigEndian.PutUint32(b[24:], octets)
	return b
}

func rtcpPort(ep netip.AddrPort) netip.AddrPort { return netip.AddrPortFrom(ep.Addr(), ep.Port()+1) }

// standardCall writes INVITE/100/180/200/ACK with the given SDP bodies,
// media both ways for dur, and BYE/200 unless noBye. It returns the time
// after the call.
type callOpts struct {
	offer, answer  string
	aMedia, bMedia netip.AddrPort // where packets really come from and go to
	dur            time.Duration
	noBye          bool
	oneWay         bool
	aRTP, bRTP     rtpOpts
	rtcp           bool
	rtcpMux        bool
	afterAnswer    func(t time.Time) time.Time
}

func (s *scenario) call(t time.Time, d *dialog, o callOpts) time.Time {
	s.sip(t, d, true, d.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", 1, true, false, nil, o.offer))
	s.sip(t.Add(20*ms), d, false, d.msg("SIP/2.0 100 Trying", "INVITE", 1, true, false, nil, ""))
	s.sip(t.Add(100*ms), d, false, d.msg("SIP/2.0 180 Ringing", "INVITE", 1, true, true, nil, ""))
	t = t.Add(2 * time.Second)
	s.sip(t, d, false, d.msg("SIP/2.0 200 OK", "INVITE", 1, true, true, nil, o.answer))
	s.sip(t.Add(30*ms), d, true, d.msg("ACK sip:bob@example.com SIP/2.0", "ACK", 1, true, true, nil, ""))
	mediaStart := t.Add(40 * ms)
	n := int(o.dur / (20 * ms))
	if o.aRTP.n == 0 {
		o.aRTP = rtpOpts{n: n, seq: 1000, ts: 16000, ssrc: 0x11111111}
	}
	if o.bRTP.n == 0 {
		o.bRTP = rtpOpts{n: n, seq: 3000, ts: 48000, ssrc: 0x22222222}
	}
	s.rtp(mediaStart, o.aMedia, o.bMedia, o.aRTP)
	if !o.oneWay {
		s.rtp(mediaStart.Add(5*ms), o.bMedia, o.aMedia, o.bRTP)
	}
	if o.rtcp {
		src, dst := rtcpPort(o.aMedia), rtcpPort(o.bMedia)
		if o.rtcpMux {
			src, dst = o.aMedia, o.bMedia
		}
		s.udp(mediaStart.Add(o.dur/2), src, dst, rtcpSR(o.aRTP.ssrc, uint32(o.aRTP.n/2), uint32(o.aRTP.n/2*160)))
		if !o.oneWay {
			s.udp(mediaStart.Add(o.dur/2+10*ms), dst, src, rtcpSR(o.bRTP.ssrc, uint32(o.bRTP.n/2), uint32(o.bRTP.n/2*160)))
		}
	}
	t = mediaStart.Add(o.dur)
	if o.afterAnswer != nil {
		t = o.afterAnswer(t)
	}
	if !o.noBye {
		s.sip(t.Add(100*ms), d, true, d.msg("BYE sip:bob@example.com SIP/2.0", "BYE", 2, true, true, nil, ""))
		s.sip(t.Add(130*ms), d, false, d.msg("SIP/2.0 200 OK", "BYE", 2, true, true, nil, ""))
	}
	return t.Add(200 * ms)
}

func defaultCall() callOpts {
	return callOpts{
		offer: sdp(mediaA, 1, "RTP/AVP", []int{0, 101}), answer: sdp(mediaB, 1, "RTP/AVP", []int{0, 101}),
		aMedia: mediaA, bMedia: mediaB, dur: 2 * time.Second, rtcp: true,
	}
}

type goldenCase struct {
	id, desc string
	reqs     []string
	build    func(s *scenario)
}

var cases = []goldenCase{
	{"cancelled-call", "An INVITE cancelled by the caller while ringing: CANCEL, 200 for the CANCEL, 487 and ACK.", []string{"001/FR-009", "001/FR-010"}, func(s *scenario) {
		d := newDialog("c4a1e0f2")
		t := start
		s.sip(t, d, true, d.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", 1, true, false, nil, sdp(mediaA, 1, "RTP/AVP", []int{0})))
		s.sip(t.Add(20*ms), d, false, d.msg("SIP/2.0 100 Trying", "INVITE", 1, true, false, nil, ""))
		s.sip(t.Add(100*ms), d, false, d.msg("SIP/2.0 180 Ringing", "INVITE", 1, true, true, nil, ""))
		s.sip(t.Add(3*time.Second), d, true, d.msg("CANCEL sip:bob@example.com SIP/2.0", "CANCEL", 1, true, false, nil, ""))
		s.sip(t.Add(3*time.Second+20*ms), d, false, d.msg("SIP/2.0 200 OK", "CANCEL", 1, true, true, nil, ""))
		s.sip(t.Add(3*time.Second+30*ms), d, false, d.msg("SIP/2.0 487 Request Terminated", "INVITE", 1, true, true, nil, ""))
		s.sip(t.Add(3*time.Second+40*ms), d, true, d.msg("ACK sip:bob@example.com SIP/2.0", "ACK", 1, true, true, nil, ""))
	}},
	{"busy", "An INVITE rejected with 486 Busy Here.", []string{"001/FR-010"}, func(s *scenario) {
		d := newDialog("b5d2f1a3")
		s.sip(start, d, true, d.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", 1, true, false, nil, sdp(mediaA, 1, "RTP/AVP", []int{0})))
		s.sip(start.Add(20*ms), d, false, d.msg("SIP/2.0 100 Trying", "INVITE", 1, true, false, nil, ""))
		s.sip(start.Add(400*ms), d, false, d.msg("SIP/2.0 486 Busy Here", "INVITE", 1, true, true, nil, ""))
		s.sip(start.Add(420*ms), d, true, d.msg("ACK sip:bob@example.com SIP/2.0", "ACK", 1, true, true, nil, ""))
	}},
	{"reinvite-hold", "An answered call put on hold by the caller with a re-INVITE (sendonly/recvonly) and resumed with a second re-INVITE.", []string{"001/FR-008"}, func(s *scenario) {
		d := newDialog("e7f3a2b4")
		o := defaultCall()
		o.afterAnswer = func(t time.Time) time.Time {
			s.sip(t, d, true, d.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", 2, true, true, nil, sdp(mediaA, 2, "RTP/AVP", []int{0, 101}, "sendonly")))
			s.sip(t.Add(50*ms), d, false, d.msg("SIP/2.0 200 OK", "INVITE", 2, true, true, nil, sdp(mediaB, 2, "RTP/AVP", []int{0, 101}, "recvonly")))
			s.sip(t.Add(60*ms), d, true, d.msg("ACK sip:bob@example.com SIP/2.0", "ACK", 2, true, true, nil, ""))
			s.rtp(t.Add(100*ms), mediaA, mediaB, rtpOpts{n: 50, seq: 1100, ts: 32000, ssrc: 0x11111111})
			t = t.Add(1100 * ms)
			s.sip(t, d, true, d.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", 3, true, true, nil, sdp(mediaA, 3, "RTP/AVP", []int{0, 101}, "sendrecv")))
			s.sip(t.Add(50*ms), d, false, d.msg("SIP/2.0 200 OK", "INVITE", 3, true, true, nil, sdp(mediaB, 3, "RTP/AVP", []int{0, 101}, "sendrecv")))
			s.sip(t.Add(60*ms), d, true, d.msg("ACK sip:bob@example.com SIP/2.0", "ACK", 3, true, true, nil, ""))
			return t.Add(100 * ms)
		}
		s.call(start, d, o)
		// BYE uses CSeq 2 in call(); the re-INVITEs used 2 and 3, which is
		// accepted by the pipeline (CSeq is not checked) and keeps the case short.
	}},
	{"codec-change", "A re-INVITE moves the call from PCMU to PCMA; the payload type of both streams changes.", []string{"001/FR-008", "001/FR-011"}, func(s *scenario) {
		d := newDialog("d8a4b3c5")
		o := defaultCall()
		o.offer, o.answer = sdp(mediaA, 1, "RTP/AVP", []int{0, 8}), sdp(mediaB, 1, "RTP/AVP", []int{0})
		o.aRTP = rtpOpts{n: 100, seq: 1000, ts: 16000, ssrc: 0x11111111, ptAt: 50, ptAfter: 8}
		o.bRTP = rtpOpts{n: 100, seq: 3000, ts: 48000, ssrc: 0x22222222, ptAt: 52, ptAfter: 8}
		o.afterAnswer = func(t time.Time) time.Time { return t }
		// The re-INVITE happens while media flows (at 1 s).
		t := start.Add(2*time.Second + 40*ms + time.Second - 30*ms)
		s.sip(t, d, true, d.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", 2, true, true, nil, sdp(mediaA, 2, "RTP/AVP", []int{8})))
		s.sip(t.Add(20*ms), d, false, d.msg("SIP/2.0 200 OK", "INVITE", 2, true, true, nil, sdp(mediaB, 2, "RTP/AVP", []int{8})))
		s.sip(t.Add(25*ms), d, true, d.msg("ACK sip:bob@example.com SIP/2.0", "ACK", 2, true, true, nil, ""))
		s.call(start, d, o)
	}},
	{"early-media", "The callee sends 183 with SDP and early media before the 200 OK.", []string{"001/FR-008"}, func(s *scenario) {
		d := newDialog("f9b5c4d6")
		t := start
		s.sip(t, d, true, d.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", 1, true, false, nil, sdp(mediaA, 1, "RTP/AVP", []int{0})))
		s.sip(t.Add(20*ms), d, false, d.msg("SIP/2.0 100 Trying", "INVITE", 1, true, false, nil, ""))
		s.sip(t.Add(200*ms), d, false, d.msg("SIP/2.0 183 Session Progress", "INVITE", 1, true, true, nil, sdp(mediaB, 1, "RTP/AVP", []int{0})))
		s.rtp(t.Add(250*ms), mediaB, mediaA, rtpOpts{n: 100, seq: 3000, ts: 48000, ssrc: 0x22222222})
		t = t.Add(2250 * ms)
		s.sip(t, d, false, d.msg("SIP/2.0 200 OK", "INVITE", 1, true, true, nil, sdp(mediaB, 1, "RTP/AVP", []int{0})))
		s.sip(t.Add(30*ms), d, true, d.msg("ACK sip:bob@example.com SIP/2.0", "ACK", 1, true, true, nil, ""))
		s.rtp(t.Add(40*ms), mediaA, mediaB, rtpOpts{n: 50, seq: 1000, ts: 16000, ssrc: 0x11111111})
		s.rtp(t.Add(45*ms), mediaB, mediaA, rtpOpts{n: 50, seq: 3100, ts: 64000, ssrc: 0x22222222})
		t = t.Add(1100 * ms)
		s.sip(t, d, true, d.msg("BYE sip:bob@example.com SIP/2.0", "BYE", 2, true, true, nil, ""))
		s.sip(t.Add(30*ms), d, false, d.msg("SIP/2.0 200 OK", "BYE", 2, true, true, nil, ""))
	}},
	{"srtp", "An SDES-SRTP call (RTP/SAVP with a=crypto): headers are measured, payloads stay opaque, SRTCP is marked encrypted.", []string{"001/FR-011", "001/FR-013"}, func(s *scenario) {
		d := newDialog("a1c6d5e7")
		o := defaultCall()
		key := "crypto:1 AES_CM_128_HMAC_SHA1_80 inline:" + strings.Repeat("A", 40)
		o.offer, o.answer = sdp(mediaA, 1, "RTP/SAVP", []int{0}, key), sdp(mediaB, 1, "RTP/SAVP", []int{0}, key)
		s.call(start, d, o)
	}},
	{"tls-duplicated-in-clear", "SIP over TLS on the SIP port is counted and not parsed; the same dialog is also seen in clear over UDP.", []string{"001/FR-006"}, func(s *scenario) {
		d := newDialog("b2d7e6f8")
		cli, srv := netip.MustParseAddrPort("192.0.2.10:40000"), netip.MustParseAddrPort("198.51.100.20:5060")
		rec := append([]byte{0x17, 0x03, 0x03, 0x00, 0x40}, payload(64, 9)...)
		s.tcp(start, cli, srv, 1, netpkt.TCPSyn, nil)
		s.tcp(start.Add(10*ms), cli, srv, 2, netpkt.TCPPsh, rec)
		s.tcp(start.Add(20*ms), srv, cli, 7000, netpkt.TCPPsh, rec)
		o := defaultCall()
		o.dur, o.rtcp = time.Second, false
		s.call(start.Add(30*ms), d, o)
	}},
	{"sip-tcp-split-coalesced", "SIP over TCP: the INVITE is split across three segments and the 100 and 180 arrive coalesced in one segment.", []string{"001/FR-006"}, func(s *scenario) {
		d := newDialog("c3e8f7a9")
		d.transport = "TCP"
		cli, srv := netip.MustParseAddrPort("192.0.2.10:40001"), netip.MustParseAddrPort("198.51.100.20:5060")
		inv := d.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", 1, true, false, nil, sdp(mediaA, 1, "RTP/AVP", []int{0}))
		t := start
		s.tcp(t, cli, srv, 100, netpkt.TCPSyn, nil)
		s.tcp(t.Add(1*ms), srv, cli, 900, netpkt.TCPSyn, nil)
		seq := uint32(101)
		for i, part := range [][]byte{inv[:40], inv[40:200], inv[200:]} {
			s.tcp(t.Add(time.Duration(10+i)*ms), cli, srv, seq, netpkt.TCPPsh, part)
			seq += uint32(len(part))
		}
		resp := append(d.msg("SIP/2.0 100 Trying", "INVITE", 1, true, false, nil, ""), d.msg("SIP/2.0 180 Ringing", "INVITE", 1, true, true, nil, "")...)
		s.tcp(t.Add(50*ms), srv, cli, 901, netpkt.TCPPsh, resp)
		rseq := 901 + uint32(len(resp))
		ok := d.msg("SIP/2.0 200 OK", "INVITE", 1, true, true, nil, sdp(mediaB, 1, "RTP/AVP", []int{0}))
		s.tcp(t.Add(2*time.Second), srv, cli, rseq, netpkt.TCPPsh, ok)
		rseq += uint32(len(ok))
		ack := d.msg("ACK sip:bob@example.com SIP/2.0", "ACK", 1, true, true, nil, "")
		s.tcp(t.Add(2030*ms), cli, srv, seq, netpkt.TCPPsh, ack)
		seq += uint32(len(ack))
		s.rtp(t.Add(2040*ms), mediaA, mediaB, rtpOpts{n: 50, seq: 1000, ts: 16000, ssrc: 0x11111111})
		s.rtp(t.Add(2045*ms), mediaB, mediaA, rtpOpts{n: 50, seq: 3000, ts: 48000, ssrc: 0x22222222})
		bye := d.msg("BYE sip:bob@example.com SIP/2.0", "BYE", 2, true, true, nil, "")
		s.tcp(t.Add(3100*ms), cli, srv, seq, netpkt.TCPPsh, bye)
		s.tcp(t.Add(3130*ms), srv, cli, rseq, netpkt.TCPPsh, d.msg("SIP/2.0 200 OK", "BYE", 2, true, true, nil, ""))
	}},
	{"websocket-sip", "SIP over WebSocket (RFC 7118) on port 8080: HTTP upgrade, masked client frames, unmasked server frames.", []string{"001/FR-006"}, func(s *scenario) {
		d := newDialog("d4f9a8b1")
		d.transport = "WS"
		cli, srv := netip.MustParseAddrPort("192.0.2.10:40002"), netip.MustParseAddrPort("198.51.100.20:8080")
		up := "GET / HTTP/1.1\r\nHost: example.com\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Protocol: sip\r\nSec-WebSocket-Version: 13\r\n\r\n"
		acc := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\nSec-WebSocket-Protocol: sip\r\n\r\n"
		t := start
		cseq, sseq := uint32(500), uint32(8000)
		send := func(at time.Time, fromCli bool, b []byte) {
			if fromCli {
				s.tcp(at, cli, srv, cseq, netpkt.TCPPsh, b)
				cseq += uint32(len(b))
			} else {
				s.tcp(at, srv, cli, sseq, netpkt.TCPPsh, b)
				sseq += uint32(len(b))
			}
		}
		send(t, true, []byte(up))
		send(t.Add(5*ms), false, []byte(acc))
		send(t.Add(10*ms), true, wsFrame(d.msg("INVITE sip:bob@example.com SIP/2.0", "INVITE", 1, true, false, nil, sdp(mediaA, 1, "RTP/AVP", []int{0})), true))
		send(t.Add(30*ms), false, wsFrame(d.msg("SIP/2.0 180 Ringing", "INVITE", 1, true, true, nil, ""), false))
		send(t.Add(2*time.Second), false, wsFrame(d.msg("SIP/2.0 200 OK", "INVITE", 1, true, true, nil, sdp(mediaB, 1, "RTP/AVP", []int{0})), false))
		send(t.Add(2030*ms), true, wsFrame(d.msg("ACK sip:bob@example.com SIP/2.0", "ACK", 1, true, true, nil, ""), true))
		s.rtp(t.Add(2040*ms), mediaA, mediaB, rtpOpts{n: 50, seq: 1000, ts: 16000, ssrc: 0x11111111})
		s.rtp(t.Add(2045*ms), mediaB, mediaA, rtpOpts{n: 50, seq: 3000, ts: 48000, ssrc: 0x22222222})
		send(t.Add(3100*ms), true, wsFrame(d.msg("BYE sip:bob@example.com SIP/2.0", "BYE", 2, true, true, nil, ""), true))
		send(t.Add(3130*ms), false, wsFrame(d.msg("SIP/2.0 200 OK", "BYE", 2, true, true, nil, ""), false))
	}},
	{"rtcp-mux", "Both sides announce a=rtcp-mux; RTCP shares the RTP ports.", []string{"001/FR-008", "001/FR-013"}, func(s *scenario) {
		d := newDialog("e5a1b9c2")
		o := defaultCall()
		o.offer, o.answer = sdp(mediaA, 1, "RTP/AVP", []int{0}, "rtcp-mux"), sdp(mediaB, 1, "RTP/AVP", []int{0}, "rtcp-mux")
		o.rtcpMux = true
		s.call(start, d, o)
	}},
	{"nat-mismatch", "The callee announces 203.0.113.5:20000 but its media comes from 198.51.100.20:20000 (NAT): flows are matched by port and the mismatch is reported.", []string{"001/FR-008"}, func(s *scenario) {
		d := newDialog("f6b2c1d3")
		o := defaultCall()
		o.answer = sdp(netip.MustParseAddrPort("203.0.113.5:20000"), 1, "RTP/AVP", []int{0})
		o.rtcp = false
		s.call(start, d, o)
	}},
	{"one-way-media", "An answered call where only the caller sends RTP.", []string{"001/FR-011"}, func(s *scenario) {
		o := defaultCall()
		o.oneWay = true
		s.call(start, newDialog("a7c3d2e4"), o)
	}},
	{"loss-bursts", "A call whose caller stream loses one burst of 15 packets and four single packets.", []string{"001/FR-011"}, func(s *scenario) {
		o := defaultCall()
		o.dur = 4 * time.Second
		skip := map[int]bool{10: true, 33: true, 150: true, 170: true}
		for i := 80; i < 95; i++ {
			skip[i] = true
		}
		o.aRTP = rtpOpts{n: 200, seq: 1000, ts: 16000, ssrc: 0x11111111, skip: skip}
		s.call(start, newDialog("b8d4e3f5"), o)
	}},
	{"sequence-wraparound", "RTP sequence numbers wrap from 65535 to 0 in both directions without loss.", []string{"001/FR-011"}, func(s *scenario) {
		o := defaultCall()
		o.aRTP = rtpOpts{n: 100, seq: 65500, ts: 16000, ssrc: 0x11111111}
		o.bRTP = rtpOpts{n: 100, seq: 65480, ts: 48000, ssrc: 0x22222222}
		s.call(start, newDialog("c9e5f4a6"), o)
	}},
	{"ssrc-change", "The callee's stream changes SSRC (and sequence base) half way through the call.", []string{"001/FR-011"}, func(s *scenario) {
		o := defaultCall()
		o.bRTP = rtpOpts{n: 100, seq: 3000, ts: 48000, ssrc: 0x22222222, ssrcAt: 50}
		s.call(start, newDialog("d1f6a5b7"), o)
	}},
	{"calls-without-bye", "An answered call whose capture ends without a BYE: the dialog stays open until the agent closes it at shutdown.", []string{"001/FR-010"}, func(s *scenario) {
		o := defaultCall()
		o.noBye = true
		s.call(start, newDialog("e2a7b6c8"), o)
	}},
}

// wsFrame builds one WebSocket text frame; client frames are masked.
func wsFrame(p []byte, masked bool) []byte {
	b := []byte{0x81}
	mbit := byte(0)
	if masked {
		mbit = 0x80
	}
	switch {
	case len(p) < 126:
		b = append(b, mbit|byte(len(p)))
	default:
		b = append(b, mbit|126, byte(len(p)>>8), byte(len(p)))
	}
	if !masked {
		return append(b, p...)
	}
	key := [4]byte{0x37, 0xfa, 0x21, 0x3d}
	b = append(b, key[:]...)
	for i, c := range p {
		b = append(b, c^key[i%4])
	}
	return b
}

func main() {
	root := "testdata/golden"
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	for _, c := range cases {
		s := &scenario{}
		c.build(s)
		sort.SliceStable(s.frames, func(i, j int) bool { return s.frames[i].Time.Before(s.frames[j].Time) })
		dir := filepath.Join(root, c.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fail(err)
		}
		f, err := os.Create(filepath.Join(dir, "capture.pcapng"))
		if err != nil {
			fail(err)
		}
		if err := synth.WritePcapng(f, s.frames); err != nil {
			fail(err)
		}
		f.Close()
		yaml := fmt.Sprintf("id: %s\ndescription: %q\ntags: []\norigin: synthetic\nrequirements: [%s]\nprofiles: [conservative, standard, strict]\nreviewed: false\nreviewed_by: \"\"\n",
			c.id, c.desc, strings.Join(c.reqs, ", "))
		if _, err := os.Stat(filepath.Join(dir, "case.yaml")); os.IsNotExist(err) {
			if err := os.WriteFile(filepath.Join(dir, "case.yaml"), []byte(yaml), 0o644); err != nil {
				fail(err)
			}
		}
		fmt.Printf("goldencases: %s: %d frames\n", c.id, len(s.frames))
	}
	writeMultiNode(root, mnCases)
	writeMultiNode(root, qualityCases)
	writeMultiNode(root, legCases)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
