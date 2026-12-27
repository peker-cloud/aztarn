// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"fmt"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

func addr(s string) netip.Addr { return netip.MustParseAddr(s) }

// Requirements: 006/FR-025
func TestCoverageByPair(t *testing.T) {
	c := NewCoverage(100, metrics.New())
	phone, server, other := addr("192.0.2.10"), addr("198.51.100.1"), addr("192.0.2.11")
	now := t0.UnixNano()
	c.Seen("edge", phone, server, now)
	if got := c.Nodes(phone, server, now); len(got) != 0 {
		t.Errorf("one direction covers: %v", got)
	}
	c.Seen("core", server, phone, now) // another node saw the other direction
	if got := c.Nodes(phone, server, now); len(got) != 0 {
		t.Errorf("two nodes with a direction each cover: %v", got)
	}
	c.Seen("edge", server, phone, now+sec)
	for _, p := range [][2]netip.Addr{{phone, server}, {server, phone}} {
		if got := c.Nodes(p[0], p[1], now+sec); !slices.Equal(got, []string{"edge"}) {
			t.Errorf("%v: %v", p, got)
		}
	}
	// The phone with the server says nothing of the phone with another one.
	c.Seen("edge", other, server, now)
	c.Seen("edge", server, other, now)
	if got := c.Nodes(phone, other, now); len(got) != 0 {
		t.Errorf("a pair covers another one: %v", got)
	}
	// Both directions must be of the last 24 h.
	c.Seen("edge", phone, server, now+20*int64(time.Hour))
	if got := c.Nodes(phone, server, now+25*int64(time.Hour)); len(got) != 0 {
		t.Errorf("a direction of 25 h ago covers: %v", got)
	}
	// An address written as IPv6 is the same one.
	c.Seen("v6", netip.AddrFrom16(phone.As16()), server, now)
	c.Seen("v6", server, phone, now)
	if got := c.Nodes(phone, server, now); !slices.Contains(got, "v6") {
		t.Errorf("mapped address: %v", got)
	}
}

// Requirements: 006/FR-025
func TestCoverageLimit(t *testing.T) {
	reg := metrics.New()
	c := NewCoverage(3, reg)
	a := func(i int) netip.Addr { return addr(fmt.Sprintf("192.0.2.%d", i)) }
	both := func(i int, now int64) {
		c.Seen("edge", a(i), a(200), now)
		c.Seen("edge", a(200), a(i), now)
	}
	for i := 1; i <= 3; i++ {
		both(i, int64(i))
	}
	both(1, 4) // used again: 2 is the oldest now
	both(4, 5)
	for i, want := range map[int]int{1: 1, 2: 0, 3: 1, 4: 1} {
		if got := len(c.Nodes(a(i), a(200), 5)); got != want {
			t.Errorf("pair %d: %d nodes, want %d", i, got, want)
		}
	}
	if n := reg.Counter("collector_coverage_evicted_total").Value(); n != 1 {
		t.Errorf("%d evicted", n)
	}
	if n := reg.Gauge("collector_coverage_entries").Value(); n != 3 {
		t.Errorf("%v entries", n)
	}
	// Entries older than a day leave without counting as evicted.
	both(5, 30*int64(time.Hour))
	if n := reg.Gauge("collector_coverage_entries").Value(); n != 1 || reg.Counter("collector_coverage_evicted_total").Value() != 1 {
		t.Errorf("%v entries after a day", n)
	}
}

// What a closed call says about its nodes: pairs seen by RTP, now or before,
// pairs seen by SIP in this call, and the times when a node lost data.
//
// Requirements: 006/FR-025
func TestCoverageOfCall(t *testing.T) {
	e := newEnv(t)
	log := nodes.NewDropLog(e.reg)
	e.sh.d.Drops = log.Between
	at := func(tms int64) int64 { return t0.UnixNano() + tms*ms }
	log.Add("media", at(500), at(1500), "kernel")
	log.Add("media", at(90_000), at(91_000), "kernel") // after the call
	log.Add("far", at(500), at(1500), "kernel")        // a node that this call does not know
	// The node media saw these two talk an hour ago, and nothing of this call.
	e.sh.d.Coverage.Seen("media", alice.Addr(), bob.Addr(), at(-3_600_000))
	e.sh.d.Coverage.Seen("media", bob.Addr(), alice.Addr(), at(-3_600_000))

	e.send("edge", 0, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "f", sdp: "192.0.2.10:4000"})
	e.send("edge", 100, bob, alice, msg{status: 200, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t", sdp: "203.0.113.20:5000"})
	e.stream("tap", 2000, key("192.0.2.10:4000", "203.0.113.20:5000"), &agentv1.RtpStats{Packets: 90, FirstAtNs: at(200), LastAtNs: at(2000)})
	e.send("edge", 5000, alice, bob, msg{req: "BYE", cseq: 2, branch: "2", fromTag: "f", toTag: "t"})
	c := e.call()

	cp, err := e.copyNow(c)
	if err != nil || len(cp.Coverage) != 2 {
		t.Fatalf("a copy has %d entries, %v", len(cp.Coverage), err)
	}
	e.sh.CloseCall(c, CloseBye, e.clk.Now())
	want := []CoveredPair{
		{Node: "media", Address: alice.Addr(), Peer: bob.Addr(), Basis: CoverageRTP},
		{Node: "edge", Address: alice.Addr(), Peer: bob.Addr(), Basis: CoverageSIP},
	}
	if !slices.Equal(c.Coverage, want) || c.CoverageCut {
		t.Errorf("coverage %v, want %v", c.Coverage, want)
	}
	if len(c.Drops) != 1 || c.Drops[0] != (nodes.Drop{Node: "media", FromNS: at(500), ToNS: at(1500), Reason: "kernel"}) {
		t.Errorf("drops %v", c.Drops)
	}
}

func (e *env) copyNow(c *Call) (*Call, error) {
	r := copyRequest{callID: c.CallID, uuid: c.UUID, reply: make(chan *Call, 1)}
	e.sh.copyCall(r)
	return <-r.reply, nil
}

// More pairs than a block holds are cut, and the call says so.
//
// Requirements: 006/FR-025
func TestCoverageCut(t *testing.T) {
	e := newEnv(t)
	for i := range 80 {
		n := fmt.Sprintf("node-%02d", i)
		e.sh.d.Coverage.Seen(n, alice.Addr(), bob.Addr(), t0.UnixNano())
		e.sh.d.Coverage.Seen(n, bob.Addr(), alice.Addr(), t0.UnixNano())
	}
	e.send("edge", 0, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", fromTag: "f", sdp: "192.0.2.10:4000"})
	e.send("edge", 100, bob, alice, msg{status: 200, cseq: 1, cseqMethod: "INVITE", branch: "1", fromTag: "f", toTag: "t", sdp: "203.0.113.20:5000"})
	c := e.call()
	e.sh.CloseCall(c, CloseBye, e.clk.Now())
	if len(c.Coverage) != MaxCoverage || !c.CoverageCut {
		t.Errorf("%d entries, cut %v", len(c.Coverage), c.CoverageCut)
	}
}

func BenchmarkCoverageSeen(b *testing.B) {
	c := NewCoverage(CoverageEntries, metrics.New())
	var as [256]netip.Addr
	for i := range as {
		as[i] = netip.AddrFrom4([4]byte{192, 0, 2, byte(i)})
	}
	b.ReportAllocs()
	for i := range b.N {
		c.Seen("edge", as[i&255], as[(i>>8)&255], int64(i))
	}
}
