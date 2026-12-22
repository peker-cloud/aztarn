// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netpkt

import (
	"net/netip"
	"testing"
)

// BenchmarkDecodeRTPFrame decodes an Ethernet/IPv4/UDP frame carrying a
// 172-byte RTP packet: the hot path of every captured media packet.
func BenchmarkDecodeRTPFrame(b *testing.B) {
	frame, err := Encode(&Packet{
		LinkType: LinkEthernet, Link: []byte{0x02, 0, 0, 0, 0, 2, 0x02, 0, 0, 0, 0, 1, 0x08, 0x00}, EtherType: EtherIPv4,
		IP:      IP{Version: 4, Src: netip.MustParseAddr("192.0.2.10"), Dst: netip.MustParseAddr("198.51.100.30"), Proto: ProtoUDP, TTL: 64},
		UDP:     &UDP{SrcPort: 40000, DstPort: 50000},
		Payload: make([]byte, 172),
	})
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(frame)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode(LinkEthernet, frame); err != nil {
			b.Fatal(err)
		}
	}
}
