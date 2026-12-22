// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netpkt

import (
	"encoding/binary"
	"net/netip"
)

// sum adds b to a running one's-complement sum.
func sum(acc uint32, b []byte) uint32 {
	for len(b) >= 2 {
		acc += uint32(binary.BigEndian.Uint16(b))
		b = b[2:]
	}
	if len(b) == 1 {
		acc += uint32(b[0]) << 8
	}
	return acc
}

func fold(acc uint32) uint16 {
	for acc>>16 != 0 {
		acc = acc&0xffff + acc>>16
	}
	return ^uint16(acc)
}

// Checksum returns the Internet checksum (RFC 1071) of b.
func Checksum(b []byte) uint16 { return fold(sum(0, b)) }

// pseudo returns the sum of the IPv4 or IPv6 pseudo-header.
func pseudo(src, dst netip.Addr, proto uint8, length int) uint32 {
	var acc uint32
	if src.Is4() {
		s, d := src.As4(), dst.As4()
		acc = sum(acc, s[:])
		acc = sum(acc, d[:])
	} else {
		s, d := src.As16(), dst.As16()
		acc = sum(acc, s[:])
		acc = sum(acc, d[:])
	}
	acc += uint32(proto)
	acc += uint32(length>>16) + uint32(length&0xffff)
	return acc
}

// TransportChecksum returns the UDP or TCP checksum of segment (header with
// a zero checksum field, plus payload) for the given addresses.
func TransportChecksum(src, dst netip.Addr, proto uint8, segment []byte) uint16 {
	c := fold(sum(pseudo(src, dst, proto, len(segment)), segment))
	if proto == ProtoUDP && c == 0 {
		return 0xffff // zero means "no checksum" in UDP
	}
	return c
}

// VerifyTransport reports whether the checksum inside segment is valid. A
// zero UDP checksum over IPv4 means "not computed" and is accepted.
func VerifyTransport(src, dst netip.Addr, proto uint8, segment []byte) bool {
	if proto == ProtoUDP && src.Is4() && len(segment) >= 8 && segment[6] == 0 && segment[7] == 0 {
		return true
	}
	return fold(sum(pseudo(src, dst, proto, len(segment)), segment)) == 0
}
