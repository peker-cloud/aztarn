// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"bytes"
	"net/netip"
	"time"
)

// Defaults (research.md R-07).
const (
	DefaultMaxStreams = 1024
	DefaultMaxBuffer  = 64 << 10
	MaxHeld           = 8
	IdleTimeout       = 5 * time.Minute
	keepCap           = 4 << 10 // buffer capacity kept between messages
)

// TCP flags used by the reassembler.
const (
	FlagFIN = 0x01
	FlagSYN = 0x02
	FlagRST = 0x04
)

// Key identifies one direction of a TCP connection.
type Key struct{ Src, Dst netip.AddrPort }

// Mode is what a stream carries.
type Mode uint8

// Modes.
const (
	ModeSIP Mode = iota
	ModeWebSocketUpgrade
	ModeWebSocket
)

// Counters are the reassembler's drop and event counters.
type Counters struct {
	Resync         uint64 // tcp_resync_total
	TLSRecords     uint64 // sip_parse_errors{reason="tls_record"}
	BufferOverflow uint64 // drops{reason="tcp_buffer"}
	HeldOverflow   uint64 // gaps that could not be filled
	StreamsEvicted uint64 // drops{reason="table_full", kind="tcp_stream"}
	Oversized      uint64 // messages larger than the buffer
	BadFrames      uint64 // WebSocket framing errors
	IdleExpired    uint64
}

type held struct {
	seq  uint32
	data []byte
}

type tcpStream struct {
	key     Key
	nextSeq uint32
	synced  bool // the buffer starts at a message boundary
	buf     []byte
	held    [MaxHeld]held
	nheld   int
	mode    Mode
	lastAt  int64
	tls     bool
	lost    bool   // bytes were dropped since the last message boundary
	wsMsg   []byte // fragmented WebSocket message being assembled
}

// Table reassembles TCP streams. It is owned by the pipeline goroutine.
type Table struct {
	MaxStreams int
	MaxBuffer  int
	Counters

	streams map[Key]*tcpStream
	free    []*tcpStream
}

// NewTable returns a table with the given bounds (0 means the default).
func NewTable(maxStreams, maxBuffer int) *Table {
	if maxStreams <= 0 {
		maxStreams = DefaultMaxStreams
	}
	if maxBuffer <= 0 {
		maxBuffer = DefaultMaxBuffer
	}
	return &Table{MaxStreams: maxStreams, MaxBuffer: maxBuffer, streams: map[Key]*tcpStream{}}
}

// Len returns the number of streams followed.
func (t *Table) Len() int { return len(t.streams) }

// Segment is one TCP segment.
type Segment struct {
	At        int64 // ns
	Key       Key
	Seq       uint32
	Flags     uint8
	Payload   []byte
	WebSocket bool // the port is in capture.sip.ws_ports
}

// Add processes a segment and calls emit for every complete SIP message.
// The bytes passed to emit are valid only during the call.
func (t *Table) Add(seg *Segment, emit func([]byte)) {
	s := t.streams[seg.Key]
	if s == nil {
		if len(seg.Payload) == 0 && seg.Flags&FlagSYN == 0 {
			return
		}
		s = t.open(seg)
	}
	s.lastAt = seg.At
	if seg.Flags&FlagSYN != 0 {
		s.nextSeq, s.synced = seg.Seq+1, true
		s.buf, s.nheld = s.buf[:0], 0
	}
	if len(seg.Payload) > 0 && !s.tls {
		t.data(s, seg.Seq, seg.Payload, emit)
	}
	if seg.Flags&(FlagFIN|FlagRST) != 0 {
		t.close(s)
	}
}

func (t *Table) open(seg *Segment) *tcpStream {
	if len(t.streams) >= t.MaxStreams {
		// Evict the stream idle the longest.
		var old *tcpStream
		for _, x := range t.streams {
			if old == nil || x.lastAt < old.lastAt {
				old = x
			}
		}
		t.close(old)
		t.StreamsEvicted++
	}
	var s *tcpStream
	if n := len(t.free); n > 0 {
		s, t.free = t.free[n-1], t.free[:n-1]
	} else {
		s = &tcpStream{}
	}
	*s = tcpStream{key: seg.Key, nextSeq: seg.Seq, buf: s.buf[:0]}
	if seg.WebSocket {
		s.mode = ModeWebSocketUpgrade
	}
	t.streams[seg.Key] = s
	return s
}

func (t *Table) close(s *tcpStream) {
	delete(t.streams, s.key)
	if cap(s.buf) > keepCap {
		s.buf = nil
	}
	s.wsMsg = nil
	for i := range s.nheld {
		s.held[i].data = nil
	}
	t.free = append(t.free, s)
}

