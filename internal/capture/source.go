// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package capture

import "context"

// Packet is one captured frame. Data points into the source's memory (a
// ring block on Linux) and is valid until the block is released.
type Packet struct {
	TS       int64  // capture time in ns since the Unix epoch, from the kernel or the file
	Data     []byte // captured bytes, possibly cut by the kernel filter
	WireLen  int    // length on the wire
	LinkType uint16 // pcap link type of Data
	Iface    int    // index of the source's interface
}

// Block is a group of packets handed over together. The pipeline walks
// it with Next and returns it with Release, after which no Data of the
// block may be used.
type Block interface {
	// Next fills p with the next packet and reports false at the end.
	Next(p *Packet) bool
	Release()
}

// Stats are the counters of a source.
type Stats struct {
	Packets     uint64
	KernelDrops uint64 // tp_drops; 0 for files
	Freezes     uint64 // tp_freeze_q_cnt; 0 for files
}

// Source delivers captured packets (spec 001 R-01). The AF_PACKET ring
// and pcapng files implement it; tier 2 sources (eBPF, AF_XDP) would plug
// in here.
type Source interface {
	// Name is the interface name, or the file name.
	Name() string
	// LinkType is the link type of the first interface.
	LinkType() uint16
	// Wait returns the next block. It returns io.EOF when a file ends, and
	// ctx.Err() when ctx is done. A ring source returns nil and no error
	// when its poll timeout passes without a retired block.
	Wait(ctx context.Context) (Block, error)
	Stats() Stats
	Close() error
}
