// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcp

import (
	"encoding/binary"
	"errors"
	"testing"
)

// builder assembles RTCP packets for tests.
type builder struct{ b []byte }

func (w *builder) header(count, pt int, words int) {
	w.b = append(w.b, byte(0x80|count), byte(pt))
	w.b = binary.BigEndian.AppendUint16(w.b, uint16(words))
}

func (w *builder) u32(v ...uint32) {
	for _, x := range v {
		w.b = binary.BigEndian.AppendUint32(w.b, x)
	}
}

func block(ssrc uint32, fraction uint8, cum uint32) []uint32 {
	return []uint32{ssrc, uint32(fraction)<<24 | cum&0xffffff, 0x0001_0010, 77, 0xaabbccdd, 6553}
}

func compound() []byte {
	var w builder
	// SR with one block.
	w.header(1, TypeSR, 6+6)
	w.u32(0x1111, 0xe1000000, 0x00008000, 160, 50, 8000)
	w.u32(block(0x2222, 64, 5)...)
	// RR with two blocks, one with negative cumulative loss.
	w.header(2, TypeRR, 1+12)
	w.u32(0x3333)
	w.u32(block(0x1111, 0, 0)...)
	w.u32(block(0x4444, 255, 0xfffffe)...)
	// SDES: one chunk with NAME then CNAME, padded.
	w.header(1, TypeSDES, 4)
	w.u32(0x1111)
	w.b = append(w.b, 2, 1, 'n', 1, 5, 'a', '@', 'e', 'x', '.', 0, 0)
	// BYE with two sources.
	w.header(2, TypeBYE, 2)
	w.u32(0x1111, 0x5555)
	// XR with a VoIP Metrics block and an unknown block.
	w.header(0, TypeXR, 1+9+2)
	w.u32(0x1111)
	w.b = append(w.b, 7, 0, 0, 8)
	w.u32(0x2222)
	w.b = append(w.b, 12, 3, 40, 20, 0, 100, 1, 0x2c, 0, 150, 0, 40, 0xe2, 0xb5, 127, 10, 93, 127, 42, 38, 0x5a, 0, 0, 60, 0, 120, 0, 240)
	w.b = append(w.b, 99, 0, 0, 1)
	w.u32(0)
	return w.b
}

// Requirements: 001/FR-013
func TestParseCompound(t *testing.T) {
	b := compound()
	var c Compound
	if err := Parse(b, &c, false); err != nil {
		t.Fatal(err)
	}
	if c.FirstType != TypeSR || c.SSRC != 0x1111 || c.Truncated || c.Encrypted || len(c.Raw) != len(b) {
		t.Errorf("compound %+v", c)
	}
	if s := c.Senders(); len(s) != 1 || s[0].NTP != 0xe1000000_00008000 || s[0].PacketCount != 50 || s[0].OctetCount != 8000 {
		t.Errorf("senders %+v", s)
	}
	r := c.Reports()
	if len(r) != 3 || r[0].Reporter != 0x1111 || r[0].SSRC != 0x2222 || r[0].FractionLost != 64 || r[0].CumLost != 5 ||
		r[0].Jitter != 77 || r[0].LSR != 0xaabbccdd || r[0].DLSR != 6553 || r[0].HighestSeq != 0x10010 {
		t.Errorf("reports %+v", r)
	}
	if r[1].Reporter != 0x3333 || r[2].CumLost != -2 || r[2].FractionLost != 255 {
		t.Errorf("rr blocks %+v", r[1:])
	}
	if n := c.CNAMEs(); len(n) != 1 || string(n[0].CNAME) != "a@ex." || n[0].SSRC != 0x1111 {
		t.Errorf("cnames %+v", n)
	}
	if y := c.Byes(); len(y) != 2 || y[1] != 0x5555 {
		t.Errorf("byes %v", y)
	}
	v := c.VoIP()
	if len(v) != 1 {
		t.Fatalf("voip %+v", v)
	}
	if v[0].SSRC != 0x2222 || v[0].LossRate != 12 || v[0].BurstDuration != 100 || v[0].GapDuration != 300 || v[0].RoundTripDelay != 150 ||
		v[0].SignalLevel != -30 || v[0].RFactor != 93 || v[0].MOSLQ != 42 || v[0].JBAbsMax != 240 || v[0].ExtRFactor != 127 {
		t.Errorf("voip %+v", v[0])
	}
	if n := testing.AllocsPerRun(100, func() { Parse(b, &c, false) }); n != 0 {
		t.Errorf("%v allocations", n)
	}
}

// Requirements: 001/FR-013
func TestBoundsAndSRTCP(t *testing.T) {
	var c Compound
	big := make([]byte, 0, 2000)
	for len(big) < 1600 {
		var w builder
		w.header(0, TypeRR, 1)
		w.u32(9)
		big = append(big, w.b...)
	}
	if err := Parse(big, &c, false); err != nil || len(c.Raw) != MaxRawBytes || !c.Truncated {
		t.Errorf("raw bound: %d %v %v", len(c.Raw), c.Truncated, err)
	}
	// SRTCP: the first header is clear, the rest is not parsed.
	enc := append(compound()[:8:8], 0xde, 0xad, 0xbe, 0xef, 0x80, 0, 0, 1)
	if err := Parse(enc, &c, true); err != nil || !c.Encrypted || c.SSRC != 0x1111 || len(c.Reports()) != 0 || len(c.Raw) != len(enc) {
		t.Errorf("srtcp: %+v %v", c, err)
	}
	for name, tc := range map[string]struct {
		b   []byte
		err *Error
	}{
		"short":        {[]byte{0x80, 200, 0}, ErrShort},
		"version":      {[]byte{0x40, 200, 0, 1, 0, 0, 0, 1}, ErrVersion},
		"first":        {[]byte{0x80, 202, 0, 1, 0, 0, 0, 1}, ErrFirst},
		"length":       {[]byte{0x80, 201, 0, 9, 0, 0, 0, 1}, ErrLength},
		"sr too short": {[]byte{0x81, 200, 0, 1, 0, 0, 0, 1}, ErrLength},
	} {
		err := Parse(tc.b, &c, false)
		if !errors.Is(err, tc.err) || Reason(err) != tc.err.Reason {
			t.Errorf("%s: %v", name, err)
		}
	}
}
