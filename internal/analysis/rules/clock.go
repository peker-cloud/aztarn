// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"math"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// clockOffset is clock.offset-applied: the times of a node were corrected by
// more than the threshold, so the order of the messages depends on it.
func clockOffset(c *analysis.Call, e *analysis.Evaluation) {
	type applied struct {
		ms          float64
		first, last *analysis.Message
	}
	worst := map[string]*applied{}
	var nodes []string
	for i := range c.Messages {
		m := &c.Messages[i]
		for _, o := range m.Hop.GetObservations() {
			if o.GetCorrection() == nil {
				continue
			}
			x := worst[o.GetNodeId()]
			if x == nil {
				x = &applied{first: m}
				worst[o.GetNodeId()] = x
				nodes = append(nodes, o.GetNodeId())
			}
			x.last = m
			if ms := float64(o.GetCorrection().GetOffsetNs()) / 1e6; math.Abs(ms) > math.Abs(x.ms) {
				x.ms = ms
			}
		}
	}
	e.NotMet() // without a correction, none was over the threshold
	for _, n := range nodes {
		x, s := worst[n], e.Settings(n)
		if !s.Enabled || math.Abs(x.ms) <= s.Params[0].Value {
			continue
		}
		e.Find(&s, writeq.Finding{
			Measured: &writeq.Quantity{Value: math.Round(1000*x.ms) / 1000, Unit: definitions.UnitMilliseconds}, Node: n,
			From: moment(x.first), To: moment(x.last), Evidence: []string{analysis.MessageRef(x.first)},
		})
	}
}
