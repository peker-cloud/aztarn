// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netpkt

import (
	"errors"
	"net/netip"
	"slices"
)

// Reassembler rebuilds IPv4 datagrams from fragments with bounded memory:
// at most MaxDatagrams incomplete datagrams are kept (the oldest is evicted
// when a new one arrives), and each is limited to 65535 bytes.
type Reassembler struct {
	MaxDatagrams int
	pending      map[fragKey]*fragSet
	order        []fragKey // arrival order of pending datagrams
	Evicted      int       // datagrams dropped to respect MaxDatagrams
}

type fragKey struct {
	src, dst netip.Addr
	proto    uint8
	id       uint16
}

type fragPart struct {
	off  int
	data []byte
}

type fragSet struct {
	first *Packet // fragment with offset 0, owns the headers
	parts []fragPart
	total int // known once the last fragment arrived; -1 before
	size  int
}

// ErrOverlap reports overlapping fragments; the datagram is dropped.
var ErrOverlap = errors.New("netpkt: overlapping IPv4 fragments")

// NewReassembler returns a Reassembler keeping up to maxDatagrams.
func NewReassembler(maxDatagrams int) *Reassembler {
	if maxDatagrams <= 0 {
		maxDatagrams = 64
	}
	return &Reassembler{MaxDatagrams: maxDatagrams, pending: map[fragKey]*fragSet{}}
}

// Pending returns the number of incomplete datagrams held.
func (r *Reassembler) Pending() int { return len(r.pending) }

// Add takes one decoded IPv4 fragment (copying its bytes). It returns the
// reassembled, fully decoded packet when the datagram is complete.
func (r *Reassembler) Add(p *Packet) (*Packet, error) {
	if p.IP.Version != 4 || !p.IP.Fragment {
		return p, nil
	}
	k := fragKey{p.IP.Src, p.IP.Dst, p.IP.Proto, p.IP.ID}
	s, ok := r.pending[k]
	if !ok {
		if len(r.pending) >= r.MaxDatagrams {
			oldest := r.order[0]
			r.order = r.order[1:]
			delete(r.pending, oldest)
			r.Evicted++
		}
		s = &fragSet{total: -1}
		r.pending[k] = s
		r.order = append(r.order, k)
	}
	off := int(p.IP.FragOffset) * 8
	end := off + len(p.Payload)
	if end > 0xffff-20 {
		r.drop(k)
		return nil, errors.New("netpkt: fragment beyond 64 KiB")
	}
	for _, q := range s.parts {
		if off < q.off+len(q.data) && q.off < end {
			r.drop(k)
			return nil, ErrOverlap
		}
	}
	s.parts = append(s.parts, fragPart{off: off, data: slices.Clone(p.Payload)})
	s.size += len(p.Payload)
	if off == 0 {
		c := *p
		c.Link = slices.Clone(p.Link)
		c.IP.Options = slices.Clone(p.IP.Options)
		c.VLANs = slices.Clone(p.VLANs)
		s.first = &c
	}
	if !p.IP.MoreFragments {
		if s.total >= 0 && s.total != end {
			r.drop(k)
			return nil, ErrOverlap
		}
		s.total = end
	}
	if s.first == nil || s.total < 0 || s.size != s.total {
		return nil, nil
	}
	slices.SortFunc(s.parts, func(a, b fragPart) int { return a.off - b.off })
	payload := make([]byte, 0, s.total)
	for _, q := range s.parts {
		payload = append(payload, q.data...)
	}
	r.drop(k)
	out := *s.first
	out.IP.Fragment, out.IP.MoreFragments, out.IP.FragOffset = false, false, 0
	out.Payload = nil
	if err := out.decodeTransport(payload); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *Reassembler) drop(k fragKey) {
	delete(r.pending, k)
	if i := slices.Index(r.order, k); i >= 0 {
		r.order = slices.Delete(r.order, i, i+1)
	}
}
