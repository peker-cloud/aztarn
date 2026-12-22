// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pcapio

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
)

var le = binary.LittleEndian

// WriterOptions configures the section header of a written capture.
type WriterOptions struct {
	Comments []string // section header comments
}

// Writer writes a pcapng stream: one section, interfaces declared with
// AddInterface, packets as enhanced packet blocks with nanosecond
// timestamps. Writes are buffered; call Flush before closing the
// destination.
type Writer struct {
	w      *bufio.Writer
	ifaces int
	buf    []byte
}

// NewWriter writes the section header and returns a Writer.
func NewWriter(w io.Writer, opts WriterOptions) (*Writer, error) {
	wr := &Writer{w: bufio.NewWriterSize(w, 64<<10)}
	body := le.AppendUint32(nil, 0x1A2B3C4D)
	body = le.AppendUint16(body, 1)
	body = le.AppendUint16(body, 0)
	body = le.AppendUint64(body, ^uint64(0)) // section length unknown
	var opts2 []byte
	for _, c := range opts.Comments {
		opts2 = wr.opt(opts2, 1, []byte(c))
	}
	body = append(body, wr.endOpts(opts2)...)
	return wr, wr.block(0x0A0D0D0A, body)
}

func (w *Writer) opt(b []byte, code uint16, v []byte) []byte {
	if len(v) > 0xffff {
		v = v[:0xffff]
	}
	b = le.AppendUint16(b, code)
	b = le.AppendUint16(b, uint16(len(v)))
	b = append(b, v...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func (w *Writer) endOpts(b []byte) []byte {
	if len(b) == 0 {
		return b
	}
	return le.AppendUint32(b, 0)
}

func (w *Writer) block(typ uint32, body []byte) error {
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	n := uint32(12 + len(body))
	if n > MaxBlockSize {
		return fmt.Errorf("pcapio: block of %d bytes exceeds the limit", n)
	}
	var h [8]byte
	le.PutUint32(h[0:], typ)
	le.PutUint32(h[4:], n)
	if _, err := w.w.Write(h[:]); err != nil {
		return err
	}
	if _, err := w.w.Write(body); err != nil {
		return err
	}
	_, err := w.w.Write(h[4:8])
	return err
}

// AddInterface declares an interface and returns its index for packets.
func (w *Writer) AddInterface(i Interface) (int, error) {
	snap := i.SnapLen
	if snap == 0 {
		snap = 262144
	}
	body := le.AppendUint16(nil, i.LinkType)
	body = le.AppendUint16(body, 0)
	body = le.AppendUint32(body, snap)
	var o []byte
	for _, c := range i.Comments {
		o = w.opt(o, 1, []byte(c))
	}
	if i.Name != "" {
		o = w.opt(o, 2, []byte(i.Name))
	}
	o = w.opt(o, 9, []byte{9}) // nanoseconds
	body = append(body, w.endOpts(o)...)
	if err := w.block(1, body); err != nil {
		return 0, err
	}
	w.ifaces++
	return w.ifaces - 1, nil
}

// WritePacket writes p as an enhanced packet block.
func (w *Writer) WritePacket(p *Packet) error {
	if p.Interface < 0 || p.Interface >= w.ifaces {
		return fmt.Errorf("pcapio: packet for undeclared interface %d", p.Interface)
	}
	ts := uint64(p.Time.UnixNano())
	orig := max(p.OrigLen, len(p.Data))
	body := w.buf[:0]
	body = le.AppendUint32(body, uint32(p.Interface))
	body = le.AppendUint32(body, uint32(ts>>32))
	body = le.AppendUint32(body, uint32(ts))
	body = le.AppendUint32(body, uint32(len(p.Data)))
	body = le.AppendUint32(body, uint32(orig))
	body = append(body, p.Data...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	var o []byte
	for _, c := range p.Comments {
		o = w.opt(o, 1, []byte(c))
	}
	body = append(body, w.endOpts(o)...)
	w.buf = body
	return w.block(6, body)
}

// Flush writes buffered data to the destination.
func (w *Writer) Flush() error { return w.w.Flush() }
