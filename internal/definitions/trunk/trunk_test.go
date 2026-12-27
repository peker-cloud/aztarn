// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trunk

import (
	"fmt"
	"net/netip"
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/definitions"
)

func addr(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }

const (
	phone    = "10.0.0.5:5060"
	proxy    = "10.0.0.1:5060"
	border   = "10.0.0.2:5080"
	carrierA = "192.0.2.10:5060"
	carrierB = "198.51.100.20:5060"
)

func hop(src, dst string, answered bool) Hop {
	return Hop{Src: addr(src), Dst: addr(dst), Nodes: []string{"edge-1"}, Answered: answered}
}

func network(name, net string) definitions.Trunk {
	return definitions.Trunk{Name: name, Matches: []definitions.Match{{Network: net}}}
}

func compile(t testing.TB, list ...definitions.Trunk) *Matcher {
	t.Helper()
	d := &definitions.Document{Format: definitions.Format, Trunks: list}
	if err := definitions.Validate(d); err != nil {
		t.Fatal(err)
	}
	return Compile(d)
}

func with(raw string) Hop {
	h := hop(carrierA, proxy, true)
	h.Raw = []byte("INVITE sip:1002@example.com SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK1\r\nFrom: <sip:1001@example.com>;tag=a\r\n" +
		"To: <sip:1002@example.com>\r\nCall-ID: x@example.com\r\nCSeq: 1 INVITE\r\n" + raw + "Content-Length: 0\r\n\r\n")
	return h
}

// Requirements: 006/FR-022
func TestTrunkOfAnAddress(t *testing.T) {
	low, high, off := 10, 200, false
	for _, c := range []struct {
		name string
		list []definitions.Trunk
		hop  Hop
		want string // of the sender, all that match
	}{
		{"an address", []definitions.Trunk{network("a", "192.0.2.10")}, hop(carrierA, proxy, true), "[a]"},
		{"a network", []definitions.Trunk{network("a", "192.0.2.0/28")}, hop(carrierA, proxy, true), "[a]"},
		{"another network", []definitions.Trunk{network("a", "192.0.2.0/29")}, hop(carrierA, proxy, true), "[]"},
		{"IPv6", []definitions.Trunk{network("a", "2001:db8::/32")}, hop("[2001:db8::7]:5060", "[2001:db9::1]:5060", true), "[a]"},
		{"IPv4 written in IPv6", []definitions.Trunk{network("a", "192.0.2.0/24")}, hop("[::ffff:192.0.2.10]:5060", proxy, true), "[a]"},
		{"off", []definitions.Trunk{{Name: "a", Enabled: &off, Matches: []definitions.Match{{Network: "192.0.2.10"}}}}, hop(carrierA, proxy, true), "[]"},
		{"a port", []definitions.Trunk{{Name: "a", Matches: []definitions.Match{{Network: "192.0.2.10", Ports: []string{"5061", "5060-5060"}}}}}, hop(carrierA, proxy, true), "[a]"},
		{"another port", []definitions.Trunk{{Name: "a", Matches: []definitions.Match{{Network: "192.0.2.10", Ports: []string{"5061-5080"}}}}}, hop(carrierA, proxy, true), "[]"},
		{"a node", []definitions.Trunk{{Name: "a", Matches: []definitions.Match{{Network: "192.0.2.10", Nodes: []string{"edge-1"}}}}}, hop(carrierA, proxy, true), "[a]"},
		{"another node", []definitions.Trunk{{Name: "a", Matches: []definitions.Match{{Network: "192.0.2.10", Nodes: []string{"edge-2"}}}}}, hop(carrierA, proxy, true), "[]"},
		{"the longest network", []definitions.Trunk{network("a", "192.0.2.0/24"), network("b", "192.0.2.8/29")}, hop(carrierA, proxy, true), "[b a]"},
		{"the priority before it", []definitions.Trunk{network("b", "192.0.2.8/29"), {Name: "a", Priority: &high, Matches: []definitions.Match{{Network: "192.0.2.0/24"}}}}, hop(carrierA, proxy, true), "[a b]"},
		{"a low priority", []definitions.Trunk{network("b", "192.0.2.0/24"), {Name: "a", Priority: &low, Matches: []definitions.Match{{Network: "192.0.2.10"}}}}, hop(carrierA, proxy, true), "[b a]"},
		{"then the name", []definitions.Trunk{network("b", "192.0.2.10"), network("a", "192.0.2.10")}, hop(carrierA, proxy, true), "[a b]"},
	} {
		in, _ := compile(t, c.list...).FindAll([]Hop{c.hop})
		if got := fmt.Sprint(in); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		slices.Reverse(c.list)
		if again, _ := compile(t, c.list...).FindAll([]Hop{c.hop}); !slices.Equal(in, again) {
			t.Errorf("%s: in another order of the document %v", c.name, again)
		}
	}
}

