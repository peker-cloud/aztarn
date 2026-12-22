// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package filter

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"golang.org/x/net/bpf"
)

// Full is the length returned for packets kept whole.
const Full = 262144

// MaxInstructions is the kernel's limit on a classic BPF program
// (BPF_MAXINSNS).
const MaxInstructions = 4096

// Link is the link layer of an interface.
type Link uint8

// Link layers. Loopback uses LinkEthernet (Linux loopback carries a
// zeroed Ethernet header); tun and other ARPHRD_NONE interfaces use
// LinkNone.
const (
	LinkEthernet Link = iota
	LinkNone
)

// PortRange is an inclusive range of UDP ports.
type PortRange struct{ Lo, Hi uint16 }

// Rule is a structured include or exclude rule. Zero fields match
// anything; set fields must all match. A rule with a port never matches
// an IP fragment, whose ports are unknown.
type Rule struct {
	Prefix netip.Prefix // source or destination address
	Port   uint16       // source or destination port
	VLAN   uint16       // VLAN ID of the outer tag
}

// Endpoint is a media endpoint (address and UDP port).
type Endpoint struct {
	Addr netip.Addr
	Port uint16
}

// Config is the input of Compile.
type Config struct {
	Link         Link
	SIPPorts     []uint16 // UDP and TCP, full length
	WSPorts      []uint16 // TCP, full length
	RTPRanges    []PortRange
	MaxRTPHeader int  // RTP header bytes kept (12–1500)
	Fragments    bool // keep IP fragments whole
	Include      []Rule
	Exclude      []Rule
	// FullLength lists media endpoints whose RTP is returned whole when
	// they are the destination of a packet (R-03).
	FullLength []Endpoint
	// VLANMetadata also matches VLAN rules against a tag that the NIC
	// moved out of the packet. The kernel supports it; the x/net/bpf
	// interpreter used in tests does not.
	VLANMetadata bool
}

// Scratch memory slots.
const (
	mNet     = iota // network header offset
	mTrans          // transport header offset
	mVLAN           // VLAN ID in the data, or noValue
	mFamily         // 4 or 6
	mPayload        // UDP payload offset
	mProto          // IP protocol
	mHdr            // RTP header length being computed
	_
	mSport // source port, or noValue for fragments
	mDport // destination port, or noValue for fragments
	mAddr0 // destination address words, for the full-length set
	mAddr1
	mAddr2
	mAddr3
)

const noValue = 0x10000

// Labels shared by the whole program.
const (
	lFull = "full"
	lDrop = "drop"
)

var errNoTraffic = errors.New("filter: no SIP ports and no RTP ranges")

// Compile generates the classic BPF program for c (research.md R-02). It
// returns the number of bytes to keep for each packet, or 0 to drop it.
func Compile(c *Config) ([]bpf.Instruction, error) {
	if len(c.SIPPorts)+len(c.WSPorts)+len(c.RTPRanges) == 0 {
		return nil, errNoTraffic
	}
	if c.MaxRTPHeader < 12 || c.MaxRTPHeader > 1500 {
		return nil, fmt.Errorf("filter: max RTP header %d is outside 12–1500", c.MaxRTPHeader)
	}
	g := &gen{c: c}
	g.link()
	g.ip()
	g.frag()
	g.ports()
	g.rtp()
	a := &g.a
	a.label(lFull)
	a.emit(bpf.RetConstant{Val: Full})
	a.label(lDrop)
	a.emit(bpf.RetConstant{Val: 0})
	prog, err := a.assemble()
	if err != nil {
		return nil, err
	}
	if len(prog) > MaxInstructions {
		return nil, fmt.Errorf("filter: %d instructions, the kernel accepts %d", len(prog), MaxInstructions)
	}
	return prog, nil
}

type gen struct {
	c *Config
	a asm
}

func ld(slot int) bpf.Instruction  { return bpf.LoadScratch{Dst: bpf.RegA, N: slot} }
func ldx(slot int) bpf.Instruction { return bpf.LoadScratch{Dst: bpf.RegX, N: slot} }
func st(slot int) bpf.Instruction  { return bpf.StoreScratch{Src: bpf.RegA, N: slot} }
func imm(v uint32) bpf.Instruction { return bpf.LoadConstant{Dst: bpf.RegA, Val: v} }
func abs(off, size uint32) bpf.Instruction {
	return bpf.LoadAbsolute{Off: off, Size: int(size)}
}

