// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"bytes"
	"testing"
)

// FuzzTCPReassembly splits the input into segments at fuzzed points and
// delivers them in a fuzzed order. Emitted messages must lie inside the
// input and the bounds must hold.
//
// Requirements: 001/FR-006
func FuzzTCPReassembly(f *testing.F) {
	f.Add([]byte(msg("a", "x")+msg("b", "yy")), []byte{3, 50, 7, 1})
	f.Add([]byte("junk\r\n"+msg("c", "")), []byte{200, 0, 2})
	f.Fuzz(func(t *testing.T, data, cuts []byte) {
		tb := NewTable(4, 1024)
		var segs [][2]int
		for off, i := 0, 0; off < len(data); i++ {
			n := len(data) - off
			if i < len(cuts) && cuts[i] > 0 {
				n = min(n, int(cuts[i]))
			}
			segs = append(segs, [2]int{off, off + n})
			off += n
		}
		// Reverse pairs by the parity of the cut values.
		for i := 0; i+1 < len(segs); i += 2 {
			if i < len(cuts) && cuts[i]%2 == 1 {
				segs[i], segs[i+1] = segs[i+1], segs[i]
			}
		}
		emit := func(m []byte) {
			if !bytes.Contains(data, m) {
				t.Fatalf("emitted bytes not in the input: %q", m)
			}
		}
		tb.Add(&Segment{Key: key, Seq: 99, Flags: FlagSYN}, emit)
		for _, s := range segs {
			tb.Add(&Segment{Key: key, Seq: 100 + uint32(s[0]), Payload: data[s[0]:s[1]]}, emit)
			for _, st := range tb.streams {
				if len(st.buf) > tb.MaxBuffer || st.nheld > MaxHeld {
					t.Fatal("bounds")
				}
			}
		}
	})
}

// FuzzWebSocket feeds arbitrary bytes after an upgrade.
//
// Requirements: 001/FR-006
func FuzzWebSocket(f *testing.F) {
	f.Add(wsFrame(true, 1, []byte(msg("a", "x")), []byte{9, 8, 7, 6}))
	f.Add(append(wsFrame(false, 2, []byte("abc"), nil), wsFrame(true, 0, []byte("def"), nil)...))
	f.Fuzz(func(t *testing.T, data []byte) {
		tb := NewTable(4, 2048)
		seq := uint32(1)
		tb.Add(&Segment{Key: key, Seq: seq, Payload: []byte(upgradeReq), WebSocket: true}, func([]byte) {})
		seq += uint32(len(upgradeReq))
		tb.Add(&Segment{Key: key, Seq: seq, Payload: data, WebSocket: true}, func(m []byte) {
			if len(m) > tb.MaxBuffer {
				t.Fatal("message over the buffer bound")
			}
		})
	})
}
