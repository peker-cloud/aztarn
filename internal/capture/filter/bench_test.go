// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package filter

import (
	"net/netip"
	"testing"

	"golang.org/x/net/bpf"
)

func benchVM(tb testing.TB, endpoints int) (*bpf.VM, []byte) {
	tb.Helper()
	c := &Config{
		Link: LinkEthernet, SIPPorts: []uint16{5060}, RTPRanges: []PortRange{{Lo: 10000, Hi: 60000}},
		MaxRTPHeader: 72, Fragments: true,
	}
	for i := range endpoints {
		c.FullLength = append(c.FullLength, Endpoint{Addr: netip.AddrFrom4([4]byte{198, 51, 100, byte(i % 250)}), Port: uint16(20000 + 2*i)})
	}
	prog, err := Compile(c)
	if err != nil {
		tb.Fatal(err)
	}
	vm, err := bpf.NewVM(prog)
	if err != nil {
		tb.Fatal(err)
	}
	pkt := cat(eth(0x0800), ipv4("192.0.2.10", "198.51.100.20", 17, 0, 0, udp(10000, 30000, rtp(0, -1))))
	return vm, pkt
}

// Requirements: 001/FR-002, 001/FR-014
func TestFilterVMDoesNotAllocate(t *testing.T) {
	vm, pkt := benchVM(t, 512)
	if n := testing.AllocsPerRun(1000, func() { vm.Run(pkt) }); n != 0 {
		t.Errorf("%v allocations per packet", n)
	}
}

// BenchmarkFilterVM runs the compiled filter with a full set of 512
// full-length endpoints over an RTP packet that matches none of them.
func BenchmarkFilterVM(b *testing.B) {
	vm, pkt := benchVM(b, 512)
	b.ReportAllocs()
	for b.Loop() {
		vm.Run(pkt)
	}
}
