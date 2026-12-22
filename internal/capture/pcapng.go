// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package capture

import (
	"context"
	"io"

	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// FileSource reads a pcap or pcapng stream. Each block holds one packet,
// because the reader reuses its buffer for the next packet. The golden
// stages and tests run the pipeline over it, without a kernel.
type FileSource struct {
	name   string
	r      *pcapio.Reader
	closer io.Closer
	stats  Stats
	blk    fileBlock
}

type fileBlock struct {
	pkt  Packet
	done bool
}

func (b *fileBlock) Next(p *Packet) bool {
	if b.done {
		return false
	}
	*p, b.done = b.pkt, true
	return true
}

func (b *fileBlock) Release() { b.pkt.Data = nil }

// NewFileSource reads from r. When r is an io.Closer, Close closes it.
func NewFileSource(name string, r io.Reader) (*FileSource, error) {
	pr, err := pcapio.NewReader(r)
	if err != nil {
		return nil, err
	}
	s := &FileSource{name: name, r: pr}
	if c, ok := r.(io.Closer); ok {
		s.closer = c
	}
	return s, nil
}

// Name returns the file name.
func (s *FileSource) Name() string { return s.name }

// LinkType returns the link type of the first interface, or 0 before the
// first packet of a pcapng without interfaces.
func (s *FileSource) LinkType() uint16 {
	if ifs := s.r.Interfaces(); len(ifs) > 0 {
		return ifs[0].LinkType
	}
	return 0
}

// Wait returns a block with the next packet.
func (s *FileSource) Wait(ctx context.Context) (Block, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := s.r.Next()
	if err != nil {
		return nil, err
	}
	ifs := s.r.Interfaces()
	s.blk = fileBlock{pkt: Packet{
		TS: p.Time.UnixNano(), Data: p.Data, WireLen: max(p.OrigLen, len(p.Data)),
		LinkType: ifs[p.Interface].LinkType, Iface: p.Interface,
	}}
	s.stats.Packets++
	return &s.blk, nil
}

// Stats returns the packets read so far.
func (s *FileSource) Stats() Stats { return s.stats }

// Close closes the underlying reader when it is closable.
func (s *FileSource) Close() error {
	if s.closer != nil {
		return s.closer.Close()
	}
	return nil
}
