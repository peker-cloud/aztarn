// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package anonymize pseudonymizes captures for golden cases and bug
// reports (spec 012 FR-003, R-09): two passes, discovery then rewrite, with
// a one-to-one mapping into documentation ranges, followed by verification
// that no original survives (SC-005).
package anonymize

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/netpkt"
	"github.com/peker-cloud/aztarn/internal/pcapio"
)

// Epoch is where --time-shift=epoch puts the first packet.
var Epoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// Options are the flags of `aztarn anonymize` (contracts/cli.md).
type Options struct {
	Input, Output   string
	RTPPayload      string // zero, drop, keep
	TimeShift       string // epoch, none
	ScrubAgents     bool
	MappingOut      string
	MappingIn       string
	IdentifiersFile string
	Verify          bool
	MaxIPv4         int
	ReportPath      string
	ToolVersion     string
}

// Defaults returns the default options.
func Defaults() Options {
	return Options{RTPPayload: "zero", TimeShift: "epoch", Verify: true, MaxIPv4: MaxIPv4, ToolVersion: "dev"}
}

// Comment is the section header comment of the output.
func (o Options) Comment() string {
	return fmt.Sprintf("anonymized by aztarn %s; options=rtp_payload=%s,time_shift=%s,scrub_agents=%t",
		o.ToolVersion, o.RTPPayload, o.TimeShift, o.ScrubAgents)
}

// record is one input packet and its output frame.
type record struct {
	pkt  *pcapio.Packet
	dec  *netpkt.Packet
	out  []byte
	keep bool
}