func ind(off, size uint32) bpf.Instruction {
	return bpf.LoadIndirect{Off: off, Size: int(size)}
}
func alu(op bpf.ALUOp, v uint32) bpf.Instruction { return bpf.ALUOpConstant{Op: op, Val: v} }

// link finds the network header and the outer VLAN ID, and jumps to ip4
// or ip6 with the network offset in mNet.
func (g *gen) link() {
	a := &g.a
	a.emit(imm(noValue), st(mVLAN))
	if g.c.Link == LinkNone {
		a.emit(imm(0), st(mNet), abs(0, 1), alu(bpf.ALUOpShiftRight, 4))
		a.jmp(bpf.JumpEqual, 4, "ip4", "")
		a.jmp(bpf.JumpEqual, 6, "ip6", lDrop)
		return
	}
	a.emit(imm(14), st(mNet), abs(12, 2))
	a.jmp(bpf.JumpEqual, 0x8100, "vlan1", "")
	a.jmp(bpf.JumpEqual, 0x88a8, "vlan1", "ethertype")
	a.label("vlan1")
	a.emit(abs(14, 2), alu(bpf.ALUOpAnd, 0xfff), st(mVLAN), imm(18), st(mNet), abs(16, 2))
	a.jmp(bpf.JumpEqual, 0x8100, "", "ethertype")
	a.emit(imm(22), st(mNet), abs(20, 2))
	a.label("ethertype")
	a.jmp(bpf.JumpEqual, 0x0800, "ip4", "")
	a.jmp(bpf.JumpEqual, 0x86dd, "ip6", lDrop)
}

// ip reads the protocol and the transport offset; fragments go to frag.
func (g *gen) ip() {
	a := &g.a
	a.label("ip4")
	a.emit(imm(4), st(mFamily), ldx(mNet), ind(9, 1), st(mProto), ind(6, 2))
	a.jmp(bpf.JumpBitsSet, 0x3fff, "frag", "")
	a.emit(ind(0, 1), alu(bpf.ALUOpAnd, 0xf), alu(bpf.ALUOpShiftLeft, 2),
		bpf.ALUOpX{Op: bpf.ALUOpAdd}, st(mTrans))
	a.ja("l4")
	a.label("ip6")
	a.emit(imm(6), st(mFamily), ldx(mNet), ind(6, 1))
	a.jmp(bpf.JumpEqual, 44, "frag", "")
	a.emit(st(mProto), ld(mNet), alu(bpf.ALUOpAdd, 40), st(mTrans))
	a.ja("l4")
}

// frag keeps fragments whole when configured; their ports are unknown.
func (g *gen) frag() {
	a := &g.a
	a.label("frag")
	if !g.c.Fragments {
		a.ja(lDrop)
		return
	}
	a.emit(imm(noValue), st(mSport), st(mDport))
	g.rules(lFull)
}

// ports classifies by protocol and port: SIP and WebSocket are kept
// whole, RTP ranges go on to rtp, the rest is dropped.
func (g *gen) ports() {
	a := &g.a
	a.label("l4")
	a.emit(ldx(mTrans), ind(0, 2), st(mSport), ind(2, 2), st(mDport), ld(mProto))
	a.jmp(bpf.JumpEqual, 17, "udp", "")
	a.jmp(bpf.JumpEqual, 6, "", lDrop)
	// TCP
	g.portSet(slices.Concat(g.c.SIPPorts, g.c.WSPorts), "sip")
	a.ja(lDrop)
	a.label("udp")
	g.portSet(g.c.SIPPorts, "sip")
	for _, slot := range []int{mSport, mDport} {
		if len(g.c.RTPRanges) > 0 {
			a.emit(ld(slot))
		}
		for _, r := range g.c.RTPRanges {
			next := a.fresh("range")
			a.jmp(bpf.JumpGreaterOrEqual, uint32(r.Lo), "", next)
			a.jmp(bpf.JumpGreaterThan, uint32(r.Hi), next, "rtp")
			a.label(next)
		}
	}
	a.ja(lDrop)
	a.label("sip")
	g.rules(lFull)
}

// portSet jumps to target when the source or destination port is in ps.
func (g *gen) portSet(ps []uint16, target string) {
	if len(ps) == 0 {
		return
	}
	a := &g.a
	for _, slot := range []int{mSport, mDport} {
		a.emit(ld(slot))
		for _, p := range ps {
			a.jmp(bpf.JumpEqual, uint32(p), target, "")
		}
	}
}

