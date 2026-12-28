// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"net/netip"
	"slices"
	"time"
)

const (
	// hashLife is how long a fingerprint waits for an equal one: both sides
	// of a match are of the same moment (R-04).
	hashLife = 10 * time.Second
	// maxSame bounds the fingerprints that are kept for one payload.
	maxSame = 64
	// Approximate sizes in bytes.
	printSize = 200
	hashSize  = 64
)

// print is a fingerprint in the index.
type print struct {
	Print
	of    *member
	at    int64 // when it arrived
	pairs []*pair
	gone  bool
}

// pair are two streams with equal audio through one host.
type pair struct {
	in, out    *print // the audio enters the host in one, and leaves it in the other
	host       string
	equal      int
	compared   int
	delay      *int64 // milliseconds
	inProgress bool
}

func (p *pair) percent() int { return min(p.equal*100/p.compared, 99) }

func (p *pair) other(x *print) *print {
	if p.in == x {
		return p.out
	}
	return p.in
}

// prints is the index of the payloads of the last seconds.
type prints struct {
	byHash map[uint64][]*print
	queue  []*print // by arrival
	bytes  int64
}

func (s *prints) add(p *print) {
	for _, h := range p.Hashes {
		if l := s.byHash[h]; len(l) < maxSame && !slices.Contains(l, p) {
			s.byHash[h] = append(l, p)
		}
	}
	s.queue = append(s.queue, p)
	p.of.prints = append(p.of.prints, p)
	s.bytes += p.size()
}

func (p *print) size() int64 { return int64(printSize + hashSize*len(p.Hashes)) }

// drop takes a fingerprint out; its place in the queue is left for first.
func (s *prints) drop(p *print) {
	if p.gone {
		return
	}
	p.gone = true
	for _, h := range p.Hashes {
		l := slices.DeleteFunc(s.byHash[h], func(o *print) bool { return o == p })
		if len(l) == 0 {
			delete(s.byHash, h)
		} else {
			s.byHash[h] = l
		}
	}
	for _, k := range p.pairs {
		o := k.other(p)
		o.pairs = slices.DeleteFunc(o.pairs, func(x *pair) bool { return x == k })
	}
	p.pairs = nil
	p.of.prints = slices.DeleteFunc(p.of.prints, func(o *print) bool { return o == p })
	s.bytes -= p.size()
}

// first drops the oldest one, and tells whether there was any.
func (s *prints) first() bool {
	if len(s.queue) == 0 {
		return false
	}
	s.drop(s.queue[0])
	s.queue[0] = nil
	s.queue = s.queue[1:]
	return true
}

func (s *prints) expire(now time.Time) {
	for len(s.queue) > 0 && (s.queue[0].gone || s.queue[0].at <= now.Add(-hashLife).UnixNano()) {
		s.first()
	}
}

// candidates are the fingerprints that share at least so many payloads.
func (s *prints) candidates(p *print, atLeast int) (out []*print) {
	n := map[*print]int{}
	for i, h := range p.Hashes {
		if slices.Contains(p.Hashes[:i], h) {
			continue
		}
		for _, o := range s.byHash[h] {
			if n[o]++; n[o] == atLeast {
				out = append(out, o)
			}
		}
	}
	return out
}

// hosts knows which addresses belong to one host.
type hosts struct {
	names   map[netip.Addr]string               // those that an administrator defined
	defined map[string][]netip.Addr             // by name
	nodes   map[string][]netip.Addr             // the addresses of each node
	of      map[netip.Addr][]string             // the nodes with an address
	legs    map[netip.Addr]map[*member]struct{} // with media there
}

func newHosts() hosts {
	return hosts{nodes: map[string][]netip.Addr{}, of: map[netip.Addr][]string{}, legs: map[netip.Addr]map[*member]struct{}{}}
}

func (h *hosts) define(list []Host) {
	h.names, h.defined = map[netip.Addr]string{}, map[string][]netip.Addr{}
	for _, x := range list {
		for _, a := range x.Addresses {
			h.names[a] = x.Name
		}
		h.defined[x.Name] = x.Addresses
	}
}

func (h *hosts) setNode(node string, addresses []netip.Addr) {
	for _, a := range h.nodes[node] {
		if l := slices.DeleteFunc(h.of[a], func(n string) bool { return n == node }); len(l) == 0 {
			delete(h.of, a)
		} else {
			h.of[a] = l
		}
	}
	if len(addresses) == 0 {
		delete(h.nodes, node)
		return
	}
	h.nodes[node] = addresses
	for _, a := range addresses {
		h.of[a] = append(h.of[a], node)
	}
}

// one tells whether two addresses belong to one host, and how it is called.
func (h *hosts) one(a, b netip.Addr) (string, bool) {
	name, ok := h.names[a]
	if ok && h.names[b] == name {
		return name, true
	}
	if a == b {
		return a.String(), true
	}
	for _, n := range h.of[a] {
		if slices.Contains(h.of[b], n) {
			return n, true
		}
	}
	return "", false
}

// same tells only whether two addresses belong to one host.
func (h *hosts) same(a, b netip.Addr) bool {
	if a == b {
		return true
	}
	if len(h.names) == 0 && len(h.of) == 0 {
		return false
	}
	_, ok := h.one(a, b)
	return ok
}

// all returns every address of the host of one.
func (h *hosts) all(a netip.Addr) []netip.Addr {
	out := []netip.Addr{a}
	add := func(l []netip.Addr) {
		for _, x := range l {
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	if name, ok := h.names[a]; ok {
		add(h.defined[name])
	}
	for _, n := range h.of[a] {
		add(h.nodes[n])
	}
	return out
}

// place keeps where a leg has media.
func (h *hosts) place(x *member) {
	for _, f := range x.Flows {
		for _, a := range []netip.Addr{f.Src.Addr(), f.Dst.Addr()} {
			l := h.legs[a]
			if l == nil {
				l = map[*member]struct{}{}
				h.legs[a] = l
			}
			l[x] = struct{}{}
		}
	}
}

func (h *hosts) remove(x *member) {
	for _, f := range x.Flows {
		for _, a := range []netip.Addr{f.Src.Addr(), f.Dst.Addr()} {
			if l := h.legs[a]; l != nil {
				if delete(l, x); len(l) == 0 {
					delete(h.legs, a)
				}
			}
		}
	}
}
