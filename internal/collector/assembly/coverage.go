// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
)

// Bounds of the coverage (spec 006 data-model.md, Bounds).
const (
	CoverageEntries = 65536          // pairs of all nodes
	CoverageFor     = 24 * time.Hour // how long a pair stays covered
	MaxCoverage     = 64             // entries of a call
	MaxNodeDrops    = 64             // intervals of a call

	maxMediaAddrs = 16 // addresses of a call whose pairs are looked up
	coverageEvery = int64(10 * time.Minute)
)

// Bases of a covered pair.
const (
	CoverageRTP = "rtp" // RTP counted in both directions, in this call or in the last 24 h
	CoverageSIP = "sip" // SIP to and from one of the addresses, in this call
)

// CoveredPair says that a node sees both directions between two addresses.
type CoveredPair struct {
	Node          string
	Address, Peer netip.Addr
	Basis         string
}

type addrPair struct{ a, b netip.Addr }

// pairOf orders two addresses; reversed tells that they changed places.
func pairOf(a, b netip.Addr) (p addrPair, reversed bool) {
	a, b = a.Unmap(), b.Unmap()
	if b.Less(a) {
		return addrPair{b, a}, true
	}
	return addrPair{a, b}, false
}

// covered is one pair on one node, in the list of its pair and in the list
// of all by last use.
type covered struct {
	pair         addrPair
	node         string
	seen         [2]int64 // last RTP from a to b and from b to a; 0: never
	used         int64
	sibling      *covered // same pair, next node
	newer, older *covered
}

// Coverage remembers between which addresses each node counted RTP, and in
// which directions (R-04). The shards share it. A restart empties it.
type Coverage struct {
	mu             sync.Mutex
	limit, n       int
	pairs          map[addrPair]*covered
	newest, oldest *covered
	entries        *metrics.Gauge
	evicted        *metrics.Counter
}

// NewCoverage returns a table of at most limit pairs.
func NewCoverage(limit int, reg *metrics.Registry) *Coverage {
	return &Coverage{limit: limit, pairs: map[addrPair]*covered{}, entries: reg.Gauge("collector_coverage_entries"), evicted: reg.Counter("collector_coverage_evicted_total")}
}

