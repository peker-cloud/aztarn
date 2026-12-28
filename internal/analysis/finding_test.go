// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/analysis/lab"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// finding of 200 bytes and more, with n references.
func long(rule string, sev writeq.Severity, n int) writeq.Finding {
	f := writeq.Finding{Rule: rule, Version: 1, Severity: sev, Parameters: map[string]any{"max_loss_pct": 3.0, "source": "either"}}
	for i := range n {
		f.Evidence = append(f.Evidence, fmt.Sprintf("stream:%s:%d", strings.Repeat("n", 60), i))
	}
	return f
}

// The findings of a row stay within their limits: references go first, from
// the end and marked, and only then the least severe findings.
//
// Requirements: 006/FR-011
func TestFit(t *testing.T) {
	if got := Fit(nil); got == nil || len(got) != 0 {
		t.Errorf("none gives %v", got)
	}
	got := Fit([]writeq.Finding{long("media.loss", writeq.SeverityInfo, 3), long("media.jitter", writeq.SeverityInfo, 12)})
	if len(got[0].Evidence) != 3 || got[0].EvidenceCut || len(got[1].Evidence) != writeq.MaxEvidence || !got[1].EvidenceCut {
		t.Errorf("evidence %d and %d", len(got[0].Evidence), len(got[1].Evidence))
	}
	var many []writeq.Finding
	for range 28 {
		many = append(many, long("media.loss", writeq.SeverityWarning, 8))
	}
	got = Fit(many)
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > writeq.MaxFindingsBytes || len(got) != 28 || !got[0].EvidenceCut || len(many[0].Evidence) != 8 {
		t.Errorf("%d findings in %d bytes, cut %v", len(got), len(b), got[0].EvidenceCut)
	}
	for range 60 {
		many = append(many, long("media.jitter", writeq.SeverityInfo, 8))
	}
	if got = Fit(many); len(got) > writeq.MaxFindings || got[0].Severity != writeq.SeverityWarning {
		t.Errorf("%d findings", len(got))
	}
}

// probe is a rule that finds something at each node with a stream.
func probe(c *Call, e *Evaluation) {
	for i := range c.Streams {
		s := e.Settings(c.Streams[i].Node)
		e.Find(&s, writeq.Finding{Node: c.Streams[i].Node, Measured: &writeq.Quantity{Value: 4, Unit: "%"}, Evidence: []string{c.StreamRef(i)}})
	}
}

func evaluated(t *testing.T, doc *definitions.Document, change func(l *lab.Lab)) []writeq.Finding {
	t.Helper()
	if err := definitions.Validate(doc); err != nil {
		t.Fatal(err)
	}
	l := lab.New(t)
	l.Answered("0")
	l.Stream("edge", lab.At(lab.A, 10000), lab.At(lab.B, 20000), Caller, 1000, 31000, 0)
	if change != nil {
		change(l)
	}
	rules := make([]Evaluator, len(definitions.Rules))
	for i := range rules {
		rules[i] = func(*Call, *Evaluation) {}
	}
	rules[definitions.RuleIndex("media.loss")] = probe
	return Analyze(l.Rec, l.Detail, definitions.Compile(doc), Options{Rules: rules}).Findings
}

