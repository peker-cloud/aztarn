// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netpkt

import (
	"bytes"
	"testing"
)

// Requirements: 012/FR-004
func FuzzDecode(f *testing.F) {
	seed := func(p *Packet) {
		b, err := Encode(p)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(p.LinkType, b)
	}
	seed(&Packet{LinkType: LinkEthernet, Link: ethLink(7), EtherType: EtherIPv4, IP: IP{Version: 4, Src: a4, Dst: b4, Proto: ProtoUDP}, UDP: &UDP{SrcPort: 5060, DstPort: 5060}, Payload: []byte("OPTIONS sip:x SIP/2.0\r\n")})
	seed(&Packet{LinkType: LinkSLL2, Link: sll2Link(EtherIPv6), EtherType: EtherIPv6, IP: IP{Version: 6, Src: a6, Dst: b6, Proto: ProtoTCP, NextHeader: ProtoTCP}, TCP: &TCP{SrcPort: 1, DstPort: 2}, Payload: []byte{1}})
	seed(&Packet{LinkType: LinkRaw, EtherType: EtherIPv4, IP: IP{Version: 4, Src: a4, Dst: b4, Proto: ProtoUDP, Fragment: true, MoreFragments: true}, Payload: make([]byte, 16)})

	f.Fuzz(func(t *testing.T, linkType uint16, data []byte) {
		p, err := Decode(linkType, data)
		if err != nil {
			return
		}
		// Whatever decodes must re-encode, and the result must decode to
		// the same addresses, ports and payload.
		b, err := Encode(p)
		if err != nil {
			return // e.g. options of an odd length that the encoder refuses
		}
		q, err := Decode(linkType, b)
		if err != nil {
			t.Fatalf("re-encoded frame does not decode: %v", err)
		}
		if q.IP.Src != p.IP.Src || q.IP.Dst != p.IP.Dst || q.IP.Proto != p.IP.Proto || !bytes.Equal(q.Payload, p.Payload) {
			t.Fatalf("round trip changed the packet:\n%+v\n%+v", p.IP, q.IP)
		}
		if (p.UDP == nil) != (q.UDP == nil) || (p.TCP == nil) != (q.TCP == nil) {
			t.Fatal("round trip changed the transport")
		}
	})
}
