// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"net/netip"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

const slabChunk = 256

// slab hands out zeroed values that stay valid until reset. Chunks are
// kept across batch windows, so steady state allocates nothing (FR-014).
type slab[T any] struct {
	chunks [][]T
	n      int
}

func (s *slab[T]) get() *T {
	c, i := s.n/slabChunk, s.n%slabChunk
	if c == len(s.chunks) {
		s.chunks = append(s.chunks, make([]T, slabChunk))
	}
	s.n++
	p := &s.chunks[c][i]
	var zero T
	*p = zero
	return p
}

func (s *slab[T]) reset() { s.n = 0 }

// ptrs hands out slices of pointers backed by one buffer.
type ptrs[T any] struct{ buf []*T }

func (p *ptrs[T]) take(n int) []*T {
	if cap(p.buf)-len(p.buf) < n {
		p.buf = make([]*T, 0, max(2*cap(p.buf), n, 64))
	}
	start := len(p.buf)
	p.buf = p.buf[:start+n]
	clear(p.buf[start:])
	return p.buf[start : start : start+n]
}

func (p *ptrs[T]) reset() { p.buf = p.buf[:0] }

// rtcpSlabs pools the messages of RTCP reports for one batch window.
type rtcpSlabs struct {
	reports   slab[agentv1.RtcpReport]
	endpoints slab[agentv1.Endpoint]
	keys      slab[agentv1.FlowKey]
	packets   slab[agentv1.RtcpPacket]
	blocks    slab[agentv1.RtcpReportBlock]
	senders   slab[agentv1.RtcpSenderInfo]
	voip      slab[agentv1.RtcpVoipMetrics]
	pktPtrs   ptrs[agentv1.RtcpPacket]
	blkPtrs   ptrs[agentv1.RtcpReportBlock]
	voipPtrs  ptrs[agentv1.RtcpVoipMetrics]
	u32       []uint32
	strs      slab[string]
}

func (r *rtcpSlabs) reset() {
	r.reports.reset()
	r.endpoints.reset()
	r.keys.reset()
	r.packets.reset()
	r.blocks.reset()
	r.senders.reset()
	r.voip.reset()
	r.strs.reset()
	r.pktPtrs.reset()
	r.blkPtrs.reset()
	r.voipPtrs.reset()
	r.u32 = r.u32[:0]
}

// endpoint converts without allocating: the address bytes go to the arena.
func (p *Pipeline) endpoint(ap netip.AddrPort) *agentv1.Endpoint {
	e := p.rtcpPool.endpoints.get()
	a := ap.Addr().Unmap()
	if a.Is4() {
		b := a.As4()
		e.Ip = p.builder.Copy(b[:])
	} else {
		b := a.As16()
		e.Ip = p.builder.Copy(b[:])
	}
	e.Port = uint32(ap.Port())
	return e
}

func (p *Pipeline) flowKey(src, dst netip.AddrPort) *agentv1.FlowKey {
	k := p.rtcpPool.keys.get()
	k.Src, k.Dst = p.endpoint(src), p.endpoint(dst)
	return k
}

// u32s returns a slice of n uint32 valid for this window.
func (p *Pipeline) u32s(src []uint32) []uint32 {
	r := &p.rtcpPool
	if cap(r.u32)-len(r.u32) < len(src) {
		r.u32 = make([]uint32, 0, max(2*cap(r.u32), len(src), 64))
	}
	start := len(r.u32)
	r.u32 = append(r.u32, src...)
	return r.u32[start:len(r.u32):len(r.u32)]
}
