// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package filter

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"testing"

	"golang.org/x/net/bpf"
)

// Packet builders.

func eth(et uint16, vlans ...uint16) []byte {
	b := make([]byte, 12, 64)
	for i, v := range vlans {
		tpid := uint16(0x8100)
		if i == 0 && len(vlans) == 2 {
			tpid = 0x88a8
		}
		b = binary.BigEndian.AppendUint16(b, tpid)
		b = binary.BigEndian.AppendUint16(b, v)
	}
	return binary.BigEndian.AppendUint16(b, et)
}

func ipv4(src, dst string, proto byte, opts int, fragField uint16, l4 []byte) []byte {
	h := make([]byte, 20+4*opts)
	h[0] = byte(0x40 | (5 + opts))
	binary.BigEndian.PutUint16(h[2:], uint16(len(h)+len(l4)))
	binary.BigEndian.PutUint16(h[6:], fragField)
	h[8], h[9] = 64, proto
	copy(h[12:], netip.MustParseAddr(src).AsSlice())
	copy(h[16:], netip.MustParseAddr(dst).AsSlice())
	return append(h, l4...)
}

func ipv6(src, dst string, next byte, l4 []byte) []byte {
	h := make([]byte, 40)
	h[0] = 0x60
	binary.BigEndian.PutUint16(h[4:], uint16(len(l4)))
	h[6], h[7] = next, 64
	copy(h[8:], netip.MustParseAddr(src).AsSlice())
	copy(h[24:], netip.MustParseAddr(dst).AsSlice())
	return append(h, l4...)
}

func udp(sp, dp uint16, payload []byte) []byte {
	b := binary.BigEndian.AppendUint16(nil, sp)
	b = binary.BigEndian.AppendUint16(b, dp)
	b = binary.BigEndian.AppendUint16(b, uint16(8+len(payload)))
	return append(append(b, 0, 0), payload...)
}

func tcp(sp, dp uint16, payload []byte) []byte {
	b := binary.BigEndian.AppendUint16(nil, sp)
	b = binary.BigEndian.AppendUint16(b, dp)
	b = append(b, make([]byte, 8)...)
	b = append(b, 0x50, 0x18, 0xff, 0xff, 0, 0, 0, 0)
	return append(b, payload...)
}

