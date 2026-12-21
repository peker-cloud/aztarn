// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package anonymize

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// The identifiers fixture stands in for a field capture. Every value that a
// real capture would leak is listed in identifiers.txt; all of them come from
// documentation ranges, example domains and fictitious 555 numbers.

var updateFixture = flag.Bool("anonymize.update", false, "rewrite testdata/anonymize/identifiers.{pcapng,txt}")

const fixtureDir = "../../testdata/anonymize"

var fixtureStart = time.Date(2026, 3, 14, 9, 26, 53, 0, time.UTC)

// fixtureIdentifiers are the values that must not survive anonymization.
var fixtureIdentifiers = []string{
	// addresses
	"192.0.2.10", "192.0.2.20", "198.51.100.30", "203.0.113.50", "203.0.113.60",
	"2001:db8:10::5", "2001:db8:20::6",
	// hosts and domains
	"pc33.atlanta.example.com", "atlanta.example.com", "biloxi.example.org", "pbx.example.net",
	// users and names
	"alice", "bob", "Alice Liddell", "Bob Builder",
	// numbers
	"+15550100", "+15550123", "+1-555-0123", "15550199",
	// tokens
	"a84b4c76e66710", "9f2c11d03b7e44a1", "3848276298220188511", "1928301774", "a6c85cf",
	"776asdhds", "4b43c2c3a1ee5f01", "nb7a2ef8c1d", "84a4cc6f3082121f32b42a2187831a9e",
	"7587245234b3434cc3412213e5f113a5", "c0ffee01d00dfeed", "hep-secret-7f3", "edge-node-west",
	// a customer-specific tag passed with --identifiers
	"TICKET-4471-ZX",
}

// sipMsg builds a SIP message with a correct Content-Length.
func sipMsg(start string, headers []string, body string) []byte {
	var b strings.Builder
	b.WriteString(start + "\r\n")
	for _, h := range headers {
		b.WriteString(h + "\r\n")
	}
	fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n", len(body))
	b.WriteString(body)
	return []byte(b.String())
}

func sdp(user, addr string, port int) string {
	return "v=0\r\n" +
		"o=" + user + " 2890844526 2890844526 IN IP4 " + addr + "\r\n" +
		"s=-\r\n" +
		"c=IN IP4 " + addr + "\r\n" +
		"t=0 0\r\n" +
		fmt.Sprintf("m=audio %d RTP/AVP 0\r\n", port) +
		"a=rtpmap:0 PCMU/8000\r\n" +
		fmt.Sprintf("a=rtcp:%d IN IP4 %s\r\n", port+1, addr)
}

// capBuilder assembles Ethernet frames into a pcapng.
type capBuilder struct {
	t      testing.TB
	frames []pcapio.Packet
	ipID   uint16
}

var (
	eth4 = []byte{0x02, 0, 0, 0, 0, 2, 0x02, 0, 0, 0, 0, 1, 0x08, 0x00}
	eth6 = []byte{0x02, 0, 0, 0, 0, 2, 0x02, 0, 0, 0, 0, 1, 0x86, 0xdd}
)

func (b *capBuilder) add(at time.Duration, p *netpkt.Packet) {
	b.t.Helper()
	data, err := netpkt.Encode(p)
	if err != nil {
		b.t.Fatal(err)
	}
	b.frames = append(b.frames, pcapio.Packet{Time: fixtureStart.Add(at), Data: data})
}

func (b *capBuilder) ipPacket(src, dst netip.Addr, proto uint8) *netpkt.Packet {
	b.ipID++
	p := &netpkt.Packet{
		LinkType: netpkt.LinkEthernet, Link: eth4, EtherType: netpkt.EtherIPv4,
		IP: netpkt.IP{Version: 4, Src: src, Dst: dst, Proto: proto, TTL: 64, ID: b.ipID},
	}
	if src.Is6() {
		p.Link, p.EtherType = eth6, netpkt.EtherIPv6
		p.IP = netpkt.IP{Version: 6, Src: src, Dst: dst, Proto: proto, NextHeader: proto, TTL: 64}
	}
	return p
}

