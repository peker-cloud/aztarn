// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package filter

import (
	"encoding/binary"
	"net/netip"
	"slices"
)

// oob is raised by the reference when it reads past the packet; the
// kernel then drops the packet, as the reference does.
type oob struct{}

type pkt []byte

func (p pkt) u8(off int) uint32 {
	if off < 0 || off+1 > len(p) {
		panic(oob{})
	}
	return uint32(p[off])
}

func (p pkt) u16(off int) uint32 {
	if off < 0 || off+2 > len(p) {
		panic(oob{})
	}
	return uint32(binary.BigEndian.Uint16(p[off:]))
}

func (p pkt) bytes(off, n int) []byte {
	if off < 0 || off+n > len(p) {
		panic(oob{})
	}
	return p[off : off+n]
}

// reference decides what the filter must return for p, written from
// research.md R-02 and R-03 without the generator's code.
func reference(c *Config, p pkt) (keep uint32) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(oob); !ok {
				panic(r)
			}
			keep = 0
		}
	}()
	vlan := uint32(noValue)
	var n int
	var fam int
	switch c.Link {
	case LinkNone:
		switch p.u8(0) >> 4 {
		case 4:
			fam = 4
		case 6:
			fam = 6
		default:
			return 0
		}
	default:
		n = 14
		et := p.u16(12)
		if et == 0x8100 || et == 0x88a8 {
			vlan = p.u16(14) & 0xfff
			n, et = 18, p.u16(16)
			if et == 0x8100 {
				n, et = 22, p.u16(20)
			}
		}
		switch et {
		case 0x0800:
			fam = 4
		case 0x86dd:
			fam = 6
		default:
			return 0
		}
	}
	var proto uint32
	var t int
	frag := false
	if fam == 4 {
		proto = p.u8(n + 9)
		if p.u16(n+6)&0x3fff != 0 {
			frag = true
		} else {
			t = n + int(p.u8(n)&0xf)*4
		}
	} else {
		proto = p.u8(n + 6)
		frag = proto == 44
		t = n + 40
	}
	sport, dport := uint32(noValue), uint32(noValue)
	addr := func(dst bool) netip.Addr {
		if fam == 4 {
			off := n + 12
			if dst {
				off = n + 16
			}
			return netip.AddrFrom4([4]byte(p.bytes(off, 4)))
		}
		off := n + 8
		if dst {
			off = n + 24
		}
		return netip.AddrFrom16([16]byte(p.bytes(off, 16)))
	}
	// prefixMatch compares word by word and stops at the first difference,
	// so it reads exactly the words the kernel reads.
	prefixMatch := func(pr netip.Prefix, dst bool) bool {
		pr = pr.Masked()
		base := n + 12
		if fam == 6 {
			base = n + 8
		}
		if dst {
			base += 4 * (len(pr.Addr().AsSlice()) / 4)
		}
		want := pr.Addr().AsSlice()
		for bits, w := pr.Bits(), 0; bits > 0; w++ {
			k := min(bits, 32)
			mask := ^uint32(0) << (32 - k)
			got := binary.BigEndian.Uint32(p.bytes(base+4*w, 4))
			if got&mask != binary.BigEndian.Uint32(want[4*w:])&mask {
				return false
			}
			bits -= k
		}
		return true
	}
	matches := func(r Rule) bool {
		if r.VLAN != 0 && vlan != uint32(r.VLAN) {
			return false
		}
		if r.Port != 0 && sport != uint32(r.Port) && dport != uint32(r.Port) {
			return false
		}
		if r.Prefix.IsValid() {
			if (fam == 4) != r.Prefix.Addr().Is4() {
				return false
			}
			if !prefixMatch(r.Prefix, false) && !prefixMatch(r.Prefix, true) {
				return false
			}
		}
		return true
	}
	allowed := func() bool {
		for _, r := range c.Exclude {
			if matches(r) {
				return false
			}
		}
		if len(c.Include) == 0 {
			return true
		}
		return slices.ContainsFunc(c.Include, matches)
	}
	if frag {
		if !c.Fragments || !allowed() {
			return 0
		}
		return Full
	}
	sport, dport = p.u16(t), p.u16(t+2)
	in := func(ports []uint16) bool {
		return slices.ContainsFunc(ports, func(x uint16) bool { return uint32(x) == sport || uint32(x) == dport })
	}
	inRange := func() bool {
		for _, port := range []uint32{sport, dport} {
			for _, r := range c.RTPRanges {
				if port >= uint32(r.Lo) && port <= uint32(r.Hi) {
					return true
				}
			}
		}
		return false
	}
	isRTP := false
	switch {
	case proto == 6 && (in(c.SIPPorts) || in(c.WSPorts)):
	case proto == 17 && in(c.SIPPorts):
	case proto == 17 && inRange():
		isRTP = true
	default:
		return 0
	}
	if !allowed() {
		return 0
	}
	if !isRTP {
		return Full
	}
	u := t + 8
	b0 := p.u8(u)
	if b0>>6 != 2 { // also STUN and DTLS
		return 0
	}
	if b1 := p.u8(u + 1); b1 >= 192 && b1 <= 223 {
		return Full // RTCP
	}
	hasFam := slices.ContainsFunc(c.FullLength, func(e Endpoint) bool { return e.Addr.Unmap().Is4() == (fam == 4) })
	if hasFam {
		dst := addr(true)
		for _, e := range c.FullLength {
			if e.Addr.Unmap() == dst && uint32(e.Port) == dport {
				return Full
			}
		}
	}
	hdr := 12 + 4*int(b0&0xf)
	if b0&0x10 != 0 {
		hdr += 4 + 4*int(p.u16(u+hdr+2))
	}
	return uint32(u + min(hdr, c.MaxRTPHeader))
}
