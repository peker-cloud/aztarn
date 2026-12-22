// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepout

import (
	"bytes"
	"net/netip"
	"testing"

	"github.com/peker-cloud/aztarn/internal/hep"
)

// Every record that encodes decodes back to the same fields.
//
// Requirements: 001/FR-021
func FuzzHEPEncodeDecode(f *testing.F) {
	f.Add(true, uint8(1), uint8(17), uint32(2001), "hep-secret", "", sipRaw, uint16(5060), uint16(5061), int64(ts))
	f.Add(false, uint8(5), uint8(17), uint32(0), "", "a84b4c76e66710@example.com", rtcpRaw, uint16(40001), uint16(50001), int64(0))
	f.Fuzz(func(t *testing.T, v4 bool, typ, proto uint8, node uint32, password, corr string, payload []byte, sport, dport uint16, tsNs int64) {
		src, dst := netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::2")
		if v4 {
			src, dst = netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("198.51.100.2")
		}
		r := &Record{
			Type: typ, Proto: proto, Src: netip.AddrPortFrom(src, sport), Dst: netip.AddrPortFrom(dst, dport),
			TsNs: tsNs, CorrelationID: []byte(corr), Payload: payload,
		}
		b, err := Encode(r, node, password)
		if err != nil {
			return // too large, or a time HEP cannot carry
		}
		if len(b) > hep.MaxSize {
			t.Fatalf("%d bytes encoded", len(b))
		}
		p, err := hep.Decode(b)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if p.Type != typ || p.Proto != proto || p.NodeID != node || p.AuthKey != password || p.CorrelationID != corr ||
			p.Src != src || p.Dst != dst || p.SrcPort != sport || p.DstPort != dport ||
			p.Time.UnixMicro() != tsNs/1000 || !bytes.Equal(p.Payload, payload) {
			t.Errorf("round trip: %+v", p)
		}
	})
}
