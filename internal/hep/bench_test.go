// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hep

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

// BenchmarkDecodeSIP decodes a HEP v3 packet carrying a 600-byte SIP
// message, as received by the collector's HEP input.
func BenchmarkDecodeSIP(b *testing.B) {
	pkt, err := Encode(&Packet{
		Version: 3, Family: FamilyIPv4, Proto: 17, Type: TypeSIP,
		Src: netip.MustParseAddr("192.0.2.10"), Dst: netip.MustParseAddr("198.51.100.30"), SrcPort: 5060, DstPort: 5060,
		Time: time.Date(2026, 3, 14, 9, 26, 53, 0, time.UTC), NodeID: 1,
		Payload: []byte("INVITE sip:bob@biloxi.example.org SIP/2.0\r\n" + strings.Repeat("X-Pad: 0123456789abcdef\r\n", 22) + "\r\n"),
	})
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(pkt)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Decode(pkt); err != nil {
			b.Fatal(err)
		}
	}
}