func (b *capBuilder) udp(at time.Duration, src, dst string, payload []byte) {
	s, d := netip.MustParseAddrPort(src), netip.MustParseAddrPort(dst)
	p := b.ipPacket(s.Addr(), d.Addr(), netpkt.ProtoUDP)
	p.UDP = &netpkt.UDP{SrcPort: s.Port(), DstPort: d.Port()}
	p.Payload = payload
	b.add(at, p)
}

// fragmentedUDP sends a UDP datagram as IPv4 fragments of fragSize bytes.
func (b *capBuilder) fragmentedUDP(at time.Duration, src, dst string, payload []byte, fragSize int) {
	s, d := netip.MustParseAddrPort(src), netip.MustParseAddrPort(dst)
	whole := b.ipPacket(s.Addr(), d.Addr(), netpkt.ProtoUDP)
	whole.UDP = &netpkt.UDP{SrcPort: s.Port(), DstPort: d.Port()}
	whole.Payload = payload
	enc, err := netpkt.Encode(whole)
	if err != nil {
		b.t.Fatal(err)
	}
	l4 := enc[len(eth4)+20:]
	for off := 0; off < len(l4); off += fragSize {
		end := min(off+fragSize, len(l4))
		f := *whole
		f.UDP = nil
		f.IP.Fragment = true
		f.IP.FragOffset = uint16(off / 8)
		f.IP.MoreFragments = end < len(l4)
		f.Payload = l4[off:end]
		b.add(at+time.Duration(off/fragSize)*time.Microsecond, &f)
	}
}

// tcpConn sends segments over one TCP connection, keeping seq and ack.
type tcpConn struct {
	b              *capBuilder
	cli, srv       netip.AddrPort
	cliSeq, srvSeq uint32
}

func (c *tcpConn) segment(at time.Duration, fromClient bool, flags uint16, payload []byte) {
	src, dst, seq, ack := c.cli, c.srv, &c.cliSeq, c.srvSeq
	if !fromClient {
		src, dst, seq, ack = c.srv, c.cli, &c.srvSeq, c.cliSeq
	}
	p := c.b.ipPacket(src.Addr(), dst.Addr(), netpkt.ProtoTCP)
	p.TCP = &netpkt.TCP{SrcPort: src.Port(), DstPort: dst.Port(), Seq: *seq, Ack: ack, Flags: flags, Window: 65535}
	if flags&netpkt.TCPAck == 0 {
		p.TCP.Ack = 0
	}
	p.Payload = payload
	c.b.add(at, p)
	*seq += uint32(len(payload))
	if flags&(netpkt.TCPSyn|netpkt.TCPFin) != 0 {
		*seq++
	}
}

func rtpPacket(seq uint16, ts, ssrc uint32) []byte {
	b := make([]byte, 12+160)
	b[0], b[1] = 0x80, 0
	binary.BigEndian.PutUint16(b[2:], seq)
	binary.BigEndian.PutUint32(b[4:], ts)
	binary.BigEndian.PutUint32(b[8:], ssrc)
	for i := 12; i < len(b); i++ {
		b[i] = 0xd5
	}
	return b
}

// rtcpSRWithSDES builds a compound RTCP packet: an empty sender report
// and an SDES chunk with CNAME, NAME, EMAIL and PHONE.
func rtcpSRWithSDES(ssrc uint32, items map[byte]string) []byte {
	sr := make([]byte, 28)
	sr[0], sr[1] = 0x80, 200
	binary.BigEndian.PutUint16(sr[2:], 6)
	binary.BigEndian.PutUint32(sr[4:], ssrc)
	var chunks []sdesChunk
	c := sdesChunk{}
	binary.BigEndian.PutUint32(c.ssrc[:], ssrc)
	for _, t := range []byte{sdesCNAME, sdesName, sdesEmail, sdesPhone} {
		c.items = append(c.items, sdesItem{typ: t, text: []byte(items[t])})
	}
	chunks = append(chunks, c)
	return append(sr, buildSDES(chunks)...)
}