// rtp returns an RTP packet with cc CSRCs and an extension of extWords
// words (none when extWords < 0), followed by 160 bytes of payload.
func rtp(cc int, extWords int) []byte {
	b := []byte{byte(0x80 | cc), 0, 0, 1, 0, 0, 0, 160, 0, 0, 0, 7}
	b = append(b, make([]byte, 4*cc)...)
	if extWords >= 0 {
		b[0] |= 0x10
		b = append(b, 0xbe, 0xde, byte(extWords>>8), byte(extWords))
		b = append(b, make([]byte, 4*extWords)...)
	}
	return append(b, make([]byte, 160)...)
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func baseConfig() *Config {
	return &Config{
		SIPPorts:     []uint16{5060},
		WSPorts:      []uint16{8080},
		RTPRanges:    []PortRange{{10000, 20000}},
		MaxRTPHeader: 72,
		Fragments:    true,
	}
}

func run(t *testing.T, c *Config, p []byte) int {
	t.Helper()
	prog, err := Compile(c)
	if err != nil {
		t.Fatal(err)
	}
	vm, err := bpf.NewVM(prog)
	if err != nil {
		t.Fatal(err)
	}
	got, err := vm.Run(p)
	if err != nil {
		t.Fatal(err)
	}
	if ref := reference(c, p); uint32(got) != ref {
		t.Fatalf("filter returned %d, reference %d", got, ref)
	}
	return got
}

const ipv4Off, udpLen = 14 + 20, 8

// Requirements: 001/FR-002, 001/FR-005
func TestFilterCases(t *testing.T) {
	sip := []byte("INVITE sip:bob@example.com SIP/2.0\r\n")
	v4 := func(proto byte, l4 []byte) []byte {
		return cat(eth(0x0800), ipv4("192.0.2.1", "198.51.100.2", proto, 0, 0, l4))
	}
	rtpLen := func(linkIP int, hdr int) int { return linkIP + udpLen + hdr }
	cases := []struct {
		name string
		cfg  func(*Config)
		pkt  []byte
		want int
	}{
		{"sip udp", nil, v4(17, udp(5060, 5060, sip)), Full},
		{"sip udp source port", nil, v4(17, udp(5060, 40000, sip)), Full},
		{"sip tcp", nil, v4(6, tcp(40000, 5060, sip)), Full},
		{"websocket tcp", nil, v4(6, tcp(8080, 40000, sip)), Full},
		{"websocket port over udp", nil, v4(17, udp(8080, 40000, sip)), 0},
		{"other udp", nil, v4(17, udp(53, 40000, sip)), 0},
		{"other tcp", nil, v4(6, tcp(443, 40000, sip)), 0},
		{"rtp plain", nil, v4(17, udp(10000, 10002, rtp(0, -1))), rtpLen(ipv4Off, 12)},
		{"rtp source in range", nil, v4(17, udp(10000, 40000, rtp(0, -1))), rtpLen(ipv4Off, 12)},
		{"rtp csrc", nil, v4(17, udp(10000, 10002, rtp(3, -1))), rtpLen(ipv4Off, 24)},
		{"rtp extension", nil, v4(17, udp(10000, 10002, rtp(1, 2))), rtpLen(ipv4Off, 12+4+4+8)},
		{"rtp header capped", nil, v4(17, udp(10000, 10002, rtp(15, 10))), rtpLen(ipv4Off, 72)},
		{"rtp custom cap", func(c *Config) { c.MaxRTPHeader = 16 }, v4(17, udp(10000, 10002, rtp(2, -1))), rtpLen(ipv4Off, 16)},
		{"rtcp mux", nil, v4(17, udp(10000, 10002, []byte{0x81, 200, 0, 6, 1, 2, 3, 4})), Full},
		{"rtcp odd port", nil, v4(17, udp(10001, 10003, []byte{0x81, 201, 0, 1, 1, 2, 3, 4})), Full},
		{"stun", nil, v4(17, udp(10000, 10002, []byte{0x00, 0x01, 0, 0, 0x21, 0x12, 0xa4, 0x42})), 0},
		{"dtls", nil, v4(17, udp(10000, 10002, []byte{22, 0xfe, 0xfd, 0, 0})), 0},
		{"rtp version 1", nil, v4(17, udp(10000, 10002, []byte{0x40, 0, 0, 1})), 0},
		{"one vlan", nil, cat(eth(0x0800, 100), ipv4("192.0.2.1", "198.51.100.2", 17, 0, 0, udp(10000, 10002, rtp(0, -1)))), rtpLen(18+20, 12)},
		{"qinq", nil, cat(eth(0x0800, 100, 200), ipv4("192.0.2.1", "198.51.100.2", 17, 0, 0, udp(10000, 10002, rtp(0, -1)))), rtpLen(22+20, 12)},
		{"ipv4 options", nil, cat(eth(0x0800), ipv4("192.0.2.1", "198.51.100.2", 17, 3, 0, udp(10000, 10002, rtp(0, -1)))), rtpLen(14+32, 12)},
		{"ipv6 rtp", nil, cat(eth(0x86dd), ipv6("2001:db8::1", "2001:db8::2", 17, udp(10000, 10002, rtp(0, -1)))), rtpLen(14+40, 12)},
		{"ipv6 sip", nil, cat(eth(0x86dd), ipv6("2001:db8::1", "2001:db8::2", 6, tcp(5060, 40000, sip))), Full},
		{"ipv6 hop-by-hop", nil, cat(eth(0x86dd), ipv6("2001:db8::1", "2001:db8::2", 0, udp(5060, 5060, sip))), 0},
		{"no link header", func(c *Config) { c.Link = LinkNone }, ipv4("192.0.2.1", "198.51.100.2", 17, 0, 0, udp(10000, 10002, rtp(0, -1))), 20 + udpLen + 12},
		{"no link header ipv6", func(c *Config) { c.Link = LinkNone }, ipv6("2001:db8::1", "2001:db8::2", 17, udp(5060, 5060, sip)), Full},
		{"arp", nil, cat(eth(0x0806), make([]byte, 28)), 0},
		{"ipv4 fragment", nil, v4fragment(0x2000), Full},
		{"ipv4 later fragment", nil, v4fragment(0x00b9), Full},
		{"ipv4 fragment disabled", func(c *Config) { c.Fragments = false }, v4fragment(0x2000), 0},
		{"ipv4 dont fragment bit", nil, v4fragment(0x4000), 0}, // not a fragment; ports 0 are not monitored
		{"ipv6 fragment", nil, cat(eth(0x86dd), ipv6("2001:db8::1", "2001:db8::2", 44, make([]byte, 16))), Full},
		{"exclude cidr", func(c *Config) { c.Exclude = []Rule{{Prefix: netip.MustParsePrefix("198.51.100.0/24")}} }, v4(17, udp(5060, 5060, sip)), 0},
		{"exclude other cidr", func(c *Config) { c.Exclude = []Rule{{Prefix: netip.MustParsePrefix("203.0.113.0/24")}} }, v4(17, udp(5060, 5060, sip)), Full},
		{"exclude port", func(c *Config) { c.Exclude = []Rule{{Port: 10002}} }, v4(17, udp(10000, 10002, rtp(0, -1))), 0},
		{"exclude ipv6 prefix", func(c *Config) { c.Exclude = []Rule{{Prefix: netip.MustParsePrefix("2001:db8::/33")}} }, cat(eth(0x86dd), ipv6("2001:db8::1", "2001:db8::2", 6, tcp(5060, 40000, sip))), 0},
		{"exclude cidr and port, port differs", func(c *Config) {
			c.Exclude = []Rule{{Prefix: netip.MustParsePrefix("192.0.2.0/24"), Port: 5080}}
		}, v4(17, udp(5060, 5060, sip)), Full},
		{"include miss", func(c *Config) { c.Include = []Rule{{Prefix: netip.MustParsePrefix("203.0.113.0/24")}} }, v4(17, udp(5060, 5060, sip)), 0},
		{"include hit", func(c *Config) { c.Include = []Rule{{Prefix: netip.MustParsePrefix("192.0.2.1/32")}} }, v4(17, udp(5060, 5060, sip)), Full},
		{"include vlan hit", func(c *Config) { c.Include = []Rule{{VLAN: 100}} }, cat(eth(0x0800, 100), ipv4("192.0.2.1", "198.51.100.2", 17, 0, 0, udp(5060, 5060, sip))), Full},
		{"include vlan miss", func(c *Config) { c.Include = []Rule{{VLAN: 100}} }, v4(17, udp(5060, 5060, sip)), 0},
		{"port rule never matches a fragment", func(c *Config) { c.Include = []Rule{{Port: 5060}} }, v4fragment(0x2000), 0},
		{"full length hit", func(c *Config) {
			c.FullLength = []Endpoint{{netip.MustParseAddr("198.51.100.2"), 10002}}
		}, v4(17, udp(10000, 10002, rtp(0, -1))), Full},
		{"full length source does not match", func(c *Config) {
			c.FullLength = []Endpoint{{netip.MustParseAddr("192.0.2.1"), 10000}}
		}, v4(17, udp(10000, 10002, rtp(0, -1))), rtpLen(ipv4Off, 12)},
		{"full length wrong port", func(c *Config) {
			c.FullLength = []Endpoint{{netip.MustParseAddr("198.51.100.2"), 10004}}
		}, v4(17, udp(10000, 10002, rtp(0, -1))), rtpLen(ipv4Off, 12)},
		{"full length ipv6 hit", func(c *Config) {
			c.FullLength = []Endpoint{{netip.MustParseAddr("192.0.2.9"), 10002}, {netip.MustParseAddr("2001:db8::2"), 10002}}
		}, cat(eth(0x86dd), ipv6("2001:db8::1", "2001:db8::2", 17, udp(10000, 10002, rtp(0, -1)))), Full},
		{"short rtp", nil, v4(17, udp(10000, 10002, []byte{0x80})), 0},
		{"truncated ethernet", nil, eth(0x0800)[:13], 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := baseConfig()
			if tc.cfg != nil {
				tc.cfg(c)
			}
			if got := run(t, c, tc.pkt); got != tc.want {
				t.Errorf("kept %d bytes, want %d", got, tc.want)
			}
		})
	}
}