// rules drops excluded packets and packets that match no include rule,
// then jumps to pass.
func (g *gen) rules(pass string) {
	a := &g.a
	for _, r := range g.c.Exclude {
		next := a.fresh("exclude")
		g.match(r, lDrop, next)
		a.label(next)
	}
	if len(g.c.Include) == 0 {
		a.ja(pass)
		return
	}
	for _, r := range g.c.Include {
		next := a.fresh("include")
		g.match(r, pass, next)
		a.label(next)
	}
	a.ja(lDrop)
}

// match jumps to ok when the packet matches r and to fail otherwise.
func (g *gen) match(r Rule, ok, fail string) {
	a := &g.a
	if r.VLAN != 0 {
		next := a.fresh("vlanok")
		a.emit(ld(mVLAN))
		if g.c.VLANMetadata {
			meta := a.fresh("vlanmeta")
			a.jmp(bpf.JumpEqual, uint32(r.VLAN), next, meta)
			a.label(meta)
			a.emit(bpf.LoadExtension{Num: bpf.ExtVLANTagPresent})
			a.jmp(bpf.JumpEqual, 0, fail, "")
			a.emit(bpf.LoadExtension{Num: bpf.ExtVLANTag}, alu(bpf.ALUOpAnd, 0xfff))
		}
		a.jmp(bpf.JumpEqual, uint32(r.VLAN), next, fail)
		a.label(next)
	}
	if r.Port != 0 {
		next := a.fresh("portok")
		a.emit(ld(mSport))
		a.jmp(bpf.JumpEqual, uint32(r.Port), next, "")
		a.emit(ld(mDport))
		a.jmp(bpf.JumpEqual, uint32(r.Port), next, fail)
		a.label(next)
	}
	if r.Prefix.IsValid() {
		p := r.Prefix.Masked()
		fam, srcOff, dstOff := uint32(4), uint32(12), uint32(16)
		if p.Addr().Is6() {
			fam, srcOff, dstOff = 6, 8, 24
		}
		next := a.fresh("addrok")
		a.emit(ld(mFamily))
		a.jmp(bpf.JumpEqual, fam, "", fail)
		a.emit(ldx(mNet))
		trySrc := a.fresh("dst")
		g.prefix(p, srcOff, next, trySrc)
		a.label(trySrc)
		g.prefix(p, dstOff, next, fail)
		a.label(next)
	}
	a.ja(ok)
}

// prefix compares the address at X+off with p, one 32-bit word at a time.
func (g *gen) prefix(p netip.Prefix, off uint32, ok, fail string) {
	a := &g.a
	b := p.Addr().AsSlice()
	bits := p.Bits()
	for w := 0; bits > 0; w++ {
		n := min(bits, 32)
		mask := ^uint32(0) << (32 - n)
		val := (uint32(b[4*w])<<24 | uint32(b[4*w+1])<<16 | uint32(b[4*w+2])<<8 | uint32(b[4*w+3])) & mask
		a.emit(ind(off+uint32(4*w), 4))
		if mask != ^uint32(0) {
			a.emit(alu(bpf.ALUOpAnd, mask))
		}
		a.jmp(bpf.JumpEqual, val, "", fail)
		bits -= n
	}
	a.ja(ok)
}

// rtp applies the rules, keeps RTCP and full-length endpoints whole, and
// returns the RTP header length capped by MaxRTPHeader. The version
// check also drops STUN (first byte 0–3) and DTLS (20–63).
func (g *gen) rtp() {
	a := &g.a
	a.label("rtp")
	g.rules("rtpbody")
	a.label("rtpbody")
	a.emit(ld(mTrans), alu(bpf.ALUOpAdd, 8), st(mPayload), bpf.TAX{}, ind(0, 1), alu(bpf.ALUOpShiftRight, 6))
	a.jmp(bpf.JumpEqual, 2, "", lDrop)
	a.emit(ind(1, 1))
	a.jmp(bpf.JumpGreaterOrEqual, 192, "", "notrtcp")
	a.jmp(bpf.JumpGreaterThan, 223, "notrtcp", lFull)
	a.label("notrtcp")
	g.fullLength("trunc")
	a.label("trunc")
	a.emit(ldx(mPayload), ind(0, 1), alu(bpf.ALUOpAnd, 0xf), alu(bpf.ALUOpShiftLeft, 2), alu(bpf.ALUOpAdd, 12), st(mHdr), ind(0, 1))
	a.jmp(bpf.JumpBitsSet, 0x10, "", "cap")
	// Extension: 4 bytes of header plus its length in 32-bit words.
	a.emit(ld(mHdr), bpf.ALUOpX{Op: bpf.ALUOpAdd}, bpf.TAX{}, ind(2, 2), alu(bpf.ALUOpShiftLeft, 2), alu(bpf.ALUOpAdd, 4),
		bpf.TAX{}, ld(mHdr), bpf.ALUOpX{Op: bpf.ALUOpAdd}, st(mHdr))
	a.label("cap")
	a.emit(ld(mHdr))
	a.jmp(bpf.JumpGreaterThan, uint32(g.c.MaxRTPHeader), "", "sum")
	a.emit(imm(uint32(g.c.MaxRTPHeader)))
	a.label("sum")
	a.emit(ldx(mPayload), bpf.ALUOpX{Op: bpf.ALUOpAdd}, bpf.RetA{})
}

