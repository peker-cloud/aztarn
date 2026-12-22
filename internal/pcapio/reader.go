// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//aztarn:parser

// Package pcapio reads pcap and pcapng captures and writes pcapng, in
// streaming mode with bounded memory (spec 012 R-08).
package pcapio

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"time"
)

// MaxBlockSize bounds any single pcap record or pcapng block.
const MaxBlockSize = 16 << 20

// Format is the container format of a capture.
type Format int

// Formats.
const (
	FormatPcap Format = iota + 1
	FormatPcapng
)

func (f Format) String() string {
	switch f {
	case FormatPcap:
		return "pcap"
	case FormatPcapng:
		return "pcapng"
	}
	return "unknown"
}

// Interface describes one capture interface. For pcap there is exactly one.
type Interface struct {
	LinkType uint16
	SnapLen  uint32
	Name     string
	Comments []string
	// unitsPerSec and offset convert raw timestamps; set by the reader.
	unitsPerSec uint64
	offsetSec   int64
}

// Packet is one captured frame. Data is valid until the next call to Next.
type Packet struct {
	Interface int
	Time      time.Time
	Data      []byte
	OrigLen   int // original length on the wire (≥ len(Data))
	Comments  []string
}

// ErrFormat reports a malformed capture.
var ErrFormat = errors.New("pcapio: malformed capture")

func formatErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrFormat, fmt.Sprintf(format, args...))
}

// Reader reads packets from a pcap or pcapng stream.
type Reader struct {
	r        *bufio.Reader
	format   Format
	order    binary.ByteOrder
	ifaces   []Interface
	sections []string
	buf      []byte
	pkt      Packet
	// pcap only
	nano bool
}

// NewReader detects the format and reads the file header.
func NewReader(r io.Reader) (*Reader, error) {
	rd := &Reader{r: bufio.NewReaderSize(r, 64<<10)}
	magic, err := rd.r.Peek(4)
	if err != nil {
		return nil, formatErr("short file")
	}
	switch {
	case binary.LittleEndian.Uint32(magic) == 0x0A0D0D0A:
		rd.format = FormatPcapng
		// The first block must be a section header; Next reads it.
		if err := rd.readSHB(); err != nil {
			return nil, err
		}
	default:
		if err := rd.readPcapHeader(); err != nil {
			return nil, err
		}
	}
	return rd, nil
}

// Format returns the container format.
func (r *Reader) Format() Format { return r.format }

// Interfaces returns the interfaces seen so far in the current section.
func (r *Reader) Interfaces() []Interface { return r.ifaces }

// SectionComments returns the comments of the current section header.
func (r *Reader) SectionComments() []string { return r.sections }

func (r *Reader) readFull(n int) ([]byte, error) {
	if n < 0 || n > MaxBlockSize {
		return nil, formatErr("block of %d bytes exceeds the limit", n)
	}
	if cap(r.buf) < n {
		r.buf = make([]byte, n)
	}
	b := r.buf[:n]
	if _, err := io.ReadFull(r.r, b); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, formatErr("truncated")
		}
		return nil, err
	}
	return b, nil
}

func (r *Reader) readPcapHeader() error {
	h := make([]byte, 24)
	if _, err := io.ReadFull(r.r, h); err != nil {
		return formatErr("short pcap header")
	}
	switch {
	case binary.LittleEndian.Uint32(h) == 0xa1b2c3d4:
		r.order = binary.LittleEndian
	case binary.BigEndian.Uint32(h) == 0xa1b2c3d4:
		r.order = binary.BigEndian
	case binary.LittleEndian.Uint32(h) == 0xa1b23c4d:
		r.order, r.nano = binary.LittleEndian, true
	case binary.BigEndian.Uint32(h) == 0xa1b23c4d:
		r.order, r.nano = binary.BigEndian, true
	default:
		return formatErr("unknown magic number")
	}
	r.format = FormatPcap
	units := uint64(1_000_000)
	if r.nano {
		units = 1_000_000_000
	}
	r.ifaces = []Interface{{
		LinkType:    uint16(r.order.Uint32(h[20:]) & 0xffff),
		SnapLen:     r.order.Uint32(h[16:]),
		unitsPerSec: units,
	}}
	return nil
}

// Next returns the next packet, or io.EOF at the end of the capture.
func (r *Reader) Next() (*Packet, error) {
	if r.format == FormatPcap {
		return r.nextPcap()
	}
	for {
		p, err := r.nextBlock()
		if p != nil || err != nil {
			return p, err
		}
	}
}

