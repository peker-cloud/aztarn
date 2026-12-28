// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// Positions of the parameter "source".
const (
	fromNetwork = iota
	fromEndpoint
	fromEither
)

// worst is the largest value of a direction that crosses its threshold.
type worst struct {
	set      definitions.Settings
	value    float64
	finding  writeq.Finding
	evidence []string
}

// quality compares a value of each stream with a threshold. There is one
// finding for each direction, with its largest value and all that crossed it
// as evidence.
func quality(c *analysis.Call, e *analysis.Evaluation, unit string, network func(*analysis.Phase) *float64, endpoint func(*analysis.Report) *float64) {
	found := map[string]*worst{}
	var order []string
	check := func(s definitions.Settings, v float64, direction, ref string, f writeq.Finding) {
		if v <= s.Params[0].Value {
			e.NotMet()
			return
		}
		w := found[direction]
		if w == nil {
			w = &worst{}
			found[direction] = w
			order = append(order, direction)
		}
		if v > w.value {
			w.set, w.value, w.finding = s, v, f
			w.finding.Direction, w.finding.Measured = direction, &writeq.Quantity{Value: round(v), Unit: unit}
			w.evidence = append([]string{ref}, w.evidence...)
			return
		}
		w.evidence = append(w.evidence, ref)
	}
	voice, reported := false, false
	for i := range c.Streams {
		x := &c.Streams[i]
		if x.Kind != analysis.KindAudio {
			e.Skip(analysis.ReasonNotVoice)
			continue
		}
		s := e.Settings(x.Node)
		if !s.Enabled {
			continue
		}
		voice = true
		if s.Params[1].Value == fromEndpoint {
			continue
		}
		p := x.Main()
		v := network(p)
		if p.Packets+p.Lost < uint64(s.Params[2].Value) || v == nil {
			e.Skip(analysis.ReasonShort)
			continue
		}
		check(s, *v, x.Direction, c.StreamRef(x.Index), writeq.Finding{Node: x.Node, From: &p.From, To: &p.To})
	}
	for i := range c.Reports {
		x := &c.Reports[i]
		s := e.Settings(x.Node)
		v := endpoint(x)
		if !s.Enabled || s.Params[1].Value == fromNetwork || x.Blocks == 0 || v == nil {
			continue
		}
		reported = true
		check(s, *v, x.Direction, analysis.ReportRef(x.Index), writeq.Finding{Node: x.Node, From: &x.At, To: &x.At})
	}
	for _, d := range order {
		w := found[d]
		w.finding.Evidence = w.evidence
		e.Find(&w.set, w.finding)
	}
	if voice && !reported {
		e.Skip(analysis.ReasonNoRTCP)
	} else if len(c.Streams)+len(c.Reports) == 0 {
		e.Skip(analysis.ReasonNoMediaPoint)
	}
}

// round keeps three decimals: more would only be noise in what is stored.
func round(v float64) float64 { return float64(int64(v*1000+0.5)) / 1000 }