// buildIdentifiersFixture returns the fixture capture.
func buildIdentifiersFixture(t testing.TB) []byte {
	b := &capBuilder{t: t}
	ms := time.Millisecond
	const (
		alice = "192.0.2.10:5060"
		proxy = "192.0.2.20:5060"
		bob   = "198.51.100.30:5060"
	)
	invite := sipMsg("INVITE sip:bob@biloxi.example.org SIP/2.0", []string{
		"Via: SIP/2.0/UDP pc33.atlanta.example.com;branch=z9hG4bK776asdhds;rport",
		"Max-Forwards: 70",
		`To: "Bob Builder" <sip:bob@biloxi.example.org>`,
		`From: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=1928301774`,
		"Call-ID: a84b4c76e66710@pc33.atlanta.example.com",
		"CSeq: 314159 INVITE",
		"Contact: <sip:alice@192.0.2.10:5060>",
		"P-Asserted-Identity: <tel:+1-555-0123>",
		"Remote-Party-ID: <sip:+15550123@atlanta.example.com>;party=calling",
		"Diversion: <sip:15550199@pbx.example.net>;reason=unconditional",
		"X-Note: forwarded for alice%40atlanta.example.com, ref TICKET-4471-ZX",
		"User-Agent: Softphone 1.2",
		"Content-Type: application/sdp",
	}, sdp("alice", "192.0.2.10", 49170))
	b.udp(0, alice, bob, invite)
	b.udp(2*ms, bob, alice, sipMsg("SIP/2.0 100 Trying", []string{
		"Via: SIP/2.0/UDP pc33.atlanta.example.com;branch=z9hG4bK776asdhds;received=192.0.2.10;rport=5060",
		`To: "Bob Builder" <sip:bob@biloxi.example.org>`,
		`From: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=1928301774`,
		"Call-ID: a84b4c76e66710@pc33.atlanta.example.com",
		"CSeq: 314159 INVITE",
	}, ""))
	ok := sipMsg("SIP/2.0 200 OK", []string{
		"Via: SIP/2.0/UDP pc33.atlanta.example.com;branch=z9hG4bK776asdhds;received=192.0.2.10;rport=5060",
		`To: "Bob Builder" <sip:bob@biloxi.example.org>;tag=a6c85cf`,
		`From: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=1928301774`,
		"Call-ID: a84b4c76e66710@pc33.atlanta.example.com",
		"CSeq: 314159 INVITE",
		"Contact: <sip:bob@198.51.100.30>",
		"Server: PBX 9.0",
		"Content-Type: application/sdp",
	}, sdp("bob", "198.51.100.30", 3456))
	b.udp(120*ms, bob, alice, ok)
	b.udp(125*ms, alice, bob, sipMsg("ACK sip:bob@198.51.100.30 SIP/2.0", []string{
		"Via: SIP/2.0/UDP pc33.atlanta.example.com;branch=z9hG4bKnb7a2ef8c1d",
		`To: "Bob Builder" <sip:bob@biloxi.example.org>;tag=a6c85cf`,
		`From: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=1928301774`,
		"Call-ID: a84b4c76e66710@pc33.atlanta.example.com",
		"CSeq: 314159 ACK",
	}, ""))

	// RTP both ways and RTCP with SDES.
	for i := range 5 {
		at := 140*ms + time.Duration(i)*20*ms
		b.udp(at, "192.0.2.10:49170", "198.51.100.30:3456", rtpPacket(uint16(100+i), uint32(160*i), 0x11223344))
		b.udp(at+ms, "198.51.100.30:3456", "192.0.2.10:49170", rtpPacket(uint16(900+i), uint32(160*i), 0x55667788))
	}
	b.udp(250*ms, "192.0.2.10:49171", "198.51.100.30:3457", rtcpSRWithSDES(0x11223344, map[byte]string{
		sdesCNAME: "alice@pc33.atlanta.example.com", sdesName: "Alice Liddell",
		sdesEmail: "alice@atlanta.example.com", sdesPhone: "+15550100",
	}))

	// A large INVITE through the proxy, fragmented.
	var pad []string
	for i := range 40 {
		pad = append(pad, fmt.Sprintf("X-Trace-%02d: hop via atlanta.example.com for alice, sequence %04d", i, i))
	}
	big := sipMsg("INVITE sip:bob@biloxi.example.org SIP/2.0", append([]string{
		"Via: SIP/2.0/UDP atlanta.example.com;branch=z9hG4bK4b43c2c3a1ee5f01",
		"Via: SIP/2.0/UDP pc33.atlanta.example.com;branch=z9hG4bK776asdhds;received=192.0.2.10",
		"Record-Route: <sip:192.0.2.20;lr>",
		`To: "Bob Builder" <sip:bob@biloxi.example.org>`,
		`From: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=1928301774`,
		"Call-ID: 9f2c11d03b7e44a1@atlanta.example.com",
		"CSeq: 2 INVITE",
		"Contact: <sip:alice@192.0.2.10:5060>",
		"Content-Type: application/sdp",
	}, pad...), sdp("alice", "192.0.2.10", 49172))
	b.fragmentedUDP(300*ms, proxy, bob, big, 1480)

	// REGISTER over TCP with a digest challenge.
	c := &tcpConn{b: b, cli: netip.MustParseAddrPort("192.0.2.10:51000"), srv: netip.MustParseAddrPort("192.0.2.20:5060"), cliSeq: 1000, srvSeq: 5000}
	c.segment(400*ms, true, netpkt.TCPSyn, nil)
	c.segment(401*ms, false, netpkt.TCPSyn|netpkt.TCPAck, nil)
	c.segment(402*ms, true, netpkt.TCPAck, nil)
	reg := func(cseq int, auth string) []byte {
		h := []string{
			"Via: SIP/2.0/TCP pc33.atlanta.example.com:51000;branch=z9hG4bK" + fmt.Sprintf("c0ffee01d00dfee%d", cseq),
			"Max-Forwards: 70",
			`To: "Alice Liddell" <sip:alice@atlanta.example.com>`,
			`From: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=3848276298220188511`,
			"Call-ID: c0ffee01d00dfeed@pc33.atlanta.example.com",
			fmt.Sprintf("CSeq: %d REGISTER", cseq),
			"Contact: <sip:alice@192.0.2.10:51000;transport=tcp>",
		}
		if auth != "" {
			h = append(h, auth)
		}
		return sipMsg("REGISTER sip:atlanta.example.com SIP/2.0", h, "")
	}
	c.segment(403*ms, true, netpkt.TCPAck|netpkt.TCPPsh, reg(1, ""))
	c.segment(410*ms, false, netpkt.TCPAck|netpkt.TCPPsh, sipMsg("SIP/2.0 401 Unauthorized", []string{
		"Via: SIP/2.0/TCP pc33.atlanta.example.com:51000;branch=z9hG4bKc0ffee01d00dfee1;received=192.0.2.10",
		`To: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=a6c85cf`,
		`From: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=3848276298220188511`,
		"Call-ID: c0ffee01d00dfeed@pc33.atlanta.example.com",
		"CSeq: 1 REGISTER",
		`WWW-Authenticate: Digest realm="atlanta.example.com", nonce="84a4cc6f3082121f32b42a2187831a9e", algorithm=MD5`,
	}, ""))
	c.segment(411*ms, true, netpkt.TCPAck, nil)
	c.segment(420*ms, true, netpkt.TCPAck|netpkt.TCPPsh, reg(2,
		`Authorization: Digest username="alice", realm="atlanta.example.com", nonce="84a4cc6f3082121f32b42a2187831a9e", uri="sip:atlanta.example.com", response="7587245234b3434cc3412213e5f113a5"`))
	c.segment(430*ms, false, netpkt.TCPAck|netpkt.TCPPsh, sipMsg("SIP/2.0 200 OK", []string{
		"Via: SIP/2.0/TCP pc33.atlanta.example.com:51000;branch=z9hG4bKc0ffee01d00dfee2;received=192.0.2.10",
		`To: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=a6c85cf`,
		`From: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=3848276298220188511`,
		"Call-ID: c0ffee01d00dfeed@pc33.atlanta.example.com",
		"CSeq: 2 REGISTER",
		"Contact: <sip:alice@192.0.2.10:51000;transport=tcp>;expires=3600",
	}, ""))
	c.segment(431*ms, true, netpkt.TCPAck, nil)

	// HEP v3 from a capture node to a collector, carrying an OPTIONS.
	options := sipMsg("OPTIONS sip:bob@biloxi.example.org SIP/2.0", []string{
		"Via: SIP/2.0/UDP pc33.atlanta.example.com;branch=z9hG4bK776asdhds",
		`From: "Alice Liddell" <sip:alice@atlanta.example.com>;tag=1928301774`,
		"To: <sip:bob@biloxi.example.org>",
		"Call-ID: a84b4c76e66710@pc33.atlanta.example.com",
		"CSeq: 7 OPTIONS",
	}, "")
	h, err := hep.Encode(&hep.Packet{
		Version: 3, Family: hep.FamilyIPv4, Proto: netpkt.ProtoUDP,
		Src: netip.MustParseAddr("192.0.2.10"), Dst: netip.MustParseAddr("198.51.100.30"), SrcPort: 5060, DstPort: 5060,
		Time: fixtureStart.Add(500 * ms), Type: hep.TypeSIP, NodeID: 2001, NodeName: "edge-node-west",
		AuthKey: "hep-secret-7f3", CorrelationID: "a84b4c76e66710@pc33.atlanta.example.com", Payload: options,
	})
	if err != nil {
		t.Fatal(err)
	}
	b.udp(500*ms, "203.0.113.60:47000", "203.0.113.50:9060", h)

	// SIP over IPv6.
	b.udp(600*ms, "[2001:db8:10::5]:5060", "[2001:db8:20::6]:5060", sipMsg("OPTIONS sip:[2001:db8:20::6] SIP/2.0", []string{
		"Via: SIP/2.0/UDP [2001:db8:10::5];branch=z9hG4bK4b43c2c3a1ee5f01",
		"From: <sip:alice@[2001:db8:10::5]>;tag=1928301774",
		"To: <sip:[2001:db8:20::6]>",
		"Call-ID: 9f2c11d03b7e44a1@2001:db8:10::5",
		"CSeq: 8 OPTIONS",
	}, ""))

	var buf bytes.Buffer
	w, err := pcapio.NewWriter(&buf, pcapio.WriterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ifc, _ := w.AddInterface(pcapio.Interface{LinkType: netpkt.LinkEthernet, SnapLen: 65535, Name: "eth0"})
	for i := range b.frames {
		b.frames[i].Interface = ifc
		if err := w.WritePacket(&b.frames[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func fixtureIdentifiersText() string {
	return "# Identifiers in identifiers.pcapng that must not survive anonymization.\n" +
		"# Generated by internal/anonymize/testdata_gen_test.go (go test -run TestIdentifiersFixture -anonymize.update).\n" +
		strings.Join(fixtureIdentifiers, "\n") + "\n"
}

// Requirements: 012/FR-003
func TestIdentifiersFixtureIsReproducible(t *testing.T) {
	capture := buildIdentifiersFixture(t)
	text := fixtureIdentifiersText()
	if *updateFixture {
		if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fixtureDir, "identifiers.pcapng"), capture, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fixtureDir, "identifiers.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(filepath.Join(fixtureDir, "identifiers.pcapng"))
	if err != nil {
		t.Fatalf("%v (run with -anonymize.update)", err)
	}
	if !bytes.Equal(got, capture) {
		t.Error("identifiers.pcapng differs from the generator (run with -anonymize.update)")
	}
	gotText, _ := os.ReadFile(filepath.Join(fixtureDir, "identifiers.txt"))
	if strings.ReplaceAll(string(gotText), "\r\n", "\n") != text {
		t.Error("identifiers.txt differs from the generator")
	}
	// Every listed identifier really is in the capture, in some form.
	for _, id := range fixtureIdentifiers {
		if !containsAnyForm(capture, id) {
			t.Errorf("fixture does not contain %q", id)
		}
	}
}

// containsAnyForm looks for the text form, or for an address in binary.
func containsAnyForm(b []byte, id string) bool {
	if bytes.Contains(bytes.ToLower(b), bytes.ToLower([]byte(id))) {
		return true
	}
	if a, err := netip.ParseAddr(id); err == nil {
		return bytes.Contains(b, a.AsSlice())
	}
	return false
}
