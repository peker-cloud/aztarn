// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package anonymize

import (
	"bytes"
	"net/netip"
	"os"

	"github.com/peker-cloud/aztarn/internal/hep"
	"github.com/peker-cloud/aztarn/internal/netpkt"
)

// Survivors counts, per kind, the originals found in an output. It never
// holds the originals themselves.
type Survivors map[Kind]int

// Total is the number of surviving originals.
func (s Survivors) Total() int {
	n := 0
	for _, v := range s {
		n += v
	}
	return n
}

// Verify scans an anonymized capture for every original of m (R-09
// verification): the bytes of the file for the text forms of values that
// the literal pass covers, and the decoded packets (addresses, SIP, SDP,
// RTCP SDES and HEP fields) for the rest.
func Verify(path string, m *Mapping) (Survivors, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	found := map[int]bool{}

	lp := &literal{}
	for i, e := range m.Entries {
		if !literalEligible(e.Kind, e.Original, m.forced[key(e.Kind, e.Original)]) {
			continue
		}
		for _, f := range textForms(e.Kind, e.Original, true) {
			lp.add(f, "", i)
		}
	}
	lp.sort()
	for i := 0; i < len(raw); i++ {
		if p := lp.match(raw, i, len(raw)); p != nil {
			found[p.id] = true
		}
	}

	_, recs, err := readCapture(path)
	if err != nil {
		return nil, err
	}
	check := func(k Kind, s string) {
		if i, ok := m.index[key(k, s)]; ok {
			found[i] = true
		}
	}
	checkIP := func(a netip.Addr) {
		if a.IsValid() && !excludedIP(a) {
			a = a.Unmap()
			if a.Is4() {
				check(KindIPv4, a.String())
			} else {
				check(KindIPv6, a.String())
			}
		}
	}
	checkSpans := func(b []byte, spans []span) {
		for _, s := range spans {
			if !s.agent && s.end <= len(b) {
				check(s.kind, string(b[s.start:s.end]))
			}
		}
	}
	checkSIP := func(b []byte) {
		msgs, _ := splitSIP(b)
		for _, r := range msgs {
			msg := b[r[0]:r[1]]
			checkSpans(msg, sipSpans(msg, nil))
		}
	}
	checkRTCP := func(b []byte) {
		rtcpPackets(b, func(pkt []byte) {
			if pkt[1] != 202 {
				return
			}
			if chunks, ok := parseSDES(pkt); ok {
				for _, c := range chunks {
					for _, it := range c.items {
						checkSpans(it.text, sdesSpans(it.typ, it.text))
					}
				}
			}
		})
	}
	checkHEP := func(pkt []byte) {
		h, err := hep.Decode(pkt)
		if err != nil {
			return
		}
		checkIP(h.Src)
		checkIP(h.Dst)
		check(KindToken, h.AuthKey)
		check(KindToken, h.NodeName)
		switch {
		case isSIPStart(h.Payload):
			checkSIP(h.Payload)
		case isRTCP(h.Payload):
			checkRTCP(h.Payload)
		}
	}
	for _, r := range recs {
		if r.dec != nil {
			checkIP(r.dec.IP.Src)
			checkIP(r.dec.IP.Dst)
		}
	}
	walk(recs, func(_ int, p *netpkt.Packet, _ []int) {
		pl := p.Payload
		switch {
		case p.UDP != nil && isHEP(pl):
			checkHEP(pl)
		case p.TCP != nil && bytes.HasPrefix(pl, []byte("HEP3")):
			for pos := 0; pos+6 <= len(pl) && bytes.HasPrefix(pl[pos:], []byte("HEP3")); {
				l := int(pl[pos+4])<<8 | int(pl[pos+5])
				if l < 6 || pos+l > len(pl) {
					break
				}
				checkHEP(pl[pos : pos+l])
				pos += l
			}
		case isSIPStart(pl):
			checkSIP(pl)
		case p.UDP != nil && isRTCP(pl):
			checkRTCP(pl)
		}
	})

	out := Survivors{}
	for i := range found {
		out[m.Entries[i].Kind]++
	}
	return out, nil
}
