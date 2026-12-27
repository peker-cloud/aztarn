// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"net/netip"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

type path struct{ src, dst netip.AddrPort }

// ackTimeout is sip.ack-timeout: the 2xx of the INVITE was repeated, no ACK
// was seen, and the call ended.
func ackTimeout(c *analysis.Call, e *analysis.Evaluation) {
	s := e.Settings(c.FirstNode())
	switch {
	case c.Rec.Partial:
		e.Skip(analysis.ReasonPartial)
		return
	case c.Answer == 0:
		e.Skip(analysis.ReasonNotAnswered)
		return
	case !whole(c):
		e.Skip(analysis.ReasonOverflow)
		return
	}
	first := accepted(c)
	if first == nil {
		e.Skip(analysis.ReasonPartial)
		return
	}
	asked, acked := false, false
	repeats, evidence, last := map[path]int{}, map[path][]string{}, first
	for i := range c.Messages {
		m := &c.Messages[i]
		switch {
		case m.Method == "INVITE" && m.CSeq == first.CSeq:
			asked = true
		case m.Method == "ACK" && m.CSeq == first.CSeq:
			acked = true
		case m.Response("INVITE") && m.Status/100 == 2 && m.CSeq == first.CSeq:
			k := path{m.Src, m.Dst}
			evidence[k] = append(evidence[k], analysis.MessageRef(m))
			if m.Repeated {
				repeats[k]++
				last = m
			}
		}
	}
	most := path{}
	for k, n := range repeats {
		if n > repeats[most] || n == repeats[most] && k.src.Compare(most.src) < 0 {
			most = k
		}
	}
	switch {
	case acked || repeats[most] < int(s.Params[0].Value):
		e.NotMet()
	case !asked:
		e.Skip(analysis.ReasonOneDirection)
	case !c.Ended:
		e.Skip(analysis.ReasonPartial)
	default:
		e.Find(&s, writeq.Finding{
			Measured: &writeq.Quantity{Value: float64(repeats[most])}, Node: first.Hop.GetObservations()[0].GetNodeId(),
			From: moment(first), To: moment(last), Evidence: evidence[most],
		})
	}
}