// fullLength emits one balanced tree over the destination port per
// address family, with the destination addresses at the leaves (R-03).
// Hits jump to lFull, misses to miss.
func (g *gen) fullLength(miss string) {
	v4, v6 := group(g.c.FullLength)
	if len(v4) == 0 && len(v6) == 0 {
		return
	}
	a := &g.a
	a.emit(ld(mFamily))
	if len(v4) > 0 {
		a.jmp(bpf.JumpEqual, 4, "fl4", "")
	}
	if len(v6) > 0 {
		a.jmp(bpf.JumpEqual, 6, "fl6", "")
	}
	a.ja(miss)
	if len(v4) > 0 {
		a.label("fl4")
		a.emit(ldx(mNet), ind(16, 4), st(mAddr0), ld(mDport))
		g.tree(v4, miss)
	}
	if len(v6) > 0 {
		a.label("fl6")
		a.emit(ldx(mNet))
		for w := range 4 {
			a.emit(ind(uint32(24+4*w), 4), st(mAddr0+w))
		}
		a.emit(ld(mDport))
		g.tree(v6, miss)
	}
}

type portAddrs struct {
	port  uint16
	addrs []netip.Addr
}

// group splits endpoints by family and groups them by port, sorted.
func group(eps []Endpoint) (v4, v6 []portAddrs) {
	add := func(list []portAddrs, e Endpoint) []portAddrs {
		i, found := slices.BinarySearchFunc(list, e.Port, func(p portAddrs, port uint16) int { return cmp.Compare(p.port, port) })
		if !found {
			list = slices.Insert(list, i, portAddrs{port: e.Port})
		}
		if !slices.Contains(list[i].addrs, e.Addr) {
			list[i].addrs = append(list[i].addrs, e.Addr)
		}
		return list
	}
	for _, e := range eps {
		e.Addr = e.Addr.Unmap()
		switch {
		case e.Addr.Is4():
			v4 = add(v4, e)
		case e.Addr.Is6():
			v6 = add(v6, e)
		}
	}
	return v4, v6
}

// tree emits a binary search over the port in A. Each leaf compares the
// port, then the addresses announced on it, right where the search ends.
func (g *gen) tree(nodes []portAddrs, miss string) {
	a := &g.a
	var build func(lo, hi int)
	build = func(lo, hi int) {
		if lo == hi {
			g.leaf(nodes[lo], miss)
			return
		}
		mid := (lo + hi) / 2
		right := a.fresh("right")
		a.jmp(bpf.JumpGreaterThan, uint32(nodes[mid].port), right, "")
		build(lo, mid)
		a.label(right)
		build(mid+1, hi)
	}
	build(0, len(nodes)-1)
}

func (g *gen) leaf(n portAddrs, miss string) {
	a := &g.a
	a.jmp(bpf.JumpEqual, uint32(n.port), "", miss)
	for j, addr := range n.addrs {
		next := miss
		if j < len(n.addrs)-1 {
			next = a.fresh("addr")
		}
		b := addr.AsSlice()
		words := len(b) / 4
		for w := range words {
			word := uint32(b[4*w])<<24 | uint32(b[4*w+1])<<16 | uint32(b[4*w+2])<<8 | uint32(b[4*w+3])
			a.emit(ld(mAddr0 + w))
			if w == words-1 {
				a.jmp(bpf.JumpEqual, word, lFull, next)
			} else {
				a.jmp(bpf.JumpEqual, word, "", next)
			}
		}
		if next != miss {
			a.label(next)
		}
	}
}

// Assemble converts a program to the raw form attached with
// SO_ATTACH_FILTER.
func Assemble(prog []bpf.Instruction) ([]bpf.RawInstruction, error) {
	return bpf.Assemble(prog)
}
