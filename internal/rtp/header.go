// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtp

import (
	"encoding/binary"
	"errors"
)

// FixedHeaderLen is the length of the RTP header without CSRC and
// extension.
const FixedHeaderLen = 12

// Header parse errors.
var (
	ErrShort   = errors.New("rtp: shorter than the header")
	ErrVersion = errors.New("rtp: version is not 2")
)

// Header is the RTP fixed header (RFC 3550 section 5.1). Parsing it does
// not allocate.
type Header struct {
	Padding     bool
	Extension   bool
	CSRCCount   uint8
	Marker      bool
	PayloadType uint8
	Seq         uint16
	Timestamp   uint32
	SSRC        uint32
	ExtProfile  uint16 // when Extension
	ExtWords    uint16 // extension length in 32-bit words
	HeaderLen   int    // 12 + 4·CC + extension, when it fits in the input
	HeaderCut   bool   // the CSRC list or extension runs past the input (kernel cut)
}

// ParseHeader parses the header at the start of b. b may be cut after the
// fixed header by the kernel filter: the fixed fields are still valid and
// HeaderCut is set.
func ParseHeader(b []byte, h *Header) error {
	if len(b) < FixedHeaderLen {
		return ErrShort
	}
	if b[0]>>6 != 2 {
		return ErrVersion
	}
	*h = Header{
		Padding:     b[0]&0x20 != 0,
		Extension:   b[0]&0x10 != 0,
		CSRCCount:   b[0] & 0x0f,
		Marker:      b[1]&0x80 != 0,
		PayloadType: b[1] & 0x7f,
		Seq:         binary.BigEndian.Uint16(b[2:]),
		Timestamp:   binary.BigEndian.Uint32(b[4:]),
		SSRC:        binary.BigEndian.Uint32(b[8:]),
	}
	n := FixedHeaderLen + 4*int(h.CSRCCount)
	if h.Extension {
		if len(b) < n+4 {
			h.HeaderLen, h.HeaderCut = n, true
			return nil
		}
		h.ExtProfile = binary.BigEndian.Uint16(b[n:])
		h.ExtWords = binary.BigEndian.Uint16(b[n+2:])
		n += 4 + 4*int(h.ExtWords)
	}
	h.HeaderLen = n
	h.HeaderCut = n > len(b)
	return nil
}

// LooksLikeRTCP reports whether b is RTCP multiplexed on the RTP port
// (RFC 5761 section 4: payload type field 64–95 with the marker bit,
// i.e. the second byte is 192–223).
func LooksLikeRTCP(b []byte) bool {
	return len(b) >= 2 && b[0]>>6 == 2 && b[1] >= 192 && b[1] <= 223
}
