// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"encoding/binary"
	"testing"
)

func wsFrame(fin bool, op byte, payload []byte, mask []byte) []byte {
	b0 := op
	if fin {
		b0 |= 0x80
	}
	out := []byte{b0}
	m := byte(0)
	if mask != nil {
		m = 0x80
	}
	switch n := len(payload); {
	case n < 126:
		out = append(out, m|byte(n))
	case n < 65536:
		out = append(out, m|126)
		out = binary.BigEndian.AppendUint16(out, uint16(n))
	default:
		out = append(out, m|127)
		out = binary.BigEndian.AppendUint64(out, uint64(n))
	}
	if mask != nil {
		out = append(out, mask...)
		for i, c := range payload {
			out = append(out, c^mask[i&3])
		}
		return out
	}
	return append(out, payload...)
}

const upgradeReq = "GET /ws HTTP/1.1\r\nHost: sip.example.com\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Protocol: sip\r\n\r\n"

// Requirements: 001/FR-006
func TestWebSocket(t *testing.T) {
	a, b := msg("a", "one"), msg("b", string(make([]byte, 300)))
	f := newFeeder(NewTable(0, 0), true)
	mask := []byte{1, 2, 3, 4}
	data := upgradeReq +
		string(wsFrame(true, 1, []byte(a), mask)) +
		string(wsFrame(true, 9, []byte("ping"), mask)) + // control frame, skipped
		string(wsFrame(false, 2, []byte(b[:100]), mask)) + // fragmented message
		string(wsFrame(true, 0, []byte(b[100:]), mask))
	// Byte by byte, the hardest split.
	for i := range len(data) {
		f.send(data[i : i+1])
	}
	if len(f.s.got) != 2 || f.s.got[0] != a || f.s.got[1] != b {
		t.Fatalf("messages %d: %q", len(f.s.got), f.s.got)
	}

	// Server side: response, unmasked frames.
	g := newFeeder(NewTable(0, 0), true)
	g.send("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n\r\n" + string(wsFrame(true, 1, []byte(a), nil)))
	if len(g.s.got) != 1 || g.s.got[0] != a {
		t.Errorf("server side %q", g.s.got)
	}

	// Joined after the upgrade.
	h := NewTable(0, 0)
	var s sink
	h.Add(&Segment{Key: key, Seq: 7, Payload: wsFrame(true, 1, []byte(a), mask), WebSocket: true}, s.emit)
	if len(s.got) != 1 || s.got[0] != a {
		t.Errorf("join %q", s.got)
	}

	// Bad frames are counted and dropped.
	h.Add(&Segment{Key: key, Seq: 7 + uint32(len(wsFrame(true, 1, []byte(a), mask))), Payload: []byte{0xf1, 0x05, 1, 2, 3, 4, 5}, WebSocket: true}, s.emit)
	if h.BadFrames != 1 {
		t.Errorf("bad frames %d", h.BadFrames)
	}
}
