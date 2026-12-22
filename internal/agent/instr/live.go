// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package instr

import (
	"net/netip"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// MaxChunk is the largest MediaChunk payload (agent-protocol.md).
const MaxChunk = 64 << 10

// MediaQueue carries MediaChunks to the session outside the batch queue,
// with its own byte bound (instructions.live.buffer_bytes, 1 MiB). Push
// reports false when the chunk was dropped because the buffer is full.
type MediaQueue interface {
	Push(f *agentv1.Frame, size int) bool
}

// chunker accumulates the packets of one live forward.
type chunker struct {
	packets []*agentv1.MediaPacket
	size    int
	dropped uint64 // chunks dropped on a full buffer
}

func endpoint(ap netip.AddrPort) *agentv1.Endpoint {
	a := ap.Addr().Unmap()
	return &agentv1.Endpoint{Ip: a.AsSlice(), Port: uint32(ap.Port())}
}

// add appends a packet and reports whether the chunk is full.
func (c *chunker) add(ts int64, src, dst netip.AddrPort, raw []byte) bool {
	c.packets = append(c.packets, &agentv1.MediaPacket{
		TsNs: ts, Src: endpoint(src), Dst: endpoint(dst), Raw: append([]byte(nil), raw...),
	})
	c.size += len(raw) + 32 // timestamps, endpoints and framing
	return c.size >= MaxChunk-1500
}

// flushLive sends the pending chunk of a live forward.
func (m *Manager) flushLive(in *Instruction) {
	c := in.live
	if len(c.packets) == 0 {
		return
	}
	f := &agentv1.Frame{Msg: &agentv1.Frame_MediaChunk{MediaChunk: &agentv1.MediaChunk{
		InstructionId: in.ID, Packets: c.packets,
	}}}
	if m.deps.Media == nil || !m.deps.Media.Push(f, c.size) {
		c.dropped++
	}
	c.packets, c.size = nil, 0
}

// DroppedChunks returns the chunks of a live forward dropped on a full
// buffer.
func (in *Instruction) DroppedChunks() uint64 {
	if in.live == nil {
		return 0
	}
	return in.live.dropped
}