// Expire closes streams idle for longer than IdleTimeout.
func (t *Table) Expire(now int64) {
	for _, s := range t.streams {
		if time.Duration(now-s.lastAt) > IdleTimeout {
			t.close(s)
			t.IdleExpired++
		}
	}
}

func isTLSRecord(b []byte) bool {
	return len(b) >= 3 && b[0] >= 20 && b[0] <= 23 && b[1] == 3
}

// data handles the payload of one segment in sequence order.
func (t *Table) data(s *tcpStream, seq uint32, p []byte, emit func([]byte)) {
	if s.mode == ModeSIP && len(s.buf) == 0 && seq == s.nextSeq && isTLSRecord(p) {
		t.TLSRecords++
		s.tls = true
		return
	}
	d := int32(seq - s.nextSeq)
	switch {
	case d < 0:
		// Retransmission or overlap: keep only the new bytes.
		if int(-d) >= len(p) {
			return
		}
		p = p[-d:]
	case d > 0:
		if s.nheld < MaxHeld {
			s.held[s.nheld] = held{seq, append([]byte(nil), p...)}
			s.nheld++
			return
		}
		// The gap cannot be filled: drop what is buffered, jump to the
		// earliest held data and look for a start line from there.
		t.HeldOverflow++
		s.buf = s.buf[:0]
		s.wsMsg = s.wsMsg[:0]
		s.synced, s.lost = false, true
		earliest := s.held[0].seq
		for _, h := range s.held[1:s.nheld] {
			if int32(h.seq-earliest) < 0 {
				earliest = h.seq
			}
		}
		if int32(seq-earliest) < 0 {
			earliest = seq
		}
		s.nextSeq = earliest
		t.drainHeld(s)
		t.data(s, seq, p, emit) // the hold has room again
		return
	}
	t.appendData(s, p)
	t.drainHeld(s)
	t.drain(s, emit)
}

// drainHeld appends held segments that now follow the buffer.
func (t *Table) drainHeld(s *tcpStream) {
	for progress := true; progress; {
		progress = false
		for i := 0; i < s.nheld; i++ {
			h := s.held[i]
			if d := int32(h.seq - s.nextSeq); d <= 0 {
				if int(-d) < len(h.data) {
					t.appendData(s, h.data[-d:])
				}
				s.nheld--
				s.held[i] = s.held[s.nheld]
				s.held[s.nheld] = held{}
				progress = true
				i--
			}
		}
	}
}

func (t *Table) appendData(s *tcpStream, p []byte) {
	s.nextSeq += uint32(len(p))
	if len(s.buf)+len(p) > t.MaxBuffer {
		t.BufferOverflow++
		s.buf = s.buf[:0]
		s.synced, s.lost = false, true
		if len(p) > t.MaxBuffer {
			return
		}
	}
	s.buf = append(s.buf, p...)
}

// drain emits every complete message at the start of the buffer.
func (t *Table) drain(s *tcpStream, emit func([]byte)) {
	off := 0
	for off < len(s.buf) {
		b := s.buf[off:]
		var n int
		mode := s.mode
		switch mode {
		case ModeWebSocketUpgrade:
			n = t.upgrade(s, b)
		case ModeWebSocket:
			n = t.wsFrame(s, b, emit)
		default:
			n = t.sipMessage(s, b, emit)
		}
		if n == 0 {
			if s.mode == ModeWebSocket && mode == ModeWebSocketUpgrade {
				continue // switched to frames without consuming bytes
			}
			break
		}
		off += n
	}
	// Compact.
	rest := copy(s.buf, s.buf[off:])
	s.buf = s.buf[:rest]
	if rest == 0 && cap(s.buf) > keepCap {
		s.buf = nil
	}
}

// sipMessage emits one SIP message from b and returns its length, or 0
// when more bytes are needed.
func (t *Table) sipMessage(s *tcpStream, b []byte, emit func([]byte)) int {
	if !s.synced {
		i := findStart(b)
		if i < 0 {
			// Keep the last partial line: a start line may continue.
			if j := bytes.LastIndexByte(b, '\n'); j >= 0 {
				return j + 1
			}
			return 0
		}
		if i > 0 || s.lost {
			t.Resync++
		}
		s.synced, s.lost = true, false
		if i > 0 {
			return i
		}
	}
	n, err := frameLen(b)
	switch {
	case err == errNeedMore:
		if len(b) >= t.MaxBuffer {
			t.Oversized++
			s.synced, s.lost = false, true
			return len(b)
		}
		return 0
	case err != nil:
		// Not a SIP message here: skip to the next start line.
		s.synced, s.lost = false, true
		if i := findStart(b[1:]); i >= 0 {
			return i + 1
		}
		return len(b)
	}
	emit(b[:n])
	return n
}
