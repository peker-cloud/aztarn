// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// leastForScore is how many packets an estimate needs, as those of loss.
const leastForScore = 250

// mos is media.mos: a score under the threshold, reported or estimated.
func mos(c *analysis.Call, e *analysis.Evaluation) {
	if len(c.Scores) == 0 {
		e.Skip(analysis.ReasonNoMediaPoint)
	}
	for i := range c.Scores {
		x := &c.Scores[i]
		at := c.Stream(x.Stream)
		s := e.Settings(at.Node)
		if !s.Enabled {
			continue
		}
		p := at.Main()
		var v *float64
		var ref string
		switch from := s.Params[1].Value; {
		case x.Reported != nil && from != fromNetwork:
			v, ref = x.Reported.MOS, analysis.ReportRef(x.Report)
		case from == fromEndpoint:
			e.Skip(analysis.ReasonNoRTCP)
			continue
		case x.Own.MOS == nil:
			e.Skip(x.Own.Reason)
			continue
		case p.Packets+p.Lost < leastForScore:
			e.Skip(analysis.ReasonShort)
			continue
		default:
			v, ref = x.Own.MOS, c.StreamRef(x.Stream)
		}
		if *v >= s.Params[0].Value {
			e.NotMet()
			continue
		}
		e.Find(&s, writeq.Finding{
			Measured: &writeq.Quantity{Value: round(*v)}, Direction: x.Direction, Node: at.Node, From: &p.From, To: &p.To, Evidence: []string{ref},
		})
	}
}
