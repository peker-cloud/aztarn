// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// analyzed closes a call with media on both sides, with the real analysis.
func analyzed(t *testing.T, change func(*analysisDeps)) (*writeq.CallRecord, *metrics.Registry) {
	t.Helper()
	e := newEnv(t, 100)
	e.answeredCall("s1@example.com")
	const a, b = agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER, agentv1.Direction_DIRECTION_ANSWERER_TO_OFFERER
	e.flow("edge-a", alice, bob, a, 0, &agentv1.RtpStats{Packets: 400, Lost: 21, Ssrc: 1, ClockRate: 8000, FirstAtNs: t0.UnixNano() + 2e9, LastAtNs: t0.UnixNano() + 9e9})
	e.flow("edge-a", bob, alice, b, 0, &agentv1.RtpStats{Packets: 400, Ssrc: 2, ClockRate: 8000, FirstAtNs: t0.UnixNano() + 2e9, LastAtNs: t0.UnixNano() + 9e9})
	d := analysisDeps{set: definitions.Compile(&definitions.Document{Format: 1})}
	if change != nil {
		change(&d)
	}
	reg := metrics.New()
	var failed []string
	an := NewAnalysis(AnalysisDeps{Set: func() *definitions.Set { return d.set }, Rules: d.rules, Metrics: reg, Suppressing: func() definitions.Suppressing { return d.suppressing }, Busy: func() bool { return d.busy }, Failed: func(rule, why string) { failed = append(failed, rule+": "+why) }})
	var recs []writeq.Record
	cl, err := New(func(r writeq.Record) { recs = append(recs, r) }, an, reg)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range e.sh.Calls() {
		c.CloseReason = assembly.CloseBye
		cl.Closed(c)
	}
	if len(recs) != 1 {
		t.Fatalf("%d records", len(recs))
	}
	if (len(failed) > 0) != d.fails {
		t.Errorf("failures told: %v", failed)
	}
	return recs[0].(*writeq.CallRecord), reg
}

type analysisDeps struct {
	set   *definitions.Set
	rules []analysis.Evaluator
	fails bool
	busy  bool
	// suppressing are the suppressions in use.
	suppressing definitions.Suppressing
}

// The row has the score of the worse direction, computed before the detail
// is encoded.
//
// Requirements: 006/FR-003
func TestCloseAnalyzes(t *testing.T) {
	r, reg := analyzed(t, nil)
	if r.MOSx100 == nil || *r.MOSx100 < 380 || *r.MOSx100 > 395 || r.MOSEstimated == nil || !*r.MOSEstimated {
		t.Errorf("MOS %v, estimated %v", r.MOSx100, r.MOSEstimated)
	}
	if deref(r.AnalysisRef) != "conservative@0" {
		t.Errorf("analyzed with %s", deref(r.AnalysisRef))
	}
	if n := reg.Histogram("collector_analysis_seconds", "close").Count(); n != 1 {
		t.Errorf("%d analyses were timed", n)
	}
}

// An analysis that fails does not lose the call: it is stored as not
// analyzed, and counted.
//
// Requirements: 006/FR-018
func TestAnalysisThatFails(t *testing.T) {
	r, reg := analyzed(t, func(d *analysisDeps) { d.set, d.fails = nil, true })
	if r.AnalysisRef != nil || r.MOSx100 != nil || len(r.Detail) == 0 || r.RTPFwd == nil {
		t.Errorf("reference %v, detail of %d bytes", r.AnalysisRef, len(r.Detail))
	}
	if n := reg.Counter("collector_analysis_not_evaluated_total", analysis.ReasonFailed).Value(); n == 0 {
		t.Error("not counted")
	}
}

func deref(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// Under pressure the measurements are made and the rules are not. The call
// has findings of neither kind, and the reason is counted.
//
// Requirements: 006/FR-038
func TestPressureSkipsRulesOnly(t *testing.T) {
	r, reg := analyzed(t, func(d *analysisDeps) { d.rules, d.busy = rules.All, true })
	if r.MOSx100 == nil || deref(r.MediaClass) != writeq.MediaBoth || deref(r.CountNode) != "edge-a" || len(r.Findings) != 0 || r.Findings == nil {
		t.Errorf("MOS %v, media %s, counted under %s, findings %v", r.MOSx100, deref(r.MediaClass), deref(r.CountNode), r.Findings)
	}
	if n := reg.Counter("collector_analysis_not_evaluated_total", analysis.ReasonPressure).Value(); n != uint64(len(definitions.Rules)) {
		t.Errorf("%d rules counted as skipped", n)
	}
	d, err := calldetail.DecodeDetail(calldetail.Block{DictID: r.DetailDictID, Data: r.Detail})
	if err != nil {
		t.Fatal(err)
	}
	if o := d.GetOutcomes(); len(o) != len(definitions.Rules) || len(o[0].GetReasons()) != 1 || o[0].GetReasons()[0] != analysis.ReasonPressure {
		t.Errorf("outcomes %v", o)
	}
}

// The rules run at close: loss over the default threshold is a finding, in
// the row and in the metrics.
//
// Requirements: 006/FR-014, 006/FR-036, 006/FR-040, 006/FR-042
func TestCloseFinds(t *testing.T) {
	r, reg := analyzed(t, func(d *analysisDeps) { d.rules = rules.All })
	if len(r.Findings) != 1 || r.Findings[0].Rule != "media.loss" || len(r.FindingRules) != 1 || r.FindingSeverity == nil || *r.FindingSeverity != writeq.SeverityInfo {
		t.Fatalf("findings %+v, rules %v", r.Findings, r.FindingRules)
	}
	if n := reg.Counter("collector_findings_total", "media.loss", "info", "no").Value(); n != 1 {
		t.Errorf("%d findings counted", n)
	}
}

// A finding of a suppressed rule is stored, marked, and gives the call no
// severity.
//
// Requirements: 006/FR-015
func TestCloseMarksWhatIsSuppressed(t *testing.T) {
	x := definitions.Suppression{ID: "s1", Rule: "media.loss", Scope: definitions.Scope{Node: "edge-a"}, From: t0.Add(-time.Hour), Until: t0.Add(time.Hour)}
	r, reg := analyzed(t, func(d *analysisDeps) { d.rules, d.suppressing = rules.All, definitions.Suppressing{x} })
	if len(r.Findings) != 1 || r.Findings[0].SuppressedBy != "s1" || len(r.FindingRules) != 1 || r.FindingSeverity != nil {
		t.Errorf("findings %+v, rules %v, severity %v", r.Findings, r.FindingRules, r.FindingSeverity)
	}
	if n := reg.Counter("collector_findings_total", "media.loss", "info", "yes").Value(); n != 1 {
		t.Errorf("%d findings counted", n)
	}
	x.Scope.Node = "edge-b"
	if r, _ = analyzed(t, func(d *analysisDeps) { d.rules, d.suppressing = rules.All, definitions.Suppressing{x} }); r.Findings[0].SuppressedBy != "" || r.FindingSeverity == nil {
		t.Errorf("of another node: %+v", r.Findings)
	}
}

// One rule that fails does not stop the others.
//
// Requirements: 006/FR-018
func TestRuleThatFails(t *testing.T) {
	r, _ := analyzed(t, func(d *analysisDeps) {
		d.rules, d.fails = slices.Clone(rules.All), true
		d.rules[0] = func(*analysis.Call, *analysis.Evaluation) { panic("no") }
	})
	if r.AnalysisRef == nil || len(r.Findings) != 1 {
		t.Errorf("reference %s, findings %v", deref(r.AnalysisRef), r.Findings)
	}
}
