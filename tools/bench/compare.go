// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import "math"

// Result values (contracts/reports.md).
const (
	ResultPass = "pass"
	ResultFail = "fail"
	ResultInfo = "info"
)

// Alpha is the significance level for a regression.
const Alpha = 0.05

// Exit codes of `make bench` (contracts/make-targets.md).
const (
	ExitPass       = 0
	ExitBudgetFail = 1
	ExitRegression = 3
)

// Compare fills Previous, DeltaPct and Regression of every current result
// that has a counterpart in the baseline. Lower is better for every budget
// and micro benchmark measured here. A change is a regression when it is
// worse than regressionPct percent and, when both sides kept their
// samples, statistically significant.
func Compare(cur []Result, baseline *Report, regressionPct float64) {
	if baseline == nil {
		return
	}
	prev := map[string]Result{}
	for _, r := range baseline.Results {
		prev[r.key()] = r
	}
	for i := range cur {
		p, ok := prev[cur[i].key()]
		if !ok || p.Unit != cur[i].Unit {
			continue
		}
		pv := p.Measured
		cur[i].Previous = &pv
		var delta float64
		switch {
		case pv != 0:
			delta = (cur[i].Measured - pv) / math.Abs(pv) * 100
		case cur[i].Measured > 0:
			delta = math.Inf(1)
		}
		d := round1(delta)
		if math.IsInf(delta, 1) {
			d = 100 // from zero to non-zero: shown as +100%
		}
		cur[i].DeltaPct = &d
		worse := delta > regressionPct
		if worse && len(cur[i].Values) >= 2 && len(p.Values) >= 2 {
			worse = mannWhitneyP(cur[i].Values, p.Values) < Alpha
		}
		cur[i].Regression = worse
	}
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// Summarize counts the results.
func Summarize(rs []Result, notMeasured []string) Summary {
	var s Summary
	for _, r := range rs {
		if r.BudgetID != "" {
			switch r.Result {
			case ResultPass:
				s.BudgetsPass++
			case ResultFail:
				s.BudgetsFail++
			case ResultInfo:
				s.Informational++
			}
		}
		if r.Regression {
			s.Regressions++
		}
	}
	s.NotMeasured = len(notMeasured)
	return s
}

// ExitCode is 1 when a budget failed, otherwise 3 on a regression only,
// otherwise 0.
func (s Summary) ExitCode() int {
	switch {
	case s.BudgetsFail > 0:
		return ExitBudgetFail
	case s.Regressions > 0:
		return ExitRegression
	}
	return ExitPass
}
