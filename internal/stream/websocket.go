// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"bytes"
	"encoding/binary"
)

// upgrade skips the HTTP upgrade request or response and switches the
// stream to WebSocket frames. Data that is not HTTP is taken as frames
// already (the capture started after the upgrade).
func (t *Table) upgrade(s *tcpStream, b []byte) int {
	if !bytes.HasPrefix(b, []byte("GET ")) && !bytes.HasPrefix(b, []byte("HTTP/")) {
		if len(b) < 5 && (bytes.HasPrefix([]byte("GET "), b) || bytes.HasPrefix([]byte("HTTP/"), b)) {
			return 0
		}
		s.mode = ModeWebSocket
		return 0
	}
	end := bytes.Index(b, crlfcrlf)
	if end < 0 {
		if len(b) >= t.MaxBuffer {
			t.Oversized++
			return len(b)
		}
		return 0
	}
	s.mode = ModeWebSocket
	return end + 4
}

// wsFrame handles one frame (RFC 6455 section 5.2) and returns its
// length, or 0 when more bytes are needed. Text and binary messages are
// SIP messages (RFC 7118); control frames are skipped.
func (t *Table) wsFrame(s *tcpStream, b []byte, emit func([]byte)) int {
	if len(b) < 2 {
		return 0
	}
	fin, op := b[0]&0x80 != 0, b[0]&0x0f
	masked := b[1]&0x80 != 0
	n := uint64(b[1] & 0x7f)
	h := 2
	switch n {
	case 126:
		if len(b) < 4 {
			return 0
		}
		n, h = uint64(binary.BigEndian.Uint16(b[2:])), 4
	case 127:
		if len(b) < 10 {
			return 0
		}
		n, h = binary.BigEndian.Uint64(b[2:]), 10
	}
	if b[0]&0x70 != 0 || (op > 2 && op < 8) || op > 10 || n > uint64(t.MaxBuffer) {
		// Reserved bits, unknown opcodes or impossible lengths: this is
		// not a frame boundary, and WebSocket cannot resynchronize.
		t.BadFrames++
		s.wsMsg = s.wsMsg[:0]
		return len(b)
	}
	var key []byte
	if masked {
		if len(b) < h+4 {
			return 0
		}
		key, h = b[h:h+4], h+4
	}
	total := h + int(n)
	if len(b) < total {
		if total > t.MaxBuffer {
			t.Oversized++
			s.wsMsg = s.wsMsg[:0]
			return len(b)
		}
		return 0
	}
	payload := b[h:total]
	if masked {
		for i := range payload {
			payload[i] ^= key[i&3]
		}
	}
	switch op {
	case 0, 1, 2:
		if op != 0 {
			s.wsMsg = s.wsMsg[:0]
		}
		if fin && len(s.wsMsg) == 0 {
			emit(payload)
			return total
		}
		if len(s.wsMsg)+len(payload) > t.MaxBuffer {
			t.Oversized++
			s.wsMsg = s.wsMsg[:0]
			return total
		}
		s.wsMsg = append(s.wsMsg, payload...)
		if fin {
			emit(s.wsMsg)
			s.wsMsg = s.wsMsg[:0]
		}
	}
	return total
}
