// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/tools/reqcov"
)

// stream builds a go test -json stream from compact lines "action pkg test [output]".
func stream(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		parts := strings.SplitN(l, " ", 4)
		e := map[string]any{"Action": parts[0], "Package": parts[1]}
		if len(parts) > 2 && parts[2] != "-" {
			e["Test"] = parts[2]
		}
		if len(parts) > 3 {
			e["Output"] = parts[3] + "\n"
		}
		if parts[0] == "pass" || parts[0] == "fail" || parts[0] == "skip" {
			e["Elapsed"] = 0.5
		}
		j, _ := json.Marshal(e)
		b.Write(j)
		b.WriteByte('\n')
	}
	return b.String()
}

// Requirements: 012/FR-001
func TestSummarizeCountsTopLevelTests(t *testing.T) {
	s, _, out, err := summarize("unit", strings.NewReader(stream(
		"run p TestA",
		"pass p TestA",
		"run p TestB",
		"run p TestB/sub",
		"fail p TestB/sub",
		"output p TestB     x_test.go:9: boom",
		"fail p TestB",
		"skip p TestC",
		"fail p -",
		"pass q -",
	)))
	if err != nil {
		t.Fatal(err)
	}
	if s.Passed != 1 || s.Failed != 1 || s.Skipped != 1 || s.Status != "failed" {
		t.Errorf("suite %+v", s)
	}
	if out["p.TestA"] != reqcov.Pass || out["p.TestB"] != reqcov.Fail {
		t.Errorf("outcomes %v", out)
	}
	if s.DurationMS != 1000 {
		t.Errorf("duration %d", s.DurationMS)
	}
}

// Requirements: 012/FR-001
func TestSkippedSuiteNeverPassesSilently(t *testing.T) {
	s, _, _, _ := summarize("storage", strings.NewReader(stream(
		"run p TestPG",
		"output p TestPG === RUN   TestPG",
		"output p TestPG     pg.go:40: no PostgreSQL: set AZTARN_TEST_PG_DSN (docs/en/testing/prerequisites.md)",
		"output p TestPG --- SKIP: TestPG (0.00s)",
		"skip p TestPG",
		"pass p -",
	)))
	if s.Status != "skipped" || !strings.HasPrefix(s.SkipReason, "no PostgreSQL: set AZTARN_TEST_PG_DSN") {
		t.Errorf("suite %+v", s)
	}
	empty, _, _, _ := summarize("e2e", strings.NewReader(""))
	if empty.Status != "skipped" || empty.SkipReason == "" {
		t.Errorf("empty suite %+v", empty)
	}
	rep := &Report{Suites: []Suite{s}, Totals: Totals{SkippedSuites: 1}}
	if exitCode(rep, false) != 0 || exitCode(rep, true) != 2 {
		t.Error("STRICT=1 does not turn a skipped suite into exit 2")
	}
	partial, _, _, _ := summarize("storage", strings.NewReader(stream(
		"pass p TestSQLite",
		"output p TestPG     pg.go:40: no PostgreSQL: set AZTARN_TEST_PG_DSN",
		"skip p TestPG",
	)))
	if partial.Status != "passed" || !strings.HasPrefix(partial.SkipReason, "no PostgreSQL") {
		t.Errorf("partial skip: %+v", partial)
	}
	var buf bytes.Buffer
	printSummary(&buf, &Report{Suites: []Suite{partial}})
	if !strings.Contains(buf.String(), "skipped: no PostgreSQL") {
		t.Errorf("partial skip not shown:\n%s", buf.String())
	}
	if pr := (&Report{Suites: []Suite{partial}}); exitCode(pr, false) != 0 || exitCode(pr, true) != 2 {
		t.Error("STRICT=1 does not fail a skipped test inside a passing suite")
	}
	rep.Totals.Failed = 1
	if exitCode(rep, true) != 1 {
		t.Error("failure does not exit 1")
	}
}

// Requirements: 012/FR-001
func TestBuildFailureCountsAsFailure(t *testing.T) {
	s, _, _, _ := summarize("unit", strings.NewReader(
		"# example.com/broken\nbroken.go:3:1: syntax error\n"+stream("fail example.com/broken -")))
	if s.Status != "failed" || s.Failed != 1 || !strings.Contains(s.Failures[0], "syntax error") {
		t.Errorf("suite %+v", s)
	}
}

// Requirements: 012/FR-001, 012/FR-002
func TestGoldenResultsAndReport(t *testing.T) {
	s, golden, _, _ := summarize("golden", strings.NewReader(stream(
		"run g TestGolden",
		"pass g TestGolden/case-a/packets",
		"skip g TestGolden/case-a/assembly",
		"output g TestGolden/case-b/packets     golden_test.go:41: unreviewed",
		"output g TestGolden/case-b/packets         golden: unreviewed: set reviewed: true",
		"fail g TestGolden/case-b/packets",
		"fail g TestGolden/case-c/counters",
		"fail g TestGolden/case-b",
		"fail g TestGolden",
	)))
	want := map[string]string{"case-a/packets": "passed", "case-a/assembly": "pending", "case-b/packets": "unreviewed", "case-c/counters": "failed"}
	if len(golden) != len(want) {
		t.Fatalf("golden %v", golden)
	}
	for _, g := range golden {
		if want[g.Case+"/"+g.Stage] != g.Result {
			t.Errorf("%s/%s = %s", g.Case, g.Stage, g.Result)
		}
	}
	rep := &Report{
		Schema: 1, Seed: 42, Suites: []Suite{s}, Golden: golden,
		Requirements: []reqcov.Coverage{{ID: "012/FR-002", Status: reqcov.Covered}, {ID: "001/FR-001", Status: reqcov.Pending}},
	}
	var buf bytes.Buffer
	printSummary(&buf, rep)
	for _, w := range []string{"SUITE         RESULT", "golden", "REQUIREMENTS  covered 1  failing 0  uncovered (enforced) 0  pending 1", "GOLDEN        passed 1  failed 1  pending 1  unreviewed 1", "seed 42", "FAIL [golden] g.TestGolden"} {
		if !strings.Contains(buf.String(), w) {
			t.Errorf("summary lacks %q:\n%s", w, buf.String())
		}
	}
	j, _ := json.Marshal(rep)
	for _, w := range []string{`"schema":1`, `"suite":"golden"`, `"status":"failed"`, `"result":"unreviewed"`, `"spec_status"`} {
		if !bytes.Contains(j, []byte(w)) {
			t.Errorf("report JSON lacks %s: %s", w, j)
		}
	}
}