// Seen records that node counted RTP from src to dst at now.
func (c *Coverage) Seen(node string, src, dst netip.Addr, now int64) {
	p, reversed := pairOf(src, dst)
	dir := 0
	if reversed {
		dir = 1
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.pairs[p]
	for e != nil && e.node != node {
		e = e.sibling
	}
	if e == nil {
		for c.oldest != nil && now-c.oldest.used > int64(CoverageFor) {
			c.remove(c.oldest)
		}
		if c.n >= c.limit {
			c.remove(c.oldest)
			c.evicted.Inc()
		}
		e = &covered{pair: p, node: node, sibling: c.pairs[p]}
		c.pairs[p] = e
		c.n++
		c.entries.Set(float64(c.n))
	} else {
		c.unlink(e)
	}
	e.seen[dir], e.used = now, now
	e.older = c.newest
	if c.newest != nil {
		c.newest.newer = e
	} else {
		c.oldest = e
	}
	c.newest = e
}

func (c *Coverage) unlink(e *covered) {
	if e.newer != nil {
		e.newer.older = e.older
	} else {
		c.newest = e.older
	}
	if e.older != nil {
		e.older.newer = e.newer
	} else {
		c.oldest = e.newer
	}
	e.newer, e.older = nil, nil
}

func (c *Coverage) remove(e *covered) {
	c.unlink(e)
	if head := c.pairs[e.pair]; head != e {
		for head.sibling != e {
			head = head.sibling
		}
		head.sibling = e.sibling
	} else if e.sibling != nil {
		c.pairs[e.pair] = e.sibling
	} else {
		delete(c.pairs, e.pair)
	}
	c.n--
	c.entries.Set(float64(c.n))
}

// Nodes returns the nodes that counted RTP in both directions between two
// addresses in the last 24 h, by name.
func (c *Coverage) Nodes(a, b netip.Addr, now int64) []string {
	p, _ := pairOf(a, b)
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for e := c.pairs[p]; e != nil; e = e.sibling {
		if first := min(e.seen[0], e.seen[1]); first != 0 && now-first <= int64(CoverageFor) {
			out = append(out, e.node)
		}
	}
	slices.Sort(out)
	return out
}

// noteAddr remembers an address where the media of the call was announced or
// seen.
func (c *Call) noteAddr(a netip.Addr) {
	a = a.Unmap()
	if !a.IsValid() || a.IsUnspecified() || slices.Contains(c.mediaAddrs, a) {
		return
	}
	if len(c.mediaAddrs) >= maxMediaAddrs {
		c.CoverageCut = true
		return
	}
	c.mediaAddrs = append(c.mediaAddrs, a)
}

// observed fills what the nodes of a call could have seen: the covered pairs
// between its media addresses, and when a node lost data.
func (s *Shard) observed(c *Call, now time.Time) {
	s.dropped(c, s.covered(c, now), max(c.LastNS, c.newestNS))
}

// covered fills the covered pairs of a call and returns the nodes of the call
// and of those.
func (s *Shard) covered(c *Call, now time.Time) []string {
	c.Coverage = nil
	names := slices.Clone(c.Nodes)
	add := func(p CoveredPair) {
		if len(c.Coverage) >= MaxCoverage {
			c.CoverageCut = true
			return
		}
		c.Coverage = append(c.Coverage, p)
	}
	eachPair := func(fn func(a, b netip.Addr)) {
		for i, a := range c.mediaAddrs {
			for _, b := range c.mediaAddrs[i+1:] {
				fn(a, b)
			}
		}
	}
	eachPair(func(a, b netip.Addr) {
		for _, n := range s.d.Coverage.Nodes(a, b, now.UnixNano()) {
			add(CoveredPair{Node: n, Address: a, Peer: b, Basis: CoverageRTP})
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	})
	byRTP := c.Coverage
	for _, n := range c.Nodes {
		from, to := c.signaling(n)
		eachPair(func(a, b netip.Addr) {
			both := func(x netip.Addr) bool { return slices.Contains(from, x) && slices.Contains(to, x) }
			if (both(a) || both(b)) && !slices.Contains(byRTP, CoveredPair{Node: n, Address: a, Peer: b, Basis: CoverageRTP}) {
				add(CoveredPair{Node: n, Address: a, Peer: b, Basis: CoverageSIP})
			}
		})
	}
	return names
}

// dropped fills when these nodes lost data until a moment.
func (s *Shard) dropped(c *Call, names []string, end int64) {
	c.Drops = nil
	if s.d.Drops == nil {
		return
	}
	for _, n := range names {
		c.Drops = append(c.Drops, s.d.Drops(n, c.FirstNS, end)...)
	}
	c.Drops = nodes.JoinDrops(c.Drops, MaxNodeDrops)
	if len(c.Drops) > MaxNodeDrops { // more nodes than intervals fit
		c.Drops, c.CoverageCut = c.Drops[:MaxNodeDrops], true
	}
}

// signaling returns the media addresses of the call that sent SIP on a node,
// and those that received it.
func (c *Call) signaling(node string) (from, to []netip.Addr) {
	note := func(list []netip.Addr, a netip.Addr) []netip.Addr {
		if a = a.Unmap(); slices.Contains(c.mediaAddrs, a) && !slices.Contains(list, a) {
			list = append(list, a)
		}
		return list
	}
	for _, h := range c.Hops {
		for i := range h.Observations {
			if o := &h.Observations[i]; o.Node == node {
				from, to = note(from, o.Src.Addr()), note(to, o.Dst.Addr())
			}
		}
	}
	return from, to
}