func (r *Reader) nextPcap() (*Packet, error) {
	h := make([]byte, 16)
	if _, err := io.ReadFull(r.r, h); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, io.EOF
		}
		return nil, formatErr("truncated record header")
	}
	incl, orig := r.order.Uint32(h[8:]), r.order.Uint32(h[12:])
	if incl > MaxBlockSize {
		return nil, formatErr("record of %d bytes exceeds the limit", incl)
	}
	data, err := r.readFull(int(incl))
	if err != nil {
		return nil, err
	}
	frac := uint64(r.order.Uint32(h[4:]))
	if r.nano {
		frac %= 1_000_000_000
	} else {
		frac = frac % 1_000_000 * 1000
	}
	r.pkt = Packet{
		Time:    time.Unix(int64(r.order.Uint32(h[0:])), int64(frac)).UTC(),
		Data:    data,
		OrigLen: max(int(orig), len(data)),
	}
	return &r.pkt, nil
}

// readSHB reads a section header block, which also fixes the byte order.
func (r *Reader) readSHB() error {
	h := make([]byte, 12)
	if _, err := io.ReadFull(r.r, h); err != nil {
		return formatErr("short section header")
	}
	switch {
	case binary.LittleEndian.Uint32(h[8:]) == 0x1A2B3C4D:
		r.order = binary.LittleEndian
	case binary.BigEndian.Uint32(h[8:]) == 0x1A2B3C4D:
		r.order = binary.BigEndian
	default:
		return formatErr("bad byte-order magic")
	}
	total := r.order.Uint32(h[4:])
	if total < 28 || total%4 != 0 || total > MaxBlockSize {
		return formatErr("bad section header length %d", total)
	}
	rest, err := r.readFull(int(total) - 12)
	if err != nil {
		return err
	}
	if r.order.Uint32(rest[len(rest)-4:]) != total {
		return formatErr("section header length mismatch")
	}
	if major := r.order.Uint16(rest[0:]); major != 1 {
		return formatErr("unsupported pcapng version %d", major)
	}
	r.ifaces = r.ifaces[:0]
	r.sections = nil
	return r.options(rest[12:len(rest)-4], func(code uint16, v []byte) {
		if code == 1 {
			r.sections = append(r.sections, string(v))
		}
	})
}

// options walks a pcapng option list.
func (r *Reader) options(b []byte, fn func(code uint16, val []byte)) error {
	for len(b) >= 4 {
		code, n := r.order.Uint16(b), int(r.order.Uint16(b[2:]))
		if code == 0 {
			return nil
		}
		padded := (n + 3) &^ 3
		if 4+padded > len(b) {
			return formatErr("option overruns its block")
		}
		fn(code, b[4:4+n])
		b = b[4+padded:]
	}
	return nil
}

// nextBlock reads one block. It returns (nil, nil) for blocks that carry
// no packet.
func (r *Reader) nextBlock() (*Packet, error) {
	head, err := r.r.Peek(8)
	if err != nil {
		if len(head) == 0 {
			return nil, io.EOF
		}
		return nil, formatErr("truncated block header")
	}
	if binary.LittleEndian.Uint32(head) == 0x0A0D0D0A {
		return nil, r.readSHB()
	}
	typ, total := r.order.Uint32(head), r.order.Uint32(head[4:])
	if total < 12 || total%4 != 0 || total > MaxBlockSize {
		return nil, formatErr("bad block length %d", total)
	}
	blk, err := r.readFull(int(total))
	if err != nil {
		return nil, err
	}
	if r.order.Uint32(blk[total-4:]) != total {
		return nil, formatErr("block length mismatch")
	}
	body := blk[8 : total-4]
	switch typ {
	case 1:
		return nil, r.readIDB(body)
	case 6:
		return r.readEPB(body)
	case 3:
		return r.readSPB(body)
	case 2:
		return r.readOPB(body)
	default:
		return nil, nil // name resolution, statistics, custom: not needed
	}
}

