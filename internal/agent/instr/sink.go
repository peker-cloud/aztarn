// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package instr

import (
	"net/netip"
	"sync"
)

// CaptureSink receives the packets of on-demand captures. 001 delivers
// the in-memory sink used in tests; the quota-limited disk writer,
// rotation and retrieval belong to 010 (R-14).
type CaptureSink interface {
	// Write stores one packet; raw is only valid during the call.
	Write(id string, ts int64, src, dst netip.AddrPort, raw []byte)
	// Close ends the capture with a reason (instr.End*).
	Close(id, reason string)
}

// Packet is one stored packet.
type Packet struct {
	TS       int64
	Src, Dst netip.AddrPort
	Raw      []byte
}

// MemorySink keeps captures in memory.
type MemorySink struct {
	mu      sync.Mutex
	packets map[string][]Packet
	closed  map[string]string
}

// NewMemorySink returns an empty sink.
func NewMemorySink() *MemorySink {
	return &MemorySink{packets: map[string][]Packet{}, closed: map[string]string{}}
}

// Write implements CaptureSink.
func (s *MemorySink) Write(id string, ts int64, src, dst netip.AddrPort, raw []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.packets[id] = append(s.packets[id], Packet{TS: ts, Src: src, Dst: dst, Raw: append([]byte(nil), raw...)})
}

// Close implements CaptureSink.
func (s *MemorySink) Close(id, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed[id] = reason
}

// Packets returns the packets of a capture.
func (s *MemorySink) Packets(id string) []Packet {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.packets[id]
}

// Closed returns the end reason of a capture and whether it ended.
func (s *MemorySink) Closed(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.closed[id]
	return r, ok
}
