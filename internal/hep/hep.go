// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//aztarn:parser

// Package hep encodes and decodes the Homer Encapsulation Protocol, versions
// 2 and 3, as sent by heplify and other capture agents and as produced by
// `aztarn replay --hep`. Decoding is strict and bounded: a packet is at most
// 65535 bytes and every chunk must fit inside it.
package hep

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"time"
)

// Address families as carried in HEP.
const (
	FamilyIPv4 uint8 = 2
	FamilyIPv6 uint8 = 10
)

// Payload types (HEP chunk 0x000b).
const (
	TypeSIP  uint8 = 0x01
	TypeRTP  uint8 = 0x04
	TypeRTCP uint8 = 0x05
)

// HEP v3 generic chunk types (vendor 0).
const (
	chunkFamily      = 0x0001
	chunkProto       = 0x0002
	chunkSrc4        = 0x0003
	chunkDst4        = 0x0004
	chunkSrc6        = 0x0005
	chunkDst6        = 0x0006
	chunkSrcPort     = 0x0007
	chunkDstPort     = 0x0008
	chunkTimeSec     = 0x0009
	chunkTimeUsec    = 0x000a
	chunkType        = 0x000b
	chunkNodeID      = 0x000c
	chunkKeepAlive   = 0x000d
	chunkAuthKey     = 0x000e
	chunkPayload     = 0x000f
	chunkCompressed  = 0x0010
	chunkCorrelation = 0x0011
	chunkVLAN        = 0x0012
	chunkNodeName    = 0x0013
)

// MaxSize is the largest HEP packet (the v3 length field is 16 bits).
const MaxSize = 0xffff

// Chunk is a HEP v3 chunk that this package does not interpret; it is kept
// so that re-encoding does not lose it.
type Chunk struct {
	Vendor, Type uint16
	Data         []byte
}

// Packet is a decoded HEP packet. Byte slices point into the decoded buffer.
type Packet struct {
	Version          int // 2 or 3
	Family           uint8
	Proto            uint8 // IP protocol: 17 UDP, 6 TCP
	Src, Dst         netip.Addr
	SrcPort, DstPort uint16
	Time             time.Time // microsecond resolution
	Type             uint8     // payload type, v3 only
	NodeID           uint32    // capture agent ID (v2: 16 bits)
	NodeName         string
	AuthKey          string
	CorrelationID    string
	VLAN             uint16
	HasVLAN          bool
	KeepAlive        uint16
	Compressed       bool // payload came in chunk 0x0010
	Payload          []byte
	Extra            []Chunk
}

// ErrMalformed reports an invalid HEP packet.
var ErrMalformed = errors.New("hep: malformed packet")

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrMalformed, fmt.Sprintf(format, args...))
}

// Decode decodes one HEP v2 or v3 packet.
func Decode(b []byte) (*Packet, error) {
	if len(b) > MaxSize {
		return nil, malformed("%d bytes exceeds the limit", len(b))
	}
	if len(b) >= 4 && string(b[:4]) == "HEP3" {
		return decodeV3(b)
	}
	if len(b) >= 1 && (b[0] == 1 || b[0] == 2) {
		return decodeV2(b)
	}
	return nil, malformed("unknown version")
}

