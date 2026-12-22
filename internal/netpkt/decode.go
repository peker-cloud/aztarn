// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//aztarn:parser

// Package netpkt decodes and encodes the link, network and transport
// headers found in SIP and RTP captures: Ethernet with 802.1Q/802.1ad tags,
// Linux cooked capture (SLL and SLL2), raw IPv4/IPv6, IPv4, IPv6, UDP and
// TCP. Encode recomputes lengths and checksums. Reassembler rebuilds IPv4
// fragments with a bounded buffer (spec 012 R-08).
package netpkt

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
)

// Link types (pcap LINKTYPE_* values).
const (
	LinkEthernet uint16 = 1
	LinkRaw      uint16 = 101
	LinkSLL      uint16 = 113
	LinkIPv4     uint16 = 228
	LinkIPv6     uint16 = 229
	LinkSLL2     uint16 = 276
)

// EtherTypes.
const (
	EtherIPv4  uint16 = 0x0800
	EtherIPv6  uint16 = 0x86DD
	EtherVLAN  uint16 = 0x8100
	EtherQinQ  uint16 = 0x88A8
	maxVLANTag        = 4
)

// IP protocol numbers.
const (
	ProtoTCP uint8 = 6
	ProtoUDP uint8 = 17
)

// ErrTruncated and ErrUnsupported classify decode failures.
var (
	ErrTruncated   = errors.New("netpkt: truncated packet")
	ErrUnsupported = errors.New("netpkt: unsupported packet")
)

// Packet is a decoded frame. Slices point into the decoded buffer.
type Packet struct {
	LinkType uint16
	// Link is the raw link-layer header including VLAN tags, kept so the
	// frame can be re-encoded byte for byte. Empty for raw IP links.
	Link      []byte
	VLANs     []uint16 // VLAN IDs, outermost first
	EtherType uint16   // network protocol carried by the link layer
	IP        IP
	UDP       *UDP
	TCP       *TCP
	// Payload is the transport payload, or the IP payload when the packet
	// is a fragment or carries another protocol.
	Payload []byte
}

// IP holds the network header fields.
type IP struct {
	Version  int // 4 or 6
	Src, Dst netip.Addr
	Proto    uint8 // final upper-layer protocol
	TTL      uint8 // hop limit for IPv6
	TOS      uint8 // traffic class for IPv6
	// IPv4
	ID            uint16
	DontFragment  bool
	MoreFragments bool
	FragOffset    uint16 // in 8-byte units
	Options       []byte // IPv4 options, raw
	// IPv6
	FlowLabel  uint32
	NextHeader uint8  // first next-header value (equals Proto without extensions)
	Extensions []byte // raw extension headers before the upper-layer header
	// Fragment is true for an IPv4 fragment or an IPv6 packet with a
	// fragment header; the transport header is then not decoded.
	Fragment bool
}

// UDP holds the UDP header fields.
type UDP struct{ SrcPort, DstPort uint16 }

// TCP holds the TCP header fields.
type TCP struct {
	SrcPort, DstPort uint16
	Seq, Ack         uint32
	Flags            uint16 // low 9 bits: NS CWR ECE URG ACK PSH RST SYN FIN
	Window, Urgent   uint16
	Options          []byte
}

// TCP flag bits.
const (
	TCPFin uint16 = 1 << iota
	TCPSyn
	TCPRst
	TCPPsh
	TCPAck
	TCPUrg
)

// Decode decodes one frame of the given link type.
func Decode(linkType uint16, data []byte) (*Packet, error) {
	p := &Packet{LinkType: linkType}
	var rest []byte
	switch linkType {
	case LinkEthernet:
		if len(data) < 14 {
			return nil, ErrTruncated
		}
		off := 12
		et := binary.BigEndian.Uint16(data[off:])
		for et == EtherVLAN || et == EtherQinQ {
			if len(p.VLANs) == maxVLANTag {
				return nil, fmt.Errorf("%w: more than %d VLAN tags", ErrUnsupported, maxVLANTag)
			}
			if len(data) < off+6 {
				return nil, ErrTruncated
			}
			p.VLANs = append(p.VLANs, binary.BigEndian.Uint16(data[off+2:])&0x0fff)
			off += 4
			et = binary.BigEndian.Uint16(data[off:])
		}
		p.EtherType = et
		p.Link, rest = data[:off+2], data[off+2:]
	case LinkSLL:
		if len(data) < 16 {
			return nil, ErrTruncated
		}
		p.EtherType = binary.BigEndian.Uint16(data[14:])
		p.Link, rest = data[:16], data[16:]
	case LinkSLL2:
		if len(data) < 20 {
			return nil, ErrTruncated
		}
		p.EtherType = binary.BigEndian.Uint16(data[0:])
		p.Link, rest = data[:20], data[20:]
	case LinkRaw, LinkIPv4, LinkIPv6:
		if len(data) < 1 {
			return nil, ErrTruncated
		}
		switch data[0] >> 4 {
		case 4:
			p.EtherType = EtherIPv4
		case 6:
			p.EtherType = EtherIPv6
		default:
			return nil, fmt.Errorf("%w: IP version %d", ErrUnsupported, data[0]>>4)
		}
		rest = data
	default:
		return nil, fmt.Errorf("%w: link type %d", ErrUnsupported, linkType)
	}
	switch p.EtherType {
	case EtherIPv4:
		return p, p.decodeIPv4(rest)
	case EtherIPv6:
		return p, p.decodeIPv6(rest)
	default:
		return nil, fmt.Errorf("%w: ethertype %#04x", ErrUnsupported, p.EtherType)
	}
}