func v4fragment(field uint16) []byte {
	return cat(eth(0x0800), ipv4("192.0.2.1", "198.51.100.2", 17, 0, field, make([]byte, 24)))
}

// Requirements: 001/FR-002
func TestFullLengthSetAtCapacity(t *testing.T) {
	c := baseConfig()
	c.Exclude = []Rule{{Prefix: netip.MustParsePrefix("203.0.113.0/24"), Port: 5080}, {VLAN: 4000}}
	for i := range 512 {
		c.FullLength = append(c.FullLength, Endpoint{netip.AddrFrom4([4]byte{198, 51, 100, byte(i % 200)}), uint16(10000 + 2*i)})
	}
	prog, err := Compile(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(prog) > MaxInstructions {
		t.Fatalf("%d instructions", len(prog))
	}
	t.Logf("512 endpoints: %d instructions", len(prog))
	if _, err := Assemble(prog); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 512; i += 37 {
		dst := fmt.Sprintf("198.51.100.%d", i%200)
		p := cat(eth(0x0800), ipv4("192.0.2.1", dst, 17, 0, 0, udp(30000, uint16(10000+2*i), rtp(0, -1))))
		if got := run(t, c, p); got != Full {
			t.Errorf("endpoint %d: kept %d", i, got)
		}
		p = cat(eth(0x0800), ipv4("192.0.2.1", dst, 17, 0, 0, udp(30000, uint16(10001+2*i), rtp(0, -1))))
		if got := run(t, c, p); got != ipv4Off+udpLen+12 {
			t.Errorf("neighbour port of %d: kept %d", i, got)
		}
	}
}

// Requirements: 001/FR-005
func TestCompileErrorsAndMetadata(t *testing.T) {
	if _, err := Compile(&Config{MaxRTPHeader: 72}); err == nil {
		t.Error("no ports accepted")
	}
	c := baseConfig()
	c.MaxRTPHeader = 8
	if _, err := Compile(c); err == nil {
		t.Error("header cap 8 accepted")
	}
	c = baseConfig()
	for i := range 1500 {
		c.FullLength = append(c.FullLength, Endpoint{netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8, 15: byte(i)}), uint16(i)})
	}
	if _, err := Compile(c); err == nil {
		t.Error("program over the kernel limit accepted")
	}
	c = baseConfig()
	c.Include = []Rule{{VLAN: 7}}
	c.VLANMetadata = true
	prog, err := Compile(c)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, ins := range prog {
		if e, ok := ins.(bpf.LoadExtension); ok && (e.Num == bpf.ExtVLANTag || e.Num == bpf.ExtVLANTagPresent) {
			found++
		}
	}
	// One present-check and one tag load per place the rules run:
	// fragments, SIP and RTP.
	if found != 6 {
		t.Errorf("%d VLAN metadata loads, want 6", found)
	}
}

func TestFarJumpsAreExpanded(t *testing.T) {
	var a asm
	a.emit(bpf.LoadConstant{Dst: bpf.RegA, Val: 1})
	a.jmp(bpf.JumpEqual, 1, "end", "")
	a.jmp(bpf.JumpEqual, 2, "", "end")
	for range 600 {
		a.emit(bpf.TAX{})
	}
	a.emit(bpf.RetConstant{Val: 5})
	a.label("end")
	a.emit(bpf.RetConstant{Val: 9})
	prog, err := a.assemble()
	if err != nil {
		t.Fatal(err)
	}
	vm, err := bpf.NewVM(prog)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := vm.Run([]byte{0}); got != 9 {
		t.Errorf("got %d", got)
	}
	var b asm
	b.label("x")
	b.ja("x")
	if _, err := b.assemble(); err == nil {
		t.Error("backward jump accepted")
	}
}