// The threshold says whether an administrator set it, and the value that wins
// is that of the most specific scope: node, incoming trunk, outgoing trunk.
//
// Requirements: 006/FR-009, 006/FR-011, 006/FR-034
func TestThresholdOfAFinding(t *testing.T) {
	loss := func(v float64) map[string]definitions.RuleChange {
		return map[string]definitions.RuleChange{"media.loss": {Parameters: map[string]any{"max_loss_pct": v}}}
	}
	doc := func(rules map[string]definitions.RuleChange, overrides ...definitions.Override) *definitions.Document {
		network := []definitions.Match{{Network: "192.0.2.0/24"}}
		return &definitions.Document{Format: 1, Rules: rules, Overrides: overrides, Trunks: []definitions.Trunk{{Name: "in", Matches: network}, {Name: "out", Matches: network}}}
	}
	over := func(s definitions.Scope, v float64) definitions.Override {
		return definitions.Override{Scope: s, Rules: loss(v)}
	}
	trunks := func(l *lab.Lab) { l.Rec.Trunk, l.Rec.TrunkOut = new("in"), new("out") }
	for name, c := range map[string]struct {
		doc    *definitions.Document
		change func(l *lab.Lab)
		value  float64
		origin string
	}{
		"nobody set it":       {doc(nil), trunks, 3, writeq.OriginDefault},
		"for all":             {doc(loss(3)), nil, 3, writeq.OriginSet},
		"for the node":        {doc(loss(4), over(definitions.Scope{Node: "edge"}, 5)), nil, 5, writeq.OriginSet},
		"for another node":    {doc(loss(4), over(definitions.Scope{Node: "other"}, 5)), nil, 4, writeq.OriginSet},
		"for the trunk in":    {doc(nil, over(definitions.Scope{Node: "edge"}, 5), over(definitions.Scope{Trunk: "in"}, 6)), trunks, 6, writeq.OriginSet},
		"for the trunk out":   {doc(nil, over(definitions.Scope{Trunk: "out"}, 7), over(definitions.Scope{Trunk: "in"}, 6)), trunks, 7, writeq.OriginSet},
		"for trunks not used": {doc(nil, over(definitions.Scope{Trunk: "out"}, 7)), nil, 3, writeq.OriginDefault},
	} {
		f := evaluated(t, c.doc, c.change)
		if len(f) != 1 || f[0].Threshold == nil || f[0].Threshold.Value != c.value || f[0].Threshold.Origin != c.origin || f[0].Threshold.Unit != "%" || f[0].Parameters["max_loss_pct"] != c.value {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

// What a finding points at exists in the call.
//
// Requirements: 006/FR-011
func TestReferences(t *testing.T) {
	l := lab.New(t)
	l.Nodes = []string{"edge"}
	h := l.Say(0, Caller, "INVITE", "")
	l.Stream("media-1", lab.At(lab.A, 10000), lab.At(lab.B, 20000), Caller, 1000, 31000, 0)
	c := measure(l.Rec, l.Detail, lab.Defaults())
	if got := []string{MessageRef(&c.Messages[0]), c.StreamRef(0), ReportRef(2), RangeRef(when(lab.Start), when(lab.MS(1500)))}; !slices.Equal(got, []string{
		fmt.Sprintf("message:%d", h.Seq), "stream:media-1:0", "report:2", "range:20261227T100000.000Z:20261227T100001.500Z",
	}) {
		t.Errorf("%v", got)
	}
}

// A suppressed finding is stored, and does not count for the severity of the
// row. Its rule stays among those of the row.
//
// Requirements: 006/FR-015
func TestFill(t *testing.T) {
	r := &Result{Findings: []writeq.Finding{long("media.one-way", writeq.SeverityWarning, 1), long("media.loss", writeq.SeverityInfo, 1), long("media.loss", writeq.SeverityInfo, 1)}}
	r.Findings[0].SuppressedBy = "s1"
	rec, d := &writeq.CallRecord{Nodes: []string{"edge"}}, &callv1.CallDetail{}
	r.Fill(rec, d, "conservative@4")
	if len(rec.Findings) != 3 || !slices.Equal(rec.FindingRules, []string{"media.one-way", "media.loss"}) || rec.FindingSeverity == nil || *rec.FindingSeverity != writeq.SeverityInfo || *rec.CountNode != "edge" || *rec.AnalysisRef != "conservative@4" {
		t.Errorf("record %+v", rec)
	}
	r.Findings = r.Findings[:1]
	if r.Fill(rec, d, "conservative@4"); rec.FindingSeverity != nil {
		t.Errorf("severity %v of a row with only suppressed findings", *rec.FindingSeverity)
	}
}