func (p *Packet) decodeIPv4(b []byte) error {
	if len(b) < 20 {
		return ErrTruncated
	}
	if b[0]>>4 != 4 {
		return fmt.Errorf("%w: IP version %d in an IPv4 frame", ErrUnsupported, b[0]>>4)
	}
	ihl := int(b[0]&0x0f) * 4
	total := int(binary.BigEndian.Uint16(b[2:]))
	if ihl < 20 || total < ihl || total > len(b) {
		return ErrTruncated
	}
	b = b[:total] // drop link-layer padding
	ip := &p.IP
	ip.Version = 4
	ip.TOS = b[1]
	ip.ID = binary.BigEndian.Uint16(b[4:])
	ff := binary.BigEndian.Uint16(b[6:])
	ip.DontFragment = ff&0x4000 != 0
	ip.MoreFragments = ff&0x2000 != 0
	ip.FragOffset = ff & 0x1fff
	ip.TTL = b[8]
	ip.Proto = b[9]
	ip.NextHeader = b[9]
	ip.Src = netip.AddrFrom4([4]byte(b[12:16]))
	ip.Dst = netip.AddrFrom4([4]byte(b[16:20]))
	ip.Options = b[20:ihl]
	ip.Fragment = ip.MoreFragments || ip.FragOffset != 0
	if ip.Fragment {
		p.Payload = b[ihl:]
		return nil
	}
	return p.decodeTransport(b[ihl:])
}

func (p *Packet) decodeIPv6(b []byte) error {
	if len(b) < 40 {
		return ErrTruncated
	}
	if b[0]>>4 != 6 {
		return fmt.Errorf("%w: IP version %d in an IPv6 frame", ErrUnsupported, b[0]>>4)
	}
	plen := int(binary.BigEndian.Uint16(b[4:]))
	if 40+plen > len(b) {
		return ErrTruncated
	}
	b = b[:40+plen]
	ip := &p.IP
	ip.Version = 6
	vtf := binary.BigEndian.Uint32(b)
	ip.TOS = uint8(vtf >> 20)
	ip.FlowLabel = vtf & 0xfffff
	ip.NextHeader = b[6]
	ip.TTL = b[7]
	ip.Src = netip.AddrFrom16([16]byte(b[8:24]))
	ip.Dst = netip.AddrFrom16([16]byte(b[24:40]))
	next, rest := b[6], b[40:]
	ext := 0
	for range 8 { // bounded walk over extension headers
		switch next {
		case 0, 43, 60: // hop-by-hop, routing, destination options
			if len(rest) < ext+8 {
				return ErrTruncated
			}
			n := (int(rest[ext+1]) + 1) * 8
			if len(rest) < ext+n {
				return ErrTruncated
			}
			next = rest[ext]
			ext += n
			continue
		case 44: // fragment
			if len(rest) < ext+8 {
				return ErrTruncated
			}
			ip.Fragment = true
			ip.Proto = rest[ext]
			ip.Extensions = rest[:ext+8]
			p.Payload = rest[ext+8:]
			return nil
		}
		break
	}
	ip.Proto = next
	ip.Extensions = rest[:ext]
	return p.decodeTransport(rest[ext:])
}

func (p *Packet) decodeTransport(b []byte) error {
	switch p.IP.Proto {
	case ProtoUDP:
		if len(b) < 8 {
			return ErrTruncated
		}
		n := int(binary.BigEndian.Uint16(b[4:]))
		if n < 8 || n > len(b) {
			return ErrTruncated
		}
		p.UDP = &UDP{SrcPort: binary.BigEndian.Uint16(b), DstPort: binary.BigEndian.Uint16(b[2:])}
		p.Payload = b[8:n]
	case ProtoTCP:
		if len(b) < 20 {
			return ErrTruncated
		}
		off := int(b[12]>>4) * 4
		if off < 20 || off > len(b) {
			return ErrTruncated
		}
		p.TCP = &TCP{
			SrcPort: binary.BigEndian.Uint16(b),
			DstPort: binary.BigEndian.Uint16(b[2:]),
			Seq:     binary.BigEndian.Uint32(b[4:]),
			Ack:     binary.BigEndian.Uint32(b[8:]),
			Flags:   binary.BigEndian.Uint16(b[12:]) & 0x01ff,
			Window:  binary.BigEndian.Uint16(b[14:]),
			Urgent:  binary.BigEndian.Uint16(b[18:]),
			Options: b[20:off],
		}
		p.Payload = b[off:]
	default:
		p.Payload = b
	}
	return nil
}
