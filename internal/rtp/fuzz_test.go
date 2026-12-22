// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtp

import "testing"

// FuzzRTPHeader checks that ParseHeader never panics and that HeaderLen
// is consistent with the counts it read.
//
// Requirements: 001/FR-011
func FuzzRTPHeader(f *testing.F) {
	f.Add([]byte{0x80, 0x00, 0, 1, 0, 0, 0, 160, 0, 0, 0, 9})
	f.Add([]byte{0x92, 0xe0, 0x12, 0x34, 0xde, 0xad, 0xbe, 0xef, 1, 2, 3, 4, 0, 0, 0, 1, 0, 0, 0, 2, 0xbe, 0xde, 0, 1, 0x10, 0xff, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		var h Header
		if ParseHeader(b, &h) != nil {
			return
		}
		min := FixedHeaderLen + 4*int(h.CSRCCount)
		if h.HeaderLen < min || (!h.HeaderCut && h.HeaderLen > len(b)) {
			t.Fatalf("header length %d for %+v and %d bytes", h.HeaderLen, h, len(b))
		}
	})
}