// Requirements: 006/FR-022
func TestTrunkByHeader(t *testing.T) {
	header := func(h definitions.HeaderMatch) definitions.Trunk {
		return definitions.Trunk{Name: "h", Matches: []definitions.Match{{Network: "192.0.2.10", Header: &h}}}
	}
	for _, c := range []struct {
		name  string
		match definitions.HeaderMatch
		raw   string
		want  bool
	}{
		{"equal", definitions.HeaderMatch{Name: "X-Customer", Equals: "seven"}, "x-customer:  seven \r\n", true},
		{"not only the beginning", definitions.HeaderMatch{Name: "X-Customer", Equals: "seven"}, "X-Customer: seventy\r\n", false},
		{"a prefix", definitions.HeaderMatch{Name: "X-Customer", Prefix: "sev"}, "X-Customer: seventy\r\n", true},
		{"the second one", definitions.HeaderMatch{Name: "X-Customer", Equals: "seven"}, "X-Customer: six\r\nX-Customer: seven\r\n", true},
		{"in two lines", definitions.HeaderMatch{Name: "X-Customer", Equals: "number seven"}, "X-Customer: number\r\n  seven\r\n", true},
		{"the short form", definitions.HeaderMatch{Name: "Contact", Prefix: "<sip:1001"}, "m: <sip:1001@192.0.2.10>\r\n", true},
		{"absent", definitions.HeaderMatch{Name: "X-Customer", Equals: "seven"}, "", false},
	} {
		m := compile(t, header(c.match), network("rest", "192.0.2.0/24"))
		want := "rest"
		if c.want {
			want = "h"
		}
		if in, _ := m.Find([]Hop{with(c.raw)}); in != want {
			t.Errorf("%s: %q, want %q", c.name, in, want)
		}
		if !m.NeedsHeader(addr(carrierA)) || m.NeedsHeader(addr(carrierB)) {
			t.Errorf("%s: the addresses that need a header", c.name)
		}
	}
	m := compile(t, header(definitions.HeaderMatch{Name: "X-Customer", Equals: "seven"}))
	if in, _ := m.Find([]Hop{hop(carrierA, proxy, true)}); in != "" {
		t.Errorf("without its message: %q", in)
	}
}

// Requirements: 006/FR-022
func TestTrunksOfACall(t *testing.T) {
	m := compile(t, network("a", "192.0.2.0/24"), network("b", "198.51.100.0/24"))
	for _, c := range []struct {
		name    string
		hops    []Hop
		in, out string
	}{
		{"nothing", nil, "", ""},
		{"from a to b, with own servers between", []Hop{hop(carrierA, proxy, true), hop(proxy, border, true), hop(border, carrierB, true)}, "a", "b"},
		{"only the far side was captured", []Hop{hop(proxy, border, true), hop(border, carrierB, true)}, "", "b"},
		{"to a telephone", []Hop{hop(carrierA, proxy, true), hop(proxy, phone, true)}, "a", ""},
		{"b was tried after a", []Hop{hop(phone, proxy, true), hop(proxy, carrierA, false), hop(proxy, carrierB, true)}, "", "b"},
		{"a answered, b too late", []Hop{hop(phone, proxy, true), hop(proxy, carrierA, true), hop(proxy, carrierB, false)}, "", "a"},
		{"nobody answered", []Hop{hop(phone, proxy, false), hop(proxy, carrierA, false), hop(proxy, carrierB, false)}, "", "b"},
		{"a telephone answered", []Hop{hop(proxy, carrierA, false), hop(proxy, phone, true)}, "", ""},
		{"the same one twice", []Hop{hop(carrierA, proxy, true), hop(proxy, "192.0.2.77:5060", true)}, "a", "a"},
	} {
		if in, out := m.Find(c.hops); in != c.in || out != c.out {
			t.Errorf("%s: %q and %q, want %q and %q", c.name, in, out, c.in, c.out)
		}
	}
	if in, out := Compile(&definitions.Document{}).Find([]Hop{hop(carrierA, carrierB, true)}); in != "" || out != "" {
		t.Errorf("without trunks: %q and %q", in, out)
	}
}

// many are the most trunks that a document takes, all of which overlap.
func many(t testing.TB) *Matcher {
	list := make([]definitions.Trunk, definitions.MaxTrunks)
	for i := range list {
		list[i] = network(fmt.Sprintf("t%d", i), fmt.Sprintf("192.0.%d.%d/%d", i/256, i%256, 16+i%17))
		list[i].Matches = append(list[i].Matches, definitions.Match{Network: fmt.Sprintf("2001:db8:%x::/%d", i, 33+i%90)})
	}
	return compile(t, list...)
}

// The budget is 20 µs for each call with 500 trunks (R-09).
func BenchmarkFind(b *testing.B) {
	m := many(b)
	hops := []Hop{hop(carrierA, proxy, true), hop(proxy, border, true), hop(border, carrierB, true)}
	b.ReportAllocs()
	for b.Loop() {
		m.Find(hops)
	}
}

// Requirements: 006/FR-022
func TestFindIsQuick(t *testing.T) {
	m := many(t)
	hops := []Hop{hop(carrierA, proxy, true), hop(proxy, border, true), hop(border, carrierB, true)}
	r := testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			m.Find(hops)
		}
	})
	if r.NsPerOp() > 20_000 {
		t.Errorf("%d ns for each call", r.NsPerOp())
	}
}