func decodeV3(b []byte) (*Packet, error) {
	if len(b) < 6 {
		return nil, malformed("short header")
	}
	total := int(binary.BigEndian.Uint16(b[4:]))
	if total < 6 || total > len(b) {
		return nil, malformed("length %d for %d bytes", total, len(b))
	}
	p := &Packet{Version: 3}
	var sec, usec uint32
	var haveSrc, haveDst bool
	for c := b[6:total]; len(c) > 0; {
		if len(c) < 6 {
			return nil, malformed("short chunk header")
		}
		vendor, typ, n := binary.BigEndian.Uint16(c), binary.BigEndian.Uint16(c[2:]), int(binary.BigEndian.Uint16(c[4:]))
		if n < 6 || n > len(c) {
			return nil, malformed("chunk %#04x has length %d", typ, n)
		}
		v := c[6:n]
		c = c[n:]
		if vendor != 0 {
			p.Extra = append(p.Extra, Chunk{vendor, typ, v})
			continue
		}
		var err error
		switch typ {
		case chunkFamily:
			p.Family, err = u8(v)
		case chunkProto:
			p.Proto, err = u8(v)
		case chunkSrc4, chunkDst4, chunkSrc6, chunkDst6:
			want := 4
			if typ == chunkSrc6 || typ == chunkDst6 {
				want = 16
			}
			if len(v) != want {
				return nil, malformed("address chunk %#04x of %d bytes", typ, len(v))
			}
			a, _ := netip.AddrFromSlice(v)
			if typ == chunkSrc4 || typ == chunkSrc6 {
				p.Src, haveSrc = a, true
			} else {
				p.Dst, haveDst = a, true
			}
		case chunkSrcPort:
			p.SrcPort, err = u16(v)
		case chunkDstPort:
			p.DstPort, err = u16(v)
		case chunkTimeSec:
			sec, err = u32(v)
		case chunkTimeUsec:
			usec, err = u32(v)
		case chunkType:
			p.Type, err = u8(v)
		case chunkNodeID:
			p.NodeID, err = u32(v)
		case chunkKeepAlive:
			p.KeepAlive, err = u16(v)
		case chunkAuthKey:
			p.AuthKey = string(v)
		case chunkPayload:
			p.Payload = v
		case chunkCompressed:
			p.Payload, p.Compressed = v, true
		case chunkCorrelation:
			p.CorrelationID = string(v)
		case chunkVLAN:
			p.VLAN, err = u16(v)
			p.HasVLAN = true
		case chunkNodeName:
			p.NodeName = string(v)
		default:
			p.Extra = append(p.Extra, Chunk{vendor, typ, v})
		}
		if err != nil {
			return nil, malformed("chunk %#04x: %v", typ, err)
		}
	}
	if !haveSrc || !haveDst || p.Src.Is4() != p.Dst.Is4() {
		return nil, malformed("missing or mixed addresses")
	}
	if usec >= 1_000_000 {
		return nil, malformed("microseconds %d out of range", usec)
	}
	p.Time = time.Unix(int64(sec), int64(usec)*1000).UTC()
	return p, nil
}

func u8(v []byte) (uint8, error) {
	if len(v) != 1 {
		return 0, errors.New("want 1 byte")
	}
	return v[0], nil
}

func u16(v []byte) (uint16, error) {
	if len(v) != 2 {
		return 0, errors.New("want 2 bytes")
	}
	return binary.BigEndian.Uint16(v), nil
}

func u32(v []byte) (uint32, error) {
	if len(v) != 4 {
		return 0, errors.New("want 4 bytes")
	}
	return binary.BigEndian.Uint32(v), nil
}

// HEP v1/v2 layout (captagent and Kamailio's hep.h): an 8-byte header
// (version, header length, family, protocol, source and destination port in
// network order), the two addresses, and for v2 a 12-byte time header
// (seconds, microseconds and a 16-bit capture ID in little-endian host
// order, padded to 4 bytes), followed by the payload.
const v2TimeHeader = 12

func decodeV2(b []byte) (*Packet, error) {
	if len(b) < 8 {
		return nil, malformed("short header")
	}
	p := &Packet{Version: int(b[0]), Family: b[2], Proto: b[3], Type: TypeSIP}
	p.SrcPort, p.DstPort = binary.BigEndian.Uint16(b[4:]), binary.BigEndian.Uint16(b[6:])
	al := 4
	switch p.Family {
	case FamilyIPv4:
	case FamilyIPv6:
		al = 16
	default:
		return nil, malformed("family %d", p.Family)
	}
	off := 8 + 2*al
	if p.Version == 2 {
		off += v2TimeHeader
	}
	if len(b) < off || int(b[1]) > len(b) {
		return nil, malformed("short header")
	}
	p.Src, _ = netip.AddrFromSlice(b[8 : 8+al])
	p.Dst, _ = netip.AddrFromSlice(b[8+al : 8+2*al])
	if p.Version == 2 {
		t := b[8+2*al:]
		usec := binary.LittleEndian.Uint32(t[4:])
		if usec >= 1_000_000 {
			return nil, malformed("microseconds %d out of range", usec)
		}
		p.Time = time.Unix(int64(binary.LittleEndian.Uint32(t)), int64(usec)*1000).UTC()
		p.NodeID = uint32(binary.LittleEndian.Uint16(t[8:]))
	}
	p.Payload = b[off:]
	return p, nil
}