func (r *Reader) readIDB(b []byte) error {
	if len(b) < 8 {
		return formatErr("short interface block")
	}
	if len(r.ifaces) >= 65536 {
		return formatErr("too many interfaces")
	}
	ifc := Interface{LinkType: r.order.Uint16(b), SnapLen: r.order.Uint32(b[4:]), unitsPerSec: 1_000_000}
	err := r.options(b[8:], func(code uint16, v []byte) {
		switch code {
		case 1:
			ifc.Comments = append(ifc.Comments, string(v))
		case 2:
			ifc.Name = string(v)
		case 9:
			if len(v) == 1 {
				ifc.unitsPerSec = tsUnits(v[0])
			}
		case 14:
			if len(v) == 8 {
				ifc.offsetSec = int64(r.order.Uint64(v))
			}
		}
	})
	if err != nil {
		return err
	}
	if ifc.unitsPerSec == 0 {
		return formatErr("unsupported timestamp resolution")
	}
	r.ifaces = append(r.ifaces, ifc)
	return nil
}

// tsUnits converts if_tsresol to timestamp units per second, or 0 when the
// resolution does not fit in 64 bits.
func tsUnits(v byte) uint64 {
	n := uint64(v & 0x7f)
	if v&0x80 != 0 {
		if n > 63 {
			return 0
		}
		return 1 << n
	}
	u := uint64(1)
	for range n {
		hi, lo := bits.Mul64(u, 10)
		if hi != 0 {
			return 0
		}
		u = lo
	}
	return u
}

func (r *Reader) stamp(ifc *Interface, ts uint64) time.Time {
	sec := ts / ifc.unitsPerSec
	rem := ts % ifc.unitsPerSec
	hi, lo := bits.Mul64(rem, 1_000_000_000)
	ns, _ := bits.Div64(hi, lo, ifc.unitsPerSec)
	if sec > 1<<62 {
		sec = 1 << 62
	}
	return time.Unix(int64(sec)+ifc.offsetSec, int64(ns)).UTC()
}

func (r *Reader) iface(id uint32) (*Interface, error) {
	if int(id) >= len(r.ifaces) || id > 65535 {
		return nil, formatErr("packet for undeclared interface %d", id)
	}
	return &r.ifaces[id], nil
}

func (r *Reader) readEPB(b []byte) (*Packet, error) {
	if len(b) < 20 {
		return nil, formatErr("short enhanced packet block")
	}
	id := r.order.Uint32(b)
	ifc, err := r.iface(id)
	if err != nil {
		return nil, err
	}
	capLen, orig := r.order.Uint32(b[12:]), r.order.Uint32(b[16:])
	padded := (uint64(capLen) + 3) &^ 3
	if 20+padded > uint64(len(b)) {
		return nil, formatErr("packet overruns its block")
	}
	ts := uint64(r.order.Uint32(b[4:]))<<32 | uint64(r.order.Uint32(b[8:]))
	r.pkt = Packet{
		Interface: int(id),
		Time:      r.stamp(ifc, ts),
		Data:      b[20 : 20+capLen],
		OrigLen:   max(int(orig), int(capLen)),
	}
	err = r.options(b[20+padded:], func(code uint16, v []byte) {
		if code == 1 {
			r.pkt.Comments = append(r.pkt.Comments, string(v))
		}
	})
	if err != nil {
		return nil, err
	}
	return &r.pkt, nil
}

func (r *Reader) readSPB(b []byte) (*Packet, error) {
	if len(b) < 4 {
		return nil, formatErr("short simple packet block")
	}
	ifc, err := r.iface(0)
	if err != nil {
		return nil, err
	}
	orig := int(r.order.Uint32(b))
	n := min(orig, len(b)-4)
	if ifc.SnapLen > 0 {
		n = min(n, int(ifc.SnapLen))
	}
	r.pkt = Packet{Data: b[4 : 4+n], OrigLen: max(orig, n)}
	return &r.pkt, nil
}

// readOPB reads the obsolete packet block that old tools still write.
func (r *Reader) readOPB(b []byte) (*Packet, error) {
	if len(b) < 20 {
		return nil, formatErr("short packet block")
	}
	id := uint32(r.order.Uint16(b))
	ifc, err := r.iface(id)
	if err != nil {
		return nil, err
	}
	capLen, orig := r.order.Uint32(b[12:]), r.order.Uint32(b[16:])
	if 20+uint64(capLen) > uint64(len(b)) {
		return nil, formatErr("packet overruns its block")
	}
	ts := uint64(r.order.Uint32(b[4:]))<<32 | uint64(r.order.Uint32(b[8:]))
	r.pkt = Packet{Interface: int(id), Time: r.stamp(ifc, ts), Data: b[20 : 20+capLen], OrigLen: max(int(orig), int(capLen))}
	return &r.pkt, nil
}
