// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netpkt

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Encode serializes p, recomputing the IPv4 total length and header
// checksum, the IPv6 payload length, the UDP length and the UDP or TCP
// checksum. For a fragment, the payload is written as is and only the IP
// header is recomputed. The link header in p.Link is reused unchanged.
func Encode(p *Packet) ([]byte, error) {
	var l4 []byte
	switch {
	case p.IP.Fragment:
		l4 = p.Payload
	case p.UDP != nil:
		l4 = make([]byte, 8, 8+len(p.Payload))
		binary.BigEndian.PutUint16(l4, p.UDP.SrcPort)
		binary.BigEndian.PutUint16(l4[2:], p.UDP.DstPort)
		if 8+len(p.Payload) > 0xffff {
			return nil, errors.New("netpkt: UDP datagram too large")
		}
		binary.BigEndian.PutUint16(l4[4:], uint16(8+len(p.Payload)))
		l4 = append(l4, p.Payload...)
		binary.BigEndian.PutUint16(l4[6:], TransportChecksum(p.IP.Src, p.IP.Dst, ProtoUDP, l4))
	case p.TCP != nil:
		t := p.TCP
		if len(t.Options)%4 != 0 || len(t.Options) > 40 {
			return nil, fmt.Errorf("netpkt: TCP options of %d bytes", len(t.Options))
		}
		hl := 20 + len(t.Options)
		l4 = make([]byte, hl, hl+len(p.Payload))
		binary.BigEndian.PutUint16(l4, t.SrcPort)
		binary.BigEndian.PutUint16(l4[2:], t.DstPort)
		binary.BigEndian.PutUint32(l4[4:], t.Seq)
		binary.BigEndian.PutUint32(l4[8:], t.Ack)
		binary.BigEndian.PutUint16(l4[12:], uint16(hl/4)<<12|t.Flags&0x01ff)
		binary.BigEndian.PutUint16(l4[14:], t.Window)
		binary.BigEndian.PutUint16(l4[18:], t.Urgent)
		copy(l4[20:], t.Options)
		l4 = append(l4, p.Payload...)
		binary.BigEndian.PutUint16(l4[16:], TransportChecksum(p.IP.Src, p.IP.Dst, ProtoTCP, l4))
	default:
		l4 = p.Payload
	}
	var ip []byte
	switch p.IP.Version {
	case 4:
		if !p.IP.Src.Is4() || !p.IP.Dst.Is4() {
			return nil, errors.New("netpkt: IPv4 packet with non-IPv4 addresses")
		}
		if len(p.IP.Options)%4 != 0 || len(p.IP.Options) > 40 {
			return nil, fmt.Errorf("netpkt: IPv4 options of %d bytes", len(p.IP.Options))
		}
		hl := 20 + len(p.IP.Options)
		total := hl + len(l4)
		if total > 0xffff {
			return nil, errors.New("netpkt: IPv4 packet too large")
		}
		ip = make([]byte, hl, total)
		ip[0] = 0x40 | byte(hl/4)
		ip[1] = p.IP.TOS
		binary.BigEndian.PutUint16(ip[2:], uint16(total))
		binary.BigEndian.PutUint16(ip[4:], p.IP.ID)
		ff := p.IP.FragOffset & 0x1fff
		if p.IP.DontFragment {
			ff |= 0x4000
		}
		if p.IP.MoreFragments {
			ff |= 0x2000
		}
		binary.BigEndian.PutUint16(ip[6:], ff)
		ip[8] = p.IP.TTL
		ip[9] = p.IP.Proto
		s, d := p.IP.Src.As4(), p.IP.Dst.As4()
		copy(ip[12:], s[:])
		copy(ip[16:], d[:])
		copy(ip[20:], p.IP.Options)
		binary.BigEndian.PutUint16(ip[10:], Checksum(ip))
	case 6:
		if !p.IP.Src.Is6() || !p.IP.Dst.Is6() {
			return nil, errors.New("netpkt: IPv6 packet with non-IPv6 addresses")
		}
		plen := len(p.IP.Extensions) + len(l4)
		if plen > 0xffff {
			return nil, errors.New("netpkt: IPv6 payload too large")
		}
		ip = make([]byte, 40, 40+plen)
		binary.BigEndian.PutUint32(ip, 6<<28|uint32(p.IP.TOS)<<20|p.IP.FlowLabel&0xfffff)
		binary.BigEndian.PutUint16(ip[4:], uint16(plen))
		next := p.IP.Proto
		if len(p.IP.Extensions) > 0 {
			next = p.IP.NextHeader
		}
		ip[6] = next
		ip[7] = p.IP.TTL
		s, d := p.IP.Src.As16(), p.IP.Dst.As16()
		copy(ip[8:], s[:])
		copy(ip[24:], d[:])
		ip = append(ip, p.IP.Extensions...)
	default:
		return nil, fmt.Errorf("netpkt: IP version %d", p.IP.Version)
	}
	out := make([]byte, 0, len(p.Link)+len(ip)+len(l4))
	out = append(out, p.Link...)
	out = append(out, ip...)
	return append(out, l4...), nil
}
