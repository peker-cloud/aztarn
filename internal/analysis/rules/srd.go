// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// setupTime is session.srd: the first response other than 100 took longer
// than the threshold (RFC 6076).
func setupTime(c *analysis.Call, e *analysis.Evaluation) {
	s := e.Settings(c.FirstNode())
	switch {
	case c.Rec.Partial:
		e.Skip(analysis.ReasonPartial)
		return
	case c.Session.SRDMS == nil: // nobody responded
		e.Skip(analysis.ReasonNotAnswered)
		return
	}
	v := float64(*c.Session.SRDMS) / 1000
	if v <= s.Params[0].Value {
		e.NotMet()
		return
	}
	f := writeq.Finding{Measured: &writeq.Quantity{Value: v, Unit: definitions.UnitSeconds}, Node: c.FirstNode()}
	for i := range c.Messages {
		m := &c.Messages[i]
		switch {
		case m.Repeated:
		case m.Method == "INVITE" && f.From == nil:
			f.From, f.Evidence = moment(m), []string{analysis.MessageRef(m)}
		case f.To == nil && m.Response("INVITE") && m.Status > 100 && m.Status != 401 && m.Status != 402 && m.Status != 407 && m.Status/100 != 3:
			f.To, f.Evidence = moment(m), append(f.Evidence, analysis.MessageRef(m))
		}
	}
	e.Find(&s, f)
}
