// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trunk

import (
	"net/netip"
	"slices"

	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/sip"
)

// Hops returns the way of the initial INVITE of a stored detail. After a
// challenge only the last attempt counts, as for a call in progress.
func Hops(d *callv1.CallDetail) []Hop {
	var out []Hop
	var branches []string
	var seq uint32
	m := messages.Get().(*sip.Message)
	defer func() {
		*m = sip.Message{}
		messages.Put(m)
	}()
	for _, h := range d.GetHops() {
		k, seen := h.GetKey(), h.GetObservations()
		if k.GetMethod() != "INVITE" || h.GetRetransmission() || len(seen) == 0 || len(out) > 0 && k.GetCseqNum() < seq {
			continue
		}
		raw := seen[0].GetRaw()
		if _, err := sip.Parse(raw, m, sip.Limits{MaxMessageBytes: len(raw) + 1}, false); err != nil || len(m.ToTag) > 0 {
			continue
		}
		if k.GetCseqNum() > seq {
			seq, out, branches = k.GetCseqNum(), out[:0], branches[:0]
		}
		x := Hop{Src: address(seen[0].GetSrc()), Dst: address(seen[0].GetDst()), Raw: raw}
		for _, o := range seen {
			x.Nodes = append(x.Nodes, o.GetNodeId())
		}
		out, branches = append(out, x), append(branches, string(k.GetViaBranch()))
	}
	for _, h := range d.GetHops() {
		if k := h.GetKey(); k.Method == nil && k.GetCseqMethod() == "INVITE" && k.GetStatus()/100 == 2 && k.GetCseqNum() == seq {
			if i := slices.Index(branches, string(k.GetViaBranch())); i >= 0 {
				out[i].Answered = true
			}
		}
	}
	return out
}

func address(e *agentv1.Endpoint) netip.AddrPort {
	a, _ := netip.AddrFromSlice(e.GetIp())
	return netip.AddrPortFrom(a.Unmap(), uint16(e.GetPort()))
}
