// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
)

var key = Key{netip.MustParseAddrPort("192.0.2.1:40000"), netip.MustParseAddrPort("198.51.100.2:5060")}

func msg(callID string, body string) string {
	return fmt.Sprintf("MESSAGE sip:bob@example.com SIP/2.0\r\nCall-ID: %s\r\nCSeq: 1 MESSAGE\r\nContent-Length: %d\r\n\r\n%s", callID, len(body), body)
}

type sink struct{ got []string }

func (s *sink) emit(b []byte) { s.got = append(s.got, string(b)) }

type feeder struct {
	t   *Table
	s   sink
	seq uint32
	ws  bool
}

func newFeeder(t *Table, ws bool) *feeder {
	f := &feeder{t: t, seq: 1000, ws: ws}
	t.Add(&Segment{Key: key, Seq: 999, Flags: FlagSYN, WebSocket: ws}, f.s.emit)
	return f
}

// send sends data at the current sequence number and advances it.
func (f *feeder) send(data string) { f.sendAt(f.seq, data); f.seq += uint32(len(data)) }

func (f *feeder) sendAt(seq uint32, data string) {
	f.t.Add(&Segment{At: 1, Key: key, Seq: seq, Payload: []byte(data), WebSocket: f.ws}, f.s.emit)
}

// Requirements: 001/FR-006
func TestSplitAndCoalescedMessages(t *testing.T) {
	a, b, c := msg("a", "hello"), msg("b", ""), msg("c", strings.Repeat("x", 3000))
	f := newFeeder(NewTable(0, 0), false)
	// Two messages in one segment, then one split across three.
	f.send(a + b)
	f.send(c[:10])
	f.send(c[10:200])
	if len(f.s.got) != 2 {
		t.Fatalf("got %d messages before the end of c", len(f.s.got))
	}
	f.send(c[200:])
	if len(f.s.got) != 3 || f.s.got[0] != a || f.s.got[1] != b || f.s.got[2] != c {
		t.Errorf("messages %q", f.s.got)
	}
	if f.t.Resync != 0 {
		t.Errorf("resync %d", f.t.Resync)
	}
}

// Requirements: 001/FR-006
func TestOutOfOrderAndRetransmission(t *testing.T) {
	a, b := msg("a", "one"), msg("b", "two")
	data := a + b
	f := newFeeder(NewTable(0, 0), false)
	// Segments 3, 2 arrive before 1; 1 arrives twice.
	parts := []string{data[:50], data[50:100], data[100:]}
	f.sendAt(1100, parts[2])
	f.sendAt(1050, parts[1])
	f.sendAt(1000, parts[0])
	f.sendAt(1000, parts[0])
	f.sendAt(1040, data[40:120]) // overlapping retransmission
	if len(f.s.got) != 2 || f.s.got[0] != a || f.s.got[1] != b {
		t.Errorf("messages %q", f.s.got)
	}
}

// Requirements: 001/FR-006
func TestGapResynchronizesOnStartLine(t *testing.T) {
	a, b, c := msg("a", "1"), msg("b", "2"), msg("c", "3")
	f := newFeeder(NewTable(0, 0), false)
	f.send(a[:20]) // the rest of a is lost
	base := f.seq + uint32(len(a)-20)
	// Nine segments beyond the gap: the ninth overflows the hold of 8.
	rest := "garbage-tail\r\n" + b + c
	chunk := (len(rest) + 8) / 9
	for i := 0; i < len(rest); i += chunk {
		f.sendAt(base+uint32(i), rest[i:min(i+chunk, len(rest))])
	}
	if f.t.HeldOverflow != 1 || f.t.Resync != 1 {
		t.Errorf("held overflow %d resync %d", f.t.HeldOverflow, f.t.Resync)
	}
	if len(f.s.got) != 2 || f.s.got[0] != b || f.s.got[1] != c {
		t.Errorf("messages %q", f.s.got)
	}
}

// Requirements: 001/FR-006
func TestTLSRecordsAreCountedNotParsed(t *testing.T) {
	f := newFeeder(NewTable(0, 0), false)
	f.send("\x16\x03\x01\x02\x00\x01\x00\x01\xfc\x03\x03")
	f.send(msg("a", "x")) // still the TLS connection
	if f.t.TLSRecords != 1 || len(f.s.got) != 0 {
		t.Errorf("tls %d messages %d", f.t.TLSRecords, len(f.s.got))
	}
}

// Requirements: 001/FR-006
func TestBoundsAndLifecycle(t *testing.T) {
	tb := NewTable(2, 256)
	f := newFeeder(tb, false)
	f.send(msg("big", strings.Repeat("y", 400)))
	if tb.Oversized+tb.BufferOverflow == 0 || len(f.s.got) != 0 {
		t.Errorf("oversized %d overflow %d got %d", tb.Oversized, tb.BufferOverflow, len(f.s.got))
	}
	// After the oversized message the stream recovers on the next one.
	f.send(msg("ok", "z"))
	if len(f.s.got) != 1 || !strings.Contains(f.s.got[0], "Call-ID: ok") {
		t.Errorf("after overflow %q", f.s.got)
	}
	// A third stream evicts the stream idle the longest.
	for i := range 2 {
		k := Key{netip.MustParseAddrPort(fmt.Sprintf("192.0.2.%d:5060", 10+i)), key.Dst}
		tb.Add(&Segment{At: int64(10 + i), Key: k, Seq: 1, Payload: []byte("x")}, func([]byte) {})
	}
	if tb.Len() != 2 || tb.StreamsEvicted != 1 {
		t.Errorf("len %d evicted %d", tb.Len(), tb.StreamsEvicted)
	}
	tb.Expire(int64(IdleTimeout) + 20)
	if tb.Len() != 0 || tb.IdleExpired != 2 {
		t.Errorf("after expiry len %d expired %d", tb.Len(), tb.IdleExpired)
	}
	f = newFeeder(tb, false)
	f.t.Add(&Segment{Key: key, Seq: f.seq, Flags: FlagFIN}, f.s.emit)
	if tb.Len() != 0 {
		t.Error("FIN did not close the stream")
	}
}

// Requirements: 001/FR-006
func TestMidStreamJoin(t *testing.T) {
	tb := NewTable(0, 0)
	var s sink
	// No SYN seen: the stream starts in the middle of a message.
	b := msg("b", "2")
	tb.Add(&Segment{Key: key, Seq: 5000, Payload: []byte("tail of a message\r\n\r\n" + b)}, s.emit)
	if len(s.got) != 1 || s.got[0] != b || tb.Resync != 1 {
		t.Errorf("messages %q resync %d", s.got, tb.Resync)
	}
	// Starting exactly at a message is not a resync.
	tb2 := NewTable(0, 0)
	tb2.Add(&Segment{Key: key, Seq: 1, Payload: []byte(b)}, s.emit)
	if tb2.Resync != 0 || len(s.got) != 2 {
		t.Errorf("clean join: resync %d", tb2.Resync)
	}
}
