// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// address is sdp.address-mismatch: the media, or with "contact" the
// signaling, comes from another address than the one that was announced.
func address(c *analysis.Call, e *analysis.Evaluation) {
	seen := map[string]bool{}
	find := func(node, direction, ref string, f writeq.Finding) {
		if s := e.Settings(node); s.Enabled && !seen[direction] {
			seen[direction] = true
			f.Node, f.Direction, f.Evidence = node, direction, []string{ref}
			e.Find(&s, f)
		}
	}
	looked := false
	for i := range c.Streams {
		x := &c.Streams[i]
		flow := c.Detail.GetFlows()[x.Index].GetSnapshot()
		if flow.GetSdpOrigin() == 0 { // no description announced it
			continue
		}
		looked = true
		if m := flow.GetSdpAddressMismatch(); m.GetAnnounced() != nil && m.GetObserved() != nil && !c.Announced(x.Src) {
			find(x.Node, x.Direction, c.StreamRef(x.Index), writeq.Finding{From: &x.Total.From, To: &x.Total.To})
		}
	}
	for i := range c.Messages {
		m := &c.Messages[i]
		if m.Method != "INVITE" || !m.Direct || m.Repeated {
			continue
		}
		node := m.Hop.GetObservations()[0].GetNodeId()
		if e.Settings(node).Params[0].Value == 0 {
			continue
		}
		looked = true
		if m.Contact != m.Src.Addr() {
			direction := writeq.FromCaller
			if m.Side == analysis.Callee {
				direction = writeq.FromCallee
			}
			find(node, direction, analysis.MessageRef(m), writeq.Finding{From: moment(m)})
		}
	}
	switch {
	case looked:
		e.NotMet()
	case len(c.Streams) == 0:
		e.Skip(analysis.ReasonNoMediaPoint)
	default:
		e.Skip(analysis.ReasonNoSDP)
	}
}
