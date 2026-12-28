// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rules

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// All has the rules in the order of definitions.Rules.
var All = catalog(map[string]analysis.Evaluator{
	"media.one-way":           oneWay,
	"media.none":              none,
	"media.loss":              loss,
	"media.jitter":            jitter,
	"media.mos":               mos,
	"media.early-missing":     early,
	"sdp.address-mismatch":    address,
	"sdp.negotiation-failure": negotiation,
	"sip.ack-timeout":         ackTimeout,
	"sip.retransmissions":     retransmissions,
	"sip.auth-loop":           authLoop,
	"session.srd":             setupTime,
	"clock.offset-applied":    clockOffset,
})

func catalog(all map[string]analysis.Evaluator) []analysis.Evaluator {
	out := make([]analysis.Evaluator, len(definitions.Rules))
	for i := range definitions.Rules {
		if out[i] = all[definitions.Rules[i].ID]; out[i] == nil {
			panic("rules: no code for " + definitions.Rules[i].ID)
		}
	}
	if len(all) != len(out) {
		panic("rules: code for a rule that the definitions do not have")
	}
	return out
}

// minimum reads the durations of a rule about absent media.
func minimum(e *analysis.Evaluation) analysis.Minimum {
	return func(node string) (bool, time.Duration, time.Duration) {
		s := e.Settings(node)
		return s.Enabled, analysis.Seconds(s.Params[0].Value), analysis.Seconds(s.Params[1].Value)
	}
}

// absent writes the finding of an interval without media.
func absent(c *analysis.Call, e *analysis.Evaluation, x *analysis.Interval) {
	s := e.Settings(x.Node)
	f := writeq.Finding{
		Measured:  &writeq.Quantity{Value: seconds(x.Length()), Unit: definitions.UnitSeconds},
		Threshold: &writeq.Quantity{Value: seconds(x.Least), Unit: definitions.UnitSeconds},
		Direction: x.Direction, Node: x.Node, From: &x.From, To: &x.To, Confidence: new(x.Confidence()),
	}
	if x.Suppressed && s.Params[1].Value > s.Params[0].Value {
		f.Threshold.Origin = origin(s.Params[1].Origin)
	}
	for _, i := range x.Streams {
		f.Evidence = append(f.Evidence, c.StreamRef(i))
	}
	if m := accepted(c); m != nil {
		f.Evidence = append(f.Evidence, analysis.MessageRef(m))
	}
	f.Evidence = append(f.Evidence, analysis.RangeRef(x.From, x.To))
	e.Find(&s, f)
}

func origin(o definitions.Origin) string {
	if o.Set() {
		return writeq.OriginSet
	}
	return writeq.OriginDefault
}

// seconds with a precision of milliseconds.
func seconds(d time.Duration) float64 { return float64(d.Milliseconds()) / 1000 }

// accepted is the answer that began the conversation.
func accepted(c *analysis.Call) *analysis.Message {
	for i := range c.Messages {
		if m := &c.Messages[i]; m.Response("INVITE") && m.Status/100 == 2 {
			return m
		}
	}
	return nil
}

// moment is when a message was sent.
func moment(m *analysis.Message) *time.Time { return new(time.Unix(0, m.At).UTC()) }

// whole tells whether every message of the call was kept.
func whole(c *analysis.Call) bool { return len(c.Rec.Overflow) == 0 }
