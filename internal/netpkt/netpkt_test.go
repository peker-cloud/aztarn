// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netpkt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"testing"
)

var (
	a4 = netip.MustParseAddr("192.0.2.10")
	b4 = netip.MustParseAddr("198.51.100.20")
	a6 = netip.MustParseAddr("2001:db8::10")
	b6 = netip.MustParseAddr("2001:db8::20")
)

func ethLink(vlans ...uint16) []byte {
	l := []byte{0x02, 0, 0, 0, 0, 1, 0x02, 0, 0, 0, 0, 2}
	for _, v := range vlans {
		l = binary.BigEndian.AppendUint16(l, EtherVLAN)
		l = binary.BigEndian.AppendUint16(l, v)
	}
	return binary.BigEndian.AppendUint16(l, EtherIPv4)
}

func sll2Link(et uint16) []byte {
	l := make([]byte, 20)
	binary.BigEndian.PutUint16(l, et)
	return l
}

func sllLink(et uint16) []byte {
	l := make([]byte, 16)
	binary.BigEndian.PutUint16(l[14:], et)
	return l
}

func mustEncode(t *testing.T, p *Packet) []byte {
	t.Helper()
	b, err := Encode(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// checkTransport verifies the checksums of a decoded frame independently.
func checkTransport(t *testing.T, frame []byte, p *Packet) {
	t.Helper()
	ipStart := len(p.Link)
	if p.IP.Version == 4 {
		ihl := int(frame[ipStart]&0x0f) * 4
		if Checksum(frame[ipStart:ipStart+ihl]) != 0 {
			t.Error("IPv4 header checksum is wrong")
		}
		total := int(binary.BigEndian.Uint16(frame[ipStart+2:]))
		seg := frame[ipStart+ihl : ipStart+total] // without link padding
		if !VerifyTransport(p.IP.Src, p.IP.Dst, p.IP.Proto, seg) {
			t.Error("transport checksum is wrong")
		}
		return
	}
	seg := frame[ipStart+40+len(p.IP.Extensions):]
	if !VerifyTransport(p.IP.Src, p.IP.Dst, p.IP.Proto, seg) {
		t.Error("transport checksum is wrong")
	}
}

// Requirements: 012/FR-003
func TestUDPOverEthernetWithVLANsRoundTrip(t *testing.T) {
	sip := []byte("INVITE sip:bob@example.com SIP/2.0\r\n\r\n")
	in := &Packet{
		LinkType: LinkEthernet, Link: ethLink(100, 200), EtherType: EtherIPv4,
		IP:      IP{Version: 4, Src: a4, Dst: b4, Proto: ProtoUDP, TTL: 64, ID: 77, DontFragment: true},
		UDP:     &UDP{SrcPort: 5060, DstPort: 5062},
		Payload: sip,
	}
	frame := mustEncode(t, in)
	frame = append(frame, 0, 0, 0, 0) // Ethernet trailer padding
	p, err := Decode(LinkEthernet, frame)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.VLANs) != 2 || p.VLANs[0] != 100 || p.VLANs[1] != 200 {
		t.Errorf("VLANs %v", p.VLANs)
	}
	if p.IP.Src != a4 || p.IP.Dst != b4 || p.IP.ID != 77 || !p.IP.DontFragment || p.UDP.SrcPort != 5060 || p.UDP.DstPort != 5062 {
		t.Errorf("decoded %+v %+v", p.IP, p.UDP)
	}
	if !bytes.Equal(p.Payload, sip) {
		t.Errorf("payload %q (padding not trimmed?)", p.Payload)
	}
	checkTransport(t, frame, p)
	again := mustEncode(t, p)
	if !bytes.Equal(again, frame[:len(frame)-4]) {
		t.Error("re-encoding a decoded frame changed its bytes")
	}
}

// Requirements: 012/FR-003
func TestTCPOverIPv6InSLL2RoundTrip(t *testing.T) {
	in := &Packet{
		LinkType: LinkSLL2, Link: sll2Link(EtherIPv6), EtherType: EtherIPv6,
		IP:      IP{Version: 6, Src: a6, Dst: b6, Proto: ProtoTCP, NextHeader: ProtoTCP, TTL: 61, FlowLabel: 0x12345, TOS: 0xb8},
		TCP:     &TCP{SrcPort: 5060, DstPort: 40000, Seq: 1000, Ack: 2000, Flags: TCPAck | TCPPsh, Window: 512, Options: []byte{1, 1, 1, 0}},
		Payload: []byte("SIP/2.0 200 OK\r\n\r\n"),
	}
	frame := mustEncode(t, in)
	p, err := Decode(LinkSLL2, frame)
	if err != nil {
		t.Fatal(err)
	}
	if p.IP.Version != 6 || p.IP.FlowLabel != 0x12345 || p.IP.TOS != 0xb8 || p.TCP.Seq != 1000 || p.TCP.Ack != 2000 || p.TCP.Flags != TCPAck|TCPPsh || !bytes.Equal(p.TCP.Options, []byte{1, 1, 1, 0}) {
		t.Errorf("decoded %+v %+v", p.IP, p.TCP)
	}
	checkTransport(t, frame, p)
	if !bytes.Equal(mustEncode(t, p), frame) {
		t.Error("re-encoding changed the bytes")
	}
}

// Requirements: 012/FR-003
func TestIPv6ExtensionHeadersAreKept(t *testing.T) {
	// One destination-options header (8 bytes of padding) before UDP.
	ext := []byte{ProtoUDP, 0, 1, 4, 0, 0, 0, 0}
	in := &Packet{
		LinkType: LinkRaw, EtherType: EtherIPv6,
		IP:      IP{Version: 6, Src: a6, Dst: b6, Proto: ProtoUDP, NextHeader: 60, Extensions: ext, TTL: 1},
		UDP:     &UDP{SrcPort: 1, DstPort: 2},
		Payload: []byte{9, 9},
	}
	frame := mustEncode(t, in)
	p, err := Decode(LinkRaw, frame)
	if err != nil {
		t.Fatal(err)
	}
	if p.UDP == nil || p.IP.NextHeader != 60 || !bytes.Equal(p.IP.Extensions, ext) {
		t.Fatalf("decoded %+v", p.IP)
	}
	checkTransport(t, frame, p)
}

// Requirements: 012/FR-003
func TestSLLAndRawIPv4(t *testing.T) {
	for _, lt := range []uint16{LinkSLL, LinkRaw, LinkIPv4} {
		in := &Packet{LinkType: lt, EtherType: EtherIPv4, IP: IP{Version: 4, Src: a4, Dst: b4, Proto: ProtoUDP, TTL: 3}, UDP: &UDP{SrcPort: 7078, DstPort: 7080}, Payload: make([]byte, 172)}
		if lt == LinkSLL {
			in.Link = sllLink(EtherIPv4)
		}
		frame := mustEncode(t, in)
		p, err := Decode(lt, frame)
		if err != nil {
			t.Fatalf("link %d: %v", lt, err)
		}
		if p.UDP.DstPort != 7080 || len(p.Payload) != 172 {
			t.Errorf("link %d: %+v", lt, p.UDP)
		}
		checkTransport(t, frame, p)
	}
}

func TestChecksumKnownVector(t *testing.T) {
	// RFC 1071 example bytes.
	b := []byte{0x00, 0x01, 0xf2, 0x03, 0xf4, 0xf5, 0xf6, 0xf7}
	if got := Checksum(b); got != ^uint16(0xddf2) {
		t.Errorf("Checksum = %#04x", got)
	}
}

func fragments(t *testing.T, payloadLen int, sizes ...int) (*Packet, [][]byte) {
	t.Helper()
	payload := make([]byte, payloadLen)
	for i := range payload {
		payload[i] = byte(i)
	}
	whole := &Packet{LinkType: LinkEthernet, Link: ethLink(), EtherType: EtherIPv4, IP: IP{Version: 4, Src: a4, Dst: b4, Proto: ProtoUDP, TTL: 9, ID: 4242}, UDP: &UDP{SrcPort: 5060, DstPort: 5060}, Payload: payload}
	frame := mustEncode(t, whole)
	datagram := frame[14+20:] // UDP header and payload
	var out [][]byte
	off := 0
	for i, n := range sizes {
		last := i == len(sizes)-1
		if last {
			n = len(datagram) - off
		}
		f := &Packet{LinkType: LinkEthernet, Link: ethLink(), EtherType: EtherIPv4, IP: IP{Version: 4, Src: a4, Dst: b4, Proto: ProtoUDP, TTL: 9, ID: 4242, Fragment: true, MoreFragments: !last, FragOffset: uint16(off / 8)}, Payload: datagram[off : off+n]}
		out = append(out, mustEncode(t, f))
		off += n
	}
	return whole, out
}

// Requirements: 012/FR-003
func TestReassembleIPv4FragmentsInAnyOrder(t *testing.T) {
	whole, frs := fragments(t, 3000, 1480, 1480, 0)
	r := NewReassembler(4)
	var got *Packet
	for _, i := range []int{2, 0, 1} {
		p, err := Decode(LinkEthernet, frs[i])
		if err != nil {
			t.Fatal(err)
		}
		if !p.IP.Fragment || p.UDP != nil {
			t.Fatalf("fragment %d decoded as %+v", i, p.IP)
		}
		out, err := r.Add(p)
		if err != nil {
			t.Fatal(err)
		}
		if out != nil {
			got = out
		}
	}
	if got == nil || got.UDP == nil || !bytes.Equal(got.Payload, whole.Payload) {
		t.Fatalf("reassembly failed: %+v", got)
	}
	if r.Pending() != 0 {
		t.Errorf("%d datagrams still pending", r.Pending())
	}
	frame := mustEncode(t, got)
	checkTransport(t, frame, got)
}

func TestReassemblerIsBoundedAndRejectsOverlaps(t *testing.T) {
	r := NewReassembler(2)
	for id := range 5 {
		_, frs := fragments(t, 2000, 1000, 0)
		p, _ := Decode(LinkEthernet, frs[0])
		p.IP.ID = uint16(id)
		if _, err := r.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	if r.Pending() != 2 || r.Evicted != 3 {
		t.Errorf("pending %d evicted %d", r.Pending(), r.Evicted)
	}
	_, frs := fragments(t, 2000, 1000, 0)
	p1, _ := Decode(LinkEthernet, frs[0])
	p1.IP.ID = 999
	_, _ = r.Add(p1)
	p2, _ := Decode(LinkEthernet, frs[0])
	p2.IP.ID = 999
	if _, err := r.Add(p2); !errors.Is(err, ErrOverlap) {
		t.Errorf("overlap: %v", err)
	}
}

func TestDecodeRejectsTruncatedAndUnsupported(t *testing.T) {
	good := mustEncode(t, &Packet{LinkType: LinkEthernet, Link: ethLink(), EtherType: EtherIPv4, IP: IP{Version: 4, Src: a4, Dst: b4, Proto: ProtoUDP}, UDP: &UDP{}, Payload: []byte{1}})
	for n := range len(good) {
		if _, err := Decode(LinkEthernet, good[:n]); err == nil {
			t.Errorf("truncated to %d bytes: accepted", n)
		}
	}
	if _, err := Decode(9999, good); !errors.Is(err, ErrUnsupported) {
		t.Errorf("unknown link type: %v", err)
	}
	arp := append(ethLink()[:12], 0x08, 0x06, 0, 0)
	if _, err := Decode(LinkEthernet, arp); !errors.Is(err, ErrUnsupported) {
		t.Errorf("ARP: %v", err)
	}
}
