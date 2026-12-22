// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package filter

import (
	"net/netip"
	"testing"

	"golang.org/x/net/bpf"
)

// FuzzFilterVsReference runs random packets through the generated program
// and the reference, for every link variant and a configuration with
// rules and full-length endpoints.
//
// Requirements: 001/FR-002, 001/FR-005
func FuzzFilterVsReference(f *testing.F) {
	sip := []byte("OPTIONS sip:a@example.com SIP/2.0\r\n")
	f.Add(cat(eth(0x0800, 100), ipv4("192.0.2.1", "198.51.100.2", 17, 1, 0, udp(10000, 10002, rtp(2, 1)))))
	f.Add(cat(eth(0x86dd), ipv6("2001:db8::1", "2001:db8::2", 17, udp(10000, 10002, rtp(0, -1)))))
	f.Add(cat(eth(0x0800), ipv4("192.0.2.1", "198.51.100.2", 6, 0, 0, tcp(5060, 40000, sip))))
	f.Add(v4fragment(0x2000))
	f.Add(ipv4("192.0.2.1", "198.51.100.2", 17, 0, 0, udp(5060, 5060, sip)))

	cfgs := []*Config{baseConfig(), baseConfig(), baseConfig()}
	cfgs[1].Link = LinkNone
	for _, c := range cfgs[1:] {
		c.Exclude = []Rule{{Prefix: netip.MustParsePrefix("203.0.113.0/25"), Port: 5060}, {VLAN: 300}}
		c.Include = []Rule{{Prefix: netip.MustParsePrefix("192.0.2.0/24")}, {Prefix: netip.MustParsePrefix("2001:db8::/32")}, {Port: 12000}}
		c.FullLength = []Endpoint{
			{netip.MustParseAddr("198.51.100.2"), 10002},
			{netip.MustParseAddr("198.51.100.3"), 10002},
			{netip.MustParseAddr("198.51.100.2"), 10010},
			{netip.MustParseAddr("2001:db8::2"), 10002},
		}
		c.MaxRTPHeader = 40
	}
	vms := make([]*bpf.VM, len(cfgs))
	for i, c := range cfgs {
		prog, err := Compile(c)
		if err != nil {
			f.Fatal(err)
		}
		if vms[i], err = bpf.NewVM(prog); err != nil {
			f.Fatal(err)
		}
	}
	f.Fuzz(func(t *testing.T, p []byte) {
		for i, c := range cfgs {
			got, err := vms[i].Run(p)
			if err != nil {
				t.Fatal(err)
			}
			if ref := reference(c, p); uint32(got) != ref {
				t.Fatalf("config %d: filter %d, reference %d", i, got, ref)
			}
		}
	})
}
