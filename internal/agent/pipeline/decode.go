// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pipeline

import (
	"encoding/binary"
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/netpkt"
)

// decoded is the per-packet view used by the pipeline. It is reused for
// every packet; slices point into the captured bytes.
type decoded struct {
	src, dst     netip.Addr
	sport, dport uint16
	proto        uint8
	fragment     bool
	tcpSeq       uint32
	tcpFlags     uint8
	payload      []byte
}

// decodeResult classifies a frame the fast decoder could not use.
type decodeResult uint8

const (
	decodeOK decodeResult = iota
	decodeFragment
	decodeTruncated
	decodeOther // another protocol: nothing to do
)

// decode reads link, IP and UDP or TCP headers without allocating. IP
// fragments are reported so the caller can use the reassembler.
func (d *decoded) decode(linkType uint16, b []byte) decodeResult {
	var et uint16
	switch linkType {
	case netpkt.LinkEthernet:
		if len(b) < 14 {
			return decodeTruncated
		}
		off := 12
		et = binary.BigEndian.Uint16(b[off:])
		for n := 0; et == netpkt.EtherVLAN || et == netpkt.EtherQinQ; n++ {
			if n == 4 || len(b) < off+6 {
				return decodeTruncated
			}
			off += 4
			et = binary.BigEndian.Uint16(b[off:])
		}
		b = b[off+2:]
	case netpkt.LinkSLL:
		if len(b) < 16 {
			return decodeTruncated
		}
		et, b = binary.BigEndian.Uint16(b[14:]), b[16:]
	case netpkt.LinkSLL2:
		if len(b) < 20 {
			return decodeTruncated
		}
		et, b = binary.BigEndian.Uint16(b), b[20:]
	case netpkt.LinkRaw, netpkt.LinkIPv4, netpkt.LinkIPv6:
		if len(b) == 0 {
			return decodeTruncated
		}
		switch b[0] >> 4 {
		case 4:
			et = netpkt.EtherIPv4
		case 6:
			et = netpkt.EtherIPv6
		default:
			return decodeOther
		}
	default:
		return decodeOther
	}
	switch et {
	case netpkt.EtherIPv4:
		return d.ipv4(b)
	case netpkt.EtherIPv6:
		return d.ipv6(b)
	}
	return decodeOther
}

func (d *decoded) ipv4(b []byte) decodeResult {
	if len(b) < 20 || b[0]>>4 != 4 {
		return decodeTruncated
	}
	ihl := int(b[0]&0x0f) * 4
	total := int(binary.BigEndian.Uint16(b[2:]))
	if ihl < 20 || len(b) < ihl {
		return decodeTruncated
	}
	// The kernel filter may cut the packet: keep what was captured.
	if total >= ihl && total < len(b) {
		b = b[:total]
	}
	d.src = netip.AddrFrom4([4]byte(b[12:16]))
	d.dst = netip.AddrFrom4([4]byte(b[16:20]))
	d.proto = b[9]
	ff := binary.BigEndian.Uint16(b[6:])
	d.fragment = ff&0x2000 != 0 || ff&0x1fff != 0
	if d.fragment {
		return decodeFragment
	}
	return d.transport(b[ihl:])
}

func (d *decoded) ipv6(b []byte) decodeResult {
	if len(b) < 40 || b[0]>>4 != 6 {
		return decodeTruncated
	}
	plen := int(binary.BigEndian.Uint16(b[4:]))
	if 40+plen < len(b) {
		b = b[:40+plen]
	}
	d.src = netip.AddrFrom16([16]byte(b[8:24]))
	d.dst = netip.AddrFrom16([16]byte(b[24:40]))
	next, rest := b[6], b[40:]
	d.fragment = false
	for range 8 {
		switch next {
		case 0, 43, 60:
			if len(rest) < 8 {
				return decodeTruncated
			}
			n := (int(rest[1]) + 1) * 8
			if len(rest) < n {
				return decodeTruncated
			}
			next, rest = rest[0], rest[n:]
			continue
		case 44:
			d.fragment = true
			return decodeFragment
		}
		break
	}
	d.proto = next
	return d.transport(rest)
}

func (d *decoded) transport(b []byte) decodeResult {
	switch d.proto {
	case netpkt.ProtoUDP:
		if len(b) < 8 {
			return decodeTruncated
		}
		d.sport, d.dport = binary.BigEndian.Uint16(b), binary.BigEndian.Uint16(b[2:])
		d.payload = b[8:]
		if l := int(binary.BigEndian.Uint16(b[4:])); l >= 8 && l-8 < len(d.payload) {
			d.payload = d.payload[:l-8]
		}
		return decodeOK
	case netpkt.ProtoTCP:
		if len(b) < 20 {
			return decodeTruncated
		}
		off := int(b[12]>>4) * 4
		if off < 20 || len(b) < off {
			return decodeTruncated
		}
		d.sport, d.dport = binary.BigEndian.Uint16(b), binary.BigEndian.Uint16(b[2:])
		d.tcpSeq = binary.BigEndian.Uint32(b[4:])
		d.tcpFlags = b[13] & 0x07 // FIN, SYN, RST as in stream
		d.payload = b[off:]
		return decodeOK
	}
	return decodeOther
}

// fromNetpkt fills d from a packet the reassembler rebuilt.
func (d *decoded) fromNetpkt(p *netpkt.Packet) decodeResult {
	d.src, d.dst, d.proto, d.fragment = p.IP.Src, p.IP.Dst, p.IP.Proto, false
	switch {
	case p.UDP != nil:
		d.sport, d.dport = p.UDP.SrcPort, p.UDP.DstPort
	case p.TCP != nil:
		d.sport, d.dport = p.TCP.SrcPort, p.TCP.DstPort
		d.tcpSeq, d.tcpFlags = p.TCP.Seq, uint8(p.TCP.Flags&0x07)
	default:
		return decodeOther
	}
	d.payload = p.Payload
	return decodeOK
}
