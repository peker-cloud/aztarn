// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// authLoop is sip.auth-loop: challenges one after another to the same kind
// of request, without one that is accepted between them.
func authLoop(c *analysis.Call, e *analysis.Evaluation) {
	s := e.Settings(c.FirstNode())
	type asked struct {
		path
		method string
	}
	type loop struct {
		first, last *analysis.Message
		refs        []string
	}
	now := map[asked]*loop{}
	var most *loop
	for i := range c.Messages {
		m := &c.Messages[i]
		if m.Method != "" || m.Repeated {
			continue
		}
		k := asked{path{m.Src, m.Dst}, m.CSeqMethod}
		switch {
		case m.Status == 401 || m.Status == 407:
			if now[k] == nil {
				now[k] = &loop{first: m}
			}
			x := now[k]
			x.last, x.refs = m, append(x.refs, analysis.MessageRef(m))
			if most == nil || len(x.refs) > len(most.refs) {
				most = x
			}
		case m.Status/100 == 2:
			delete(now, k)
		}
	}
	switch {
	case most != nil && len(most.refs) >= int(s.Params[0].Value):
		e.Find(&s, writeq.Finding{
			Measured: &writeq.Quantity{Value: float64(len(most.refs))}, Node: most.first.Hop.GetObservations()[0].GetNodeId(),
			From: moment(most.first), To: moment(most.last), Evidence: most.refs,
		})
	case !whole(c):
		e.Skip(analysis.ReasonOverflow)
	default:
		e.NotMet()
	}
}
