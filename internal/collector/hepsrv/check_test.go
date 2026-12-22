// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"bytes"
	"net/netip"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/hep"
)

// Each check of contracts/hep-input.md, in order: a packet failing two
// checks is refused by the first.
//
// Requirements: 002/FR-002, 002/FR-003, 002/FR-027
func TestCheck(t *testing.T) {
	srcs := mustSources(t)
	mod := func(f func(p *hep.Packet)) []byte {
		p := sipPacket()
		f(p)
		return encode(t, p)
	}
	for _, tc := range []struct {
		name   string
		b      []byte
		from   netip.Addr
		reason string
	}{
		{"accepted", encode(t, sipPacket()), keyedAddr, ""},
		{"too large", bytes.Repeat([]byte{'x'}, MaxPacket+1), keyedAddr, ReasonTooLarge},
		{"malformed", []byte("HEP3\x00\x03"), keyedAddr, ReasonMalformed},
		{"not HEP", []byte("INVITE sip:a@example.com SIP/2.0\r\n"), keyedAddr, ReasonMalformed},
		{"unknown source before key", mod(func(p *hep.Packet) { p.AuthKey = "wrong" }), otherAddr, ReasonUnknownSource},
		{"v2 from a keyed source", mod(func(p *hep.Packet) { p.Version = 2 }), keyedAddr, ReasonV2NeedsNoKey},
		{"wrong key", mod(func(p *hep.Packet) { p.AuthKey = "s3cret-hep-kez" }), keyedAddr, ReasonWrongKey},
		{"no key", mod(func(p *hep.Packet) { p.AuthKey = "" }), keyedAddr, ReasonWrongKey},
		{"key prefix", mod(func(p *hep.Packet) { p.AuthKey = testKey[:4] }), keyedAddr, ReasonWrongKey},
		{"wrong key before node ID", mod(func(p *hep.Packet) { p.AuthKey, p.NodeID = "x", 9 }), keyedAddr, ReasonWrongKey},
		{"unknown node ID", mod(func(p *hep.Packet) { p.NodeID = 9 }), keyedAddr, ReasonUnknownNodeID},
		{"node ID before timestamp", mod(func(p *hep.Packet) { p.NodeID, p.Time = 9, time.Unix(0, 0) }), keyedAddr, ReasonUnknownNodeID},
		{"no timestamp", mod(func(p *hep.Packet) { p.Time = time.Unix(0, 0) }), keyedAddr, ReasonMissingTimestamp},
		{"timestamp before type", mod(func(p *hep.Packet) { p.Time, p.Type = time.Unix(0, 0), hep.TypeRTP }), keyedAddr, ReasonMissingTimestamp},
		{"RTP", mod(func(p *hep.Packet) { p.Type = hep.TypeRTP }), keyedAddr, ReasonUnsupportedType},
		{"RTCP", mod(func(p *hep.Packet) { p.Type = hep.TypeRTCP }), keyedAddr, ""},
		{"no_key v2, any node ID", mod(func(p *hep.Packet) { p.Version, p.AuthKey, p.NodeID = 2, "", 7 }), openAddr, ""},
		{"no_key v3 with a key chunk", mod(func(p *hep.Packet) { p.AuthKey = "anything" }), openAddr, ""},
		{"no_key v2 without time", mod(func(p *hep.Packet) { p.Version, p.Time = 2, time.Unix(0, 0) }), openAddr, ReasonMissingTimestamp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, src, reason := Check(tc.b, tc.from, srcs)
			if reason != tc.reason {
				t.Fatalf("reason %q, want %q", reason, tc.reason)
			}
			if reason == "" && (p == nil || src == nil) {
				t.Fatal("accepted packet without its source")
			}
		})
	}
}

// Requirements: 002/FR-002, 002/FR-003
func TestSources(t *testing.T) {
	srcs := mustSources(t)
	if s := srcs.Lookup(netip.MustParseAddr("::ffff:192.0.2.10")); s == nil || s.Name != "edge-proxy" || s.Auth() != nodes.AuthHEPKey {
		t.Errorf("mapped IPv4: %+v", s)
	}
	if s := srcs.Lookup(netip.MustParseAddr("198.51.100.15")); s == nil || s.Auth() != nodes.AuthNone {
		t.Errorf("no_key source: %+v", s)
	}
	if srcs.Lookup(netip.MustParseAddr("198.51.100.16")) != nil {
		t.Error("address outside the CIDR matched")
	}
	if s := srcs.Lookup(keyedAddr); s.NodeAllowed(2003) || !s.NodeAllowed(2002) {
		t.Error("node_ids not applied")
	}
	if s := srcs.Lookup(openAddr); !s.NodeAllowed(12345) {
		t.Error("a source without node_ids refuses a capture ID")
	}
	// An empty allowlist accepts nothing.
	empty, _ := NewSources(nil)
	if _, _, r := Check(encode(t, sipPacket()), keyedAddr, empty); r != ReasonUnknownSource || empty.Len() != 0 {
		t.Errorf("empty allowlist: %q", r)
	}
	if _, err := NewSources([]config.HEPSource{{Name: "x", Addresses: []string{"192.0.2.1/32"}, KeyFile: "/k"}}); err == nil {
		t.Error("source with an unresolved key accepted")
	}
	if _, err := NewSources([]config.HEPSource{{Name: "x", Addresses: []string{"192.0.2.1"}, NoKey: true}}); err == nil {
		t.Error("address without prefix length accepted")
	}
}

func BenchmarkKeyMatches(b *testing.B) {
	s := mustSources(b).Lookup(keyedAddr)
	for b.Loop() {
		s.KeyMatches(testKey)
	}
}
