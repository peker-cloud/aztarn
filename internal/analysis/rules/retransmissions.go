// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// retransmissions is sip.retransmissions: one message was sent again many
// times between the same addresses.
func retransmissions(c *analysis.Call, e *analysis.Evaluation) {
	s := e.Settings(c.FirstNode())
	type message struct {
		path
		seq, status  uint32
		method       string
		branch, body string
	}
	type sent struct {
		again       int
		first, last *analysis.Message
		refs        []string
	}
	all := map[message]*sent{}
	var most *sent
	for i := range c.Messages {
		m := &c.Messages[i]
		k := key(m.Hop.GetKey())
		id := message{path: path{m.Src, m.Dst}, seq: k.seq, status: k.status, method: k.method, branch: k.branch, body: k.body}
		x := all[id]
		if x == nil {
			x = &sent{first: m}
			all[id] = x
		}
		if m.Repeated {
			x.again++
		}
		x.last, x.refs = m, append(x.refs, analysis.MessageRef(m))
		if most == nil || x.again > most.again {
			most = x
		}
	}
	switch {
	case most != nil && most.again >= int(s.Params[0].Value):
		e.Find(&s, writeq.Finding{
			Measured: &writeq.Quantity{Value: float64(most.again)}, Node: most.first.Hop.GetObservations()[0].GetNodeId(),
			From: moment(most.first), To: moment(most.last), Evidence: most.refs,
		})
	case !whole(c):
		e.Skip(analysis.ReasonOverflow)
	default:
		e.NotMet()
	}
}

type identity struct {
	seq, status          uint32
	method, branch, body string
}

func key(k *callv1.HopKey) identity {
	return identity{k.GetCseqNum(), k.GetStatus(), k.GetCseqMethod() + " " + k.GetMethod(), string(k.GetViaBranch()), string(k.GetToTag())}
}