// Run anonymizes opts.Input into opts.Output. Errors carry the codes of the
// contract: AZ-2110 (exit 2), AZ-2120 (3), AZ-2121 (4), AZ-2122 (5).
func Run(opts Options) (*Report, error) {
	if opts.MaxIPv4 <= 0 || opts.MaxIPv4 > MaxIPv4 {
		opts.MaxIPv4 = MaxIPv4
	}
	if opts.MappingOut != "" {
		if repo := GitWorkingTree(opts.MappingOut); repo != "" {
			return nil, errcode.New(errcode.AnonMappingInRepo, repo)
		}
	}
	ifaces, recs, err := readCapture(opts.Input)
	if err != nil {
		return nil, errcode.Wrap(errcode.InputUnparseable, err, opts.Input)
	}

	m := NewMapping()
	if opts.MappingIn != "" {
		if m, err = LoadMapping(opts.MappingIn); err != nil {
			return nil, err
		}
	}
	m.maxIPv4 = opts.MaxIPv4

	// Pass 1: discovery, then the --identifiers lines (discovered kinds win).
	media := map[netip.AddrPort]bool{}
	d := &discoverer{m: m, media: media}
	walk(recs, func(idx int, p *netpkt.Packet, _ []int) { d.packet(idx, p) })
	if opts.IdentifiersFile != "" {
		if err := observeIdentifiers(m, opts.IdentifiersFile); err != nil {
			return nil, err
		}
	}
	if err := m.Allocate(); err != nil {
		return nil, err
	}

	// Pass 2: rewrite.
	rep := &Report{RTPPayload: opts.RTPPayload, TimeShift: opts.TimeShift, Packets: len(recs)}
	var shift time.Duration
	if opts.TimeShift == "epoch" && len(recs) > 0 {
		shift = Epoch.Sub(recs[0].pkt.Time)
	}
	rw := newRewriter(m, opts, media, shift, rep)
	walk(recs, func(idx int, p *netpkt.Packet, frags []int) {
		rw.packet(p)
		if frags == nil {
			b, err := netpkt.Encode(p)
			if err == nil {
				recs[idx].out, recs[idx].keep = b, true
			}
			return
		}
		refragment(recs, p, frags)
		rep.FragmentsRebuilt++
	})
	for i := range recs {
		r := &recs[i]
		if r.keep || r.dec == nil || !r.dec.IP.Fragment || r.out != nil {
			continue
		}
		// A fragment whose datagram never completed: addresses only.
		r.dec.IP.Src, r.dec.IP.Dst = rw.ip(r.dec.IP.Src), rw.ip(r.dec.IP.Dst)
		if b, err := netpkt.Encode(r.dec); err == nil {
			r.out, r.keep = b, true
		}
	}

	if err := writeCapture(opts, ifaces, recs, shift, rep); err != nil {
		return nil, err
	}
	if opts.MappingOut != "" {
		if err := m.Save(opts.MappingOut); err != nil {
			os.Remove(opts.Output)
			return nil, err
		}
	}
	rep.Identifiers = map[string]int{}
	for k, n := range m.CountsSeen() {
		rep.Identifiers[string(k)] = n
	}
	if opts.Verify {
		survivors, err := Verify(opts.Output, m)
		if err != nil {
			os.Remove(opts.Output)
			return nil, err
		}
		if survivors.Total() > 0 {
			os.Remove(opts.Output)
			rep.Survivors = survivors
			return rep, errcode.New(errcode.AnonSurvivors, survivors.Total())
		}
		rep.Verified = true
	}
	if opts.ReportPath != "" {
		if err := rep.Write(opts.ReportPath); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

func readCapture(path string) ([]pcapio.Interface, []record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	r, err := pcapio.NewReader(bufio.NewReader(f))
	if err != nil {
		return nil, nil, err
	}
	var recs []record
	for {
		p, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		// The reader reuses its packet and buffer: keep copies.
		cp := *p
		cp.Data = bytes.Clone(p.Data)
		cp.Comments = nil
		rec := record{pkt: &cp}
		if dec, err := netpkt.Decode(r.Interfaces()[cp.Interface].LinkType, cp.Data); err == nil {
			rec.dec = dec
		}
		recs = append(recs, rec)
	}
	return r.Interfaces(), recs, nil
}

// walk calls fn for every complete packet: each decoded non-fragment, and
// each IPv4 datagram once its last fragment arrives (idx is that fragment,
// frags the record indices of all its fragments).
func walk(recs []record, fn func(idx int, p *netpkt.Packet, frags []int)) {
	type fk struct {
		src, dst netip.Addr
		proto    uint8
		id       uint16
	}
	reasm := netpkt.NewReassembler(256)
	groups := map[fk][]int{}
	for i := range recs {
		dec := recs[i].dec
		if dec == nil {
			continue
		}
		if !dec.IP.Fragment {
			c := *dec
			if c.UDP != nil {
				u := *c.UDP
				c.UDP = &u
			}
			if c.TCP != nil {
				tc := *c.TCP
				c.TCP = &tc
			}
			fn(i, &c, nil)
			continue
		}
		if dec.IP.Version != 4 {
			continue
		}
		k := fk{dec.IP.Src, dec.IP.Dst, dec.IP.Proto, dec.IP.ID}
		groups[k] = append(groups[k], i)
		whole, err := reasm.Add(dec)
		if err != nil {
			delete(groups, k)
			continue
		}
		if whole != nil {
			fn(i, whole, groups[k])
			delete(groups, k)
		}
	}
}

// refragment splits a rewritten datagram at the original fragment sizes
// and stores one frame per original fragment record.
func refragment(recs []record, whole *netpkt.Packet, frags []int) {
	enc, err := netpkt.Encode(whole)
	if err != nil {
		return
	}
	l4 := enc[len(whole.Link)+20+len(whole.IP.Options):]
	sort.SliceStable(frags, func(a, b int) bool {
		return recs[frags[a]].dec.IP.FragOffset < recs[frags[b]].dec.IP.FragOffset
	})
	off := 0
	for n, idx := range frags {
		orig := recs[idx].dec
		size := len(orig.Payload)
		last := n == len(frags)-1
		if last || off+size > len(l4) {
			size = len(l4) - off
			last = true
		}
		f := *orig
		f.IP.Src, f.IP.Dst = whole.IP.Src, whole.IP.Dst
		f.IP.FragOffset = uint16(off / 8)
		f.IP.MoreFragments = !last
		f.IP.Fragment = true
		f.Payload = l4[off : off+size]
		if b, err := netpkt.Encode(&f); err == nil {
			recs[idx].out, recs[idx].keep = b, true
		}
		off += size
		if last {
			for _, rest := range frags[n+1:] {
				recs[rest].keep = false // the datagram became shorter
			}
			break
		}
	}
}

func writeCapture(opts Options, ifaces []pcapio.Interface, recs []record, shift time.Duration, rep *Report) error {
	f, err := os.Create(opts.Output)
	if err != nil {
		return err
	}
	w, err := pcapio.NewWriter(f, pcapio.WriterOptions{Comments: []string{opts.Comment()}})
	if err != nil {
		f.Close()
		return err
	}
	maxLen := 0
	for _, r := range recs {
		maxLen = max(maxLen, len(r.out))
	}
	for _, ifc := range ifaces {
		snap := ifc.SnapLen
		if snap != 0 && int(snap) < maxLen {
			snap = 262144
		}
		if _, err := w.AddInterface(pcapio.Interface{LinkType: ifc.LinkType, SnapLen: snap, Name: ifc.Name}); err != nil {
			f.Close()
			return err
		}
	}
	for _, r := range recs {
		if !r.keep {
			rep.FramesDropped++
			continue
		}
		if !bytes.Equal(r.out, r.pkt.Data) || shift != 0 {
			rep.PacketsRewritten++
		}
		orig := len(r.out)
		if r.pkt.OrigLen > len(r.pkt.Data) {
			orig += r.pkt.OrigLen - len(r.pkt.Data)
		}
		if err := w.WritePacket(&pcapio.Packet{Interface: r.pkt.Interface, Time: r.pkt.Time.Add(shift), Data: r.out, OrigLen: orig}); err != nil {
			f.Close()
			return err
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// observeIdentifiers reads --identifiers: one literal per line; empty lines
// and lines starting with # are ignored.
func observeIdentifiers(m *Mapping, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for line := range strings.Lines(string(b)) {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		k := classifyLiteral(s)
		if i, ok := m.index[key(k, s)]; ok {
			k = m.Entries[i].Kind
		} else if i, ok := m.pendIdx[key(k, s)]; ok {
			k = m.pending[i].kind
		}
		m.observe(k, s, styleOther, -1)
		m.forced[key(k, s)] = true
	}
	return nil
}

// classifyLiteral guesses the kind of an --identifiers line.
func classifyLiteral(s string) Kind {
	if a, err := netip.ParseAddr(s); err == nil {
		if a.Is4() {
			return KindIPv4
		}
		return KindIPv6
	}
	if userKind(s) == KindNumber {
		return KindNumber
	}
	if isHostname(s) && strings.Contains(s, ".") {
		return KindDomain
	}
	return KindToken
}

// discoverer is the first pass.
type discoverer struct {
	m     *Mapping
	media map[netip.AddrPort]bool
}

func (d *discoverer) spans(idx int, b []byte, spans []span) {
	for _, s := range spans {
		if s.agent || s.end > len(b) {
			continue
		}
		d.m.observe(s.kind, string(b[s.start:s.end]), s.style, idx)
	}
}

func (d *discoverer) ip(idx int, a netip.Addr) {
	a = a.Unmap()
	if a.Is4() {
		d.m.observe(KindIPv4, a.String(), "", idx)
	} else {
		d.m.observe(KindIPv6, a.String(), "", idx)
	}
}

func (d *discoverer) packet(idx int, p *netpkt.Packet) {
	d.ip(idx, p.IP.Src)
	d.ip(idx, p.IP.Dst)
	pl := p.Payload
	switch {
	case p.UDP != nil && isHEP(pl), p.TCP != nil && bytes.HasPrefix(pl, []byte("HEP3")):
		d.hepStream(idx, pl)
	case isSIPStart(pl):
		d.sip(idx, pl)
	case p.UDP != nil && isRTCP(pl):
		d.rtcp(idx, pl)
	}
}

func (d *discoverer) sip(idx int, b []byte) {
	msgs, _ := splitSIP(b)
	for _, m := range msgs {
		msg := b[m[0]:m[1]]
		d.spans(idx, msg, sipSpans(msg, func(ap netip.AddrPort) { d.media[ap] = true }))
	}
}

func (d *discoverer) rtcp(idx int, b []byte) {
	rtcpPackets(b, func(pkt []byte) {
		if pkt[1] != 202 {
			return
		}
		chunks, ok := parseSDES(pkt)
		if !ok {
			return
		}
		for _, c := range chunks {
			for _, it := range c.items {
				d.spans(idx, it.text, sdesSpans(it.typ, it.text))
			}
		}
	})
}

func (d *discoverer) hepStream(idx int, b []byte) {
	one := func(pkt []byte) {
		h, err := hep.Decode(pkt)
		if err != nil {
			return
		}
		if h.Src.IsValid() {
			d.ip(idx, h.Src)
		}
		if h.Dst.IsValid() {
			d.ip(idx, h.Dst)
		}
		switch {
		case isSIPStart(h.Payload):
			d.sip(idx, h.Payload)
		case h.Type == hep.TypeRTCP || isRTCP(h.Payload):
			d.rtcp(idx, h.Payload)
		}
		if h.AuthKey != "" {
			d.m.observe(KindToken, h.AuthKey, "", idx)
		}
		if h.NodeName != "" {
			d.m.observe(KindToken, h.NodeName, "", idx)
		}
		cid := []byte(h.CorrelationID)
		d.spans(idx, cid, callIDSpans(cid))
	}
	if !bytes.HasPrefix(b, []byte("HEP3")) {
		one(b)
		return
	}
	for pos := 0; pos+6 <= len(b) && bytes.HasPrefix(b[pos:], []byte("HEP3")); {
		l := int(b[pos+4])<<8 | int(b[pos+5])
		if l < 6 || pos+l > len(b) {
			return
		}
		one(b[pos : pos+l])
		pos += l
	}
}
