// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// negotiation is sdp.negotiation-failure: an offer that got 488 or 606, or
// an answer without a codec of the offer.
func negotiation(c *analysis.Call, e *analysis.Evaluation) {
	s := e.Settings(c.FirstNode())
	offers := map[uint32]*analysis.Message{} // by CSeq
	for i := range c.Messages {
		m := &c.Messages[i]
		switch {
		case m.Repeated:
		case m.SDP && m.Method != "":
			offers[m.CSeq] = m
		case (m.Status == 488 || m.Status == 606) && offers[m.CSeq] != nil:
			e.Find(&s, writeq.Finding{
				Measured: &writeq.Quantity{Value: float64(m.Status)}, From: moment(m),
				Evidence: []string{analysis.MessageRef(offers[m.CSeq]), analysis.MessageRef(m)},
			})
			return // the same refusal at each hop is one
		}
	}
	for _, l := range c.Links {
		for i := range l.Agreements {
			if g := &l.Agreements[i]; !common(g) {
				f := writeq.Finding{}
				for j := range c.Messages {
					if m := &c.Messages[j]; m.SDP && m.At <= g.At {
						f.Evidence = append(f.Evidence, analysis.MessageRef(m))
						f.From = moment(m)
					}
				}
				f.Evidence = f.Evidence[max(len(f.Evidence)-2, 0):]
				e.Find(&s, f)
				return
			}
		}
	}
	if len(offers) == 0 && len(c.Links) > 0 && !slices.ContainsFunc(c.Links, func(l *analysis.Link) bool { return len(l.Agreements) > 0 }) {
		e.Skip(analysis.ReasonNoSDP)
		return
	}
	e.NotMet()
}

// common tells whether each section in use of an answer has a codec that was
// offered. A dynamic payload type is compared by its name.
func common(g *analysis.Agreement) bool {
	a, b := g.Media[analysis.Caller], g.Media[analysis.Callee]
	for i := range min(len(a), len(b)) {
		x, y := &a[i], &b[i]
		if x.Kind != y.Kind || x.Kind != analysis.KindAudio || x.Addr.Port() == 0 || y.Addr.Port() == 0 {
			continue
		}
		voice := func(s *analysis.Section) (out []string) {
			for _, k := range s.Codecs {
				if k.Name == "" { // a dynamic one without its name: nothing can be said
					return nil
				}
				if k.Name != "TELEPHONE-EVENT" && k.Name != "CN" {
					out = append(out, k.Name)
				}
			}
			return out
		}
		p, q := voice(x), voice(y)
		if len(p) > 0 && len(q) > 0 && !slices.ContainsFunc(p, func(n string) bool { return slices.Contains(q, n) }) {
			return false
		}
	}
	return true
}
