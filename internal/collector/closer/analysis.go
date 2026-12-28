// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// AnalysisDeps are what the analysis at close needs.
type AnalysisDeps struct {
	Set     func() *definitions.Set // the definitions in use
	Rules   []analysis.Evaluator    // by position in definitions.Rules
	Metrics *metrics.Registry
	// Suppressing returns the suppressions in use. It can be nil.
	Suppressing func() definitions.Suppressing
	// Busy tells whether calls arrive faster than they are stored. Rules are
	// skipped then, never the measurements. It can be nil.
	Busy func() bool
	// Paused tells the same of the look at the calls in progress, which gives
	// way first. It can be nil.
	Paused func() bool
	// Failed is told of a rule that failed, or of the analysis with an empty
	// rule. It can be nil.
	Failed func(rule, why string)
}

// Analysis measures the calls that close and evaluates the rules on them.
type Analysis struct {
	AnalysisDeps
	took     *metrics.Histogram
	looked   *metrics.Histogram
	outcomes map[string]*metrics.Counter // by rule and result
	reasons  map[string]*metrics.Counter
}

// NewAnalysis returns the Analyzer of the collector.
func NewAnalysis(d AnalysisDeps) *Analysis {
	a := &Analysis{AnalysisDeps: d, took: d.Metrics.Histogram("collector_analysis_seconds", "close"), looked: d.Metrics.Histogram("collector_analysis_seconds", "live"), outcomes: map[string]*metrics.Counter{}, reasons: map[string]*metrics.Counter{}}
	for i := range d.Rules {
		id := definitions.Rules[i].ID
		for _, result := range []string{analysis.ResultFinding, analysis.ResultNotMet, analysis.ResultNotEvaluated} {
			a.outcomes[id+result] = d.Metrics.Counter("collector_analysis_outcomes_total", id, result)
		}
	}
	for _, r := range analysis.Reasons {
		a.reasons[r] = d.Metrics.Counter("collector_analysis_not_evaluated_total", r)
	}
	return a
}

func (a *Analysis) suppressing() definitions.Suppressing {
	if a.Suppressing == nil {
		return nil
	}
	return a.Suppressing()
}

// Analyze implements Analyzer. Whatever happens in it, the call is stored: one
// whose analysis failed is stored as not analyzed.
func (a *Analysis) Analyze(r *writeq.CallRecord, d *callv1.CallDetail) {
	start := time.Now()
	var res *analysis.Result
	if why := analysis.Protect(func() {
		set := a.Set()
		o := analysis.Options{Rules: a.Rules, Failed: a.Failed, Suppressing: a.suppressing()}
		if a.Busy != nil && a.Busy() {
			o.Skip = analysis.ReasonPressure
		}
		res = analysis.Analyze(r, d, set, o)
		res.Fill(r, d, set.Ref())
	}); why != "" {
		a.reasons[analysis.ReasonFailed].Inc()
		if a.Failed != nil {
			a.Failed("", why)
		}
		return
	}
	a.took.Observe(time.Since(start).Seconds())
	for _, x := range res.Outcomes {
		a.outcomes[x.Rule+x.Result].Inc()
		for _, reason := range x.Reasons {
			a.reasons[reason].Inc()
		}
	}
	for i := range r.Findings {
		f, suppressed := &r.Findings[i], "no"
		if f.SuppressedBy != "" {
			suppressed = "yes"
		}
		a.Metrics.Counter("collector_findings_total", f.Rule, f.Severity.String(), suppressed).Inc()
	}
}
