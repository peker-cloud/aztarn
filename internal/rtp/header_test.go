// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtp

import (
	"errors"
	"testing"
)

// Requirements: 001/FR-011
func TestParseHeader(t *testing.T) {
	// V=2 P=0 X=1 CC=2, M=1 PT=96, seq 0x1234, ts 0xdeadbeef, ssrc 0x01020304,
	// two CSRCs, extension profile 0xBEDE with 1 word.
	b := []byte{
		0x92, 0xe0, 0x12, 0x34, 0xde, 0xad, 0xbe, 0xef, 1, 2, 3, 4,
		0, 0, 0, 1, 0, 0, 0, 2,
		0xbe, 0xde, 0, 1, 0x10, 0xff, 0, 0,
		0xaa, 0xbb,
	}
	var h Header
	if err := ParseHeader(b, &h); err != nil {
		t.Fatal(err)
	}
	want := Header{Extension: true, CSRCCount: 2, Marker: true, PayloadType: 96, Seq: 0x1234, Timestamp: 0xdeadbeef, SSRC: 0x01020304, ExtProfile: 0xbede, ExtWords: 1, HeaderLen: 28}
	if h != want {
		t.Errorf("got %+v\nwant %+v", h, want)
	}
	// Cut by the kernel after the fixed header: fixed fields still parse.
	if err := ParseHeader(b[:14], &h); err != nil || !h.HeaderCut || h.SSRC != 0x01020304 || h.Seq != 0x1234 {
		t.Errorf("cut: %+v %v", h, err)
	}
	if err := ParseHeader(b[:26], &h); err != nil || !h.HeaderCut || h.HeaderLen != 28 {
		t.Errorf("cut in extension: %+v %v", h, err)
	}
	plain := []byte{0x80, 0x00, 0, 1, 0, 0, 0, 160, 0, 0, 0, 9}
	if err := ParseHeader(plain, &h); err != nil || h.HeaderLen != 12 || h.HeaderCut || h.Marker || h.PayloadType != 0 {
		t.Errorf("plain: %+v %v", h, err)
	}
	if err := ParseHeader(plain[:11], &h); !errors.Is(err, ErrShort) {
		t.Errorf("short: %v", err)
	}
	if err := ParseHeader([]byte{0x40, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, &h); !errors.Is(err, ErrVersion) {
		t.Errorf("version: %v", err)
	}
	if !LooksLikeRTCP([]byte{0x81, 200}) || LooksLikeRTCP([]byte{0x80, 0xe0}) || LooksLikeRTCP(plain) {
		t.Error("LooksLikeRTCP")
	}
	if n := testing.AllocsPerRun(100, func() { ParseHeader(b, &h) }); n != 0 {
		t.Errorf("%v allocations", n)
	}
}
