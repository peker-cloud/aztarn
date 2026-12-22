// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"math"
	"testing"
)

// Requirements: 012/FR-005
func TestComparators(t *testing.T) {
	for _, tc := range []struct {
		cmp      string
		value, m float64
		want     string
	}{
		{"lt", 1, 0.99, ResultPass},
		{"lt", 1, 1, ResultFail},
		{"le", 4096, 4096, ResultPass},
		{"le", 4096, 4097, ResultFail},
		{"eq", 0, 0, ResultPass},
		{"eq", 0, 1, ResultFail},
	} {
		b := Budget{ID: "x", Comparator: tc.cmp, Value: tc.value}
		if got := b.Result(tc.m); got != tc.want {
			t.Errorf("%s %v with %v: %s, want %s", tc.cmp, tc.value, tc.m, got, tc.want)
		}
	}
	info := Budget{ID: "storage", Comparator: "le", Value: 8192, Informational: true}
	if info.Result(1e9) != ResultInfo {
		t.Error("an informational budget failed")
	}
	if (Budget{Comparator: "le", Value: 4096}).Threshold() != "≤ 4096" || (Budget{Comparator: "lt", Value: 0.5}).Threshold() != "< 0.5" {
		t.Error("threshold text")
	}
}

// Requirements: 012/FR-005
func TestMannWhitney(t *testing.T) {
	a := []float64{1, 2, 3, 4, 5, 6}
	b := []float64{7, 8, 9, 10, 11, 12}
	// Fully separated samples of 6: exact two-sided p = 2/924.
	if p := mannWhitneyP(a, b); math.Abs(p-2.0/924) > 1e-12 {
		t.Errorf("separated: p = %v", p)
	}
	if p := mannWhitneyP(a, a); p < 0.9 {
		t.Errorf("identical: p = %v", p)
	}
	mixed := []float64{1.5, 3.5, 5.5, 2.5, 4.5, 6.5}
	if p := mannWhitneyP(a, mixed); p < 0.3 {
		t.Errorf("interleaved: p = %v", p)
	}
	// Ties use the normal approximation.
	if p := mannWhitneyP([]float64{1, 1, 1, 1, 1, 1}, []float64{2, 2, 2, 2, 2, 2}); p > 0.01 {
		t.Errorf("tied separated: p = %v", p)
	}
	if median([]float64{3, 1, 2}) != 2 || median([]float64{4, 1, 3, 2}) != 2.5 || median(nil) != 0 {
		t.Error("median")
	}
}

func f(v float64) *float64 { return &v }

// Requirements: 012/FR-005
func TestRegressionByMedianWithSignificance(t *testing.T) {
	base := &Report{Profile: "reference", Results: []Result{
		{Micro: "BenchmarkA", Measured: 100, Unit: "ns/op", Values: []float64{99, 100, 100, 101, 100, 100}},
		{Micro: "BenchmarkB", Measured: 100, Unit: "ns/op", Values: []float64{80, 120, 90, 110, 100, 100}},
		{Micro: "BenchmarkC", Measured: 100, Unit: "ns/op"},
		{BudgetID: "agent.cpu", Measured: 0.5, Unit: "percent_of_core"},
		{Micro: "BenchmarkUnit", Measured: 100, Unit: "B/op"},
	}}
	cur := []Result{
		{Micro: "BenchmarkA", Measured: 120, Unit: "ns/op", Values: []float64{119, 120, 120, 121, 120, 120}}, // +20 %, significant
		{Micro: "BenchmarkB", Measured: 112, Unit: "ns/op", Values: []float64{70, 150, 95, 130, 112, 112}},   // +12 %, noise
		{Micro: "BenchmarkC", Measured: 105, Unit: "ns/op"},                                                  // +5 %, under threshold
		{BudgetID: "agent.cpu", Measured: 0.6, Unit: "percent_of_core", Result: ResultPass},                  // +20 %, no samples
		{Micro: "BenchmarkUnit", Measured: 200, Unit: "ns/op"},                                               // different unit: not compared
		{Micro: "BenchmarkNew", Measured: 1, Unit: "ns/op"},
	}
	Compare(cur, base, 10)
	want := []bool{true, false, false, true, false, false}
	for i, r := range cur {
		if r.Regression != want[i] {
			t.Errorf("%s: regression %v, want %v (delta %v)", r.name(), r.Regression, want[i], r.DeltaPct)
		}
	}
	if *cur[0].DeltaPct != 20 || *cur[0].Previous != 100 || cur[4].Previous != nil || cur[5].DeltaPct != nil {
		t.Errorf("previous/delta: %+v %+v %+v", cur[0], cur[4], cur[5])
	}
	// BENCH_REGRESSION raises the threshold.
	cur2 := []Result{{Micro: "BenchmarkA", Measured: 120, Unit: "ns/op", Values: cur[0].Values}}
	Compare(cur2, base, 25)
	if cur2[0].Regression {
		t.Error("a 20 % change flagged with BENCH_REGRESSION=25")
	}
	// Improvements are never regressions.
	cur3 := []Result{{Micro: "BenchmarkA", Measured: 50, Unit: "ns/op"}}
	Compare(cur3, base, 10)
	if cur3[0].Regression || *cur3[0].DeltaPct != -50 {
		t.Errorf("improvement: %+v", cur3[0])
	}
}

// Requirements: 012/FR-005
func TestExitCodes(t *testing.T) {
	pass := Result{BudgetID: "a", Result: ResultPass}
	failR := Result{BudgetID: "b", Result: ResultFail}
	info := Result{BudgetID: "c", Result: ResultInfo}
	reg := Result{Micro: "BenchmarkA", Result: ResultInfo, Regression: true}
	for _, tc := range []struct {
		rs   []Result
		want int
	}{
		{[]Result{pass, info}, ExitPass},
		{[]Result{pass, reg}, ExitRegression},
		{[]Result{failR, reg}, ExitBudgetFail},
		{[]Result{failR}, ExitBudgetFail},
	} {
		if got := Summarize(tc.rs, nil).ExitCode(); got != tc.want {
			t.Errorf("%+v: exit %d, want %d", tc.rs, got, tc.want)
		}
	}
	s := Summarize([]Result{pass, failR, info, reg}, []string{"x"})
	if s.BudgetsPass != 1 || s.BudgetsFail != 1 || s.Informational != 1 || s.Regressions != 1 || s.NotMeasured != 1 {
		t.Errorf("summary %+v", s)
	}
}
