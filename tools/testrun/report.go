// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/peker-cloud/aztarn/tools/reqcov"
)

// event is one line of `go test -json` (cmd/test2json).
type event struct {
	Action  string
	Package string
	Test    string
	Elapsed float64
	Output  string
}

// Suite is one suite's entry in the report (data-model.md, Test suite run).
type Suite struct {
	Suite      string `json:"suite"`
	Status     string `json:"status"` // passed, failed, skipped
	Passed     int    `json:"passed"`
	Failed     int    `json:"failed"`
	Skipped    int    `json:"skipped"`
	DurationMS int64  `json:"duration_ms"`
	SkipReason string `json:"skip_reason,omitempty"`
	// Failures lists failing tests (package.Test) for the console.
	Failures []string `json:"-"`
}

// GoldenResult is one case and stage (contracts/reports.md, golden[]).
type GoldenResult struct {
	Case   string `json:"case"`
	Stage  string `json:"stage"`
	Result string `json:"result"`
}

// Totals summarizes the report.
type Totals struct {
	Passed            int `json:"passed"`
	Failed            int `json:"failed"`
	SkippedSuites     int `json:"skipped_suites"`
	UncoveredEnforced int `json:"uncovered_enforced"`
	Pending           int `json:"pending"`
}

// Report is build/test-report.json (contracts/reports.md).
type Report struct {
	Schema       int               `json:"schema"`
	Commit       string            `json:"commit"`
	Go           string            `json:"go"`
	OS           string            `json:"os"`
	Kernel       string            `json:"kernel"`
	Seed         int64             `json:"seed"`
	Suites       []Suite           `json:"suites"`
	Golden       []GoldenResult    `json:"golden"`
	Requirements []reqcov.Coverage `json:"requirements"`
	Totals       Totals            `json:"totals"`
}

var locRe = regexp.MustCompile(`^\s*\S+\.go:\d+: `)

// summarize reads one suite's `go test -json` stream. It returns the suite
// result, the golden results (for the golden suite) and the outcome of
// every top-level test keyed "<package>.<Test>".
func summarize(name string, stream io.Reader) (Suite, []GoldenResult, map[string]reqcov.Outcome, error) {
	s := Suite{Suite: name}
	outcomes := map[string]reqcov.Outcome{}
	output := map[string][]string{} // package.Test → output lines
	var golden []GoldenResult
	var skipReasons []string
	pkgFailedWithoutTests := map[string]bool{}
	pkgTestFailed := map[string]bool{}
	var buildOutput []string
	var elapsed float64

	sc := bufio.NewScanner(stream)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var e event
		if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &e) != nil {
			buildOutput = append(buildOutput, string(line))
			continue
		}
		key := e.Package + "." + e.Test
		switch e.Action {
		case "output":
			if e.Test != "" {
				output[key] = append(output[key], strings.TrimRight(e.Output, "\n"))
			}
		case "build-output":
			buildOutput = append(buildOutput, strings.TrimRight(e.Output, "\n"))
		case "pass", "fail", "skip":
			if e.Test == "" {
				if e.Action == "fail" && !pkgTestFailed[e.Package] {
					pkgFailedWithoutTests[e.Package] = true
				}
				elapsed += e.Elapsed
				continue
			}
			if strings.HasPrefix(e.Test, "TestGolden/") {
				if g, ok := goldenResult(e, output[key]); ok {
					golden = append(golden, g)
				}
			}
			if strings.Contains(e.Test, "/") {
				continue // subtests are reported through their parent
			}
			switch e.Action {
			case "pass":
				s.Passed++
				outcomes[key] = reqcov.Pass
			case "fail":
				s.Failed++
				pkgTestFailed[e.Package] = true
				outcomes[key] = reqcov.Fail
				s.Failures = append(s.Failures, key)
			case "skip":
				s.Skipped++
				if r := skipMessage(output[key]); r != "" {
					skipReasons = append(skipReasons, r)
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return s, nil, nil, err
	}
	for pkg := range pkgFailedWithoutTests {
		if !pkgTestFailed[pkg] {
			s.Failed++
			msg := pkg + " (build or setup failure)"
			if len(buildOutput) > 0 {
				msg += ": " + strings.Join(buildOutput, " | ")
			}
			s.Failures = append(s.Failures, msg)
		}
	}
	s.DurationMS = int64(elapsed * 1000)
	switch {
	case s.Failed > 0:
		s.Status = "failed"
	case s.Passed == 0 && s.Skipped > 0:
		s.Status = "skipped"
		s.SkipReason = skipReasons[0]
	case s.Passed == 0:
		s.Status = "skipped"
		s.SkipReason = "no tests ran in this suite"
	default:
		s.Status = "passed"
		if len(skipReasons) > 0 {
			s.SkipReason = skipReasons[0] // some tests skipped: shown, and fails STRICT=1
		}
	}
	return s, golden, outcomes, nil
}

// skipMessage extracts the t.Skip message from a test's output lines.
func skipMessage(lines []string) string {
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "=== ") || strings.HasPrefix(t, "--- ") {
			continue
		}
		return locRe.ReplaceAllString(t, "")
	}
	return ""
}

// goldenResult maps a TestGolden/<case>/<stage> subtest to a result.
func goldenResult(e event, out []string) (GoldenResult, bool) {
	parts := strings.SplitN(e.Test, "/", 3)
	if len(parts) != 3 {
		return GoldenResult{}, false
	}
	g := GoldenResult{Case: parts[1], Stage: parts[2]}
	switch e.Action {
	case "pass":
		g.Result = "passed"
	case "skip":
		g.Result = "pending"
	case "fail":
		g.Result = "failed"
		if strings.Contains(strings.Join(out, "\n"), "golden: unreviewed") {
			g.Result = "unreviewed"
		}
	}
	return g, true
}

// printSummary writes the console summary (contracts/reports.md).
func printSummary(w io.Writer, r *Report) {
	fmt.Fprintf(w, "%-13s %-9s %5s %5s %5s  %s\n", "SUITE", "RESULT", "PASS", "FAIL", "SKIP", "TIME")
	for _, s := range r.Suites {
		if s.Status == "skipped" {
			fmt.Fprintf(w, "%-13s %-9s %5s %5s %5s  %s\n", s.Suite, "SKIPPED", "-", "-", "-", s.SkipReason)
			continue
		}
		fmt.Fprintf(w, "%-13s %-9s %5d %5d %5d  %.1fs\n", s.Suite, s.Status, s.Passed, s.Failed, s.Skipped, float64(s.DurationMS)/1000)
		if s.Skipped > 0 && s.SkipReason != "" {
			fmt.Fprintf(w, "%-13s   skipped: %s\n", "", s.SkipReason)
		}
	}
	counts := map[string]int{}
	for _, c := range r.Requirements {
		counts[c.Status]++
	}
	fmt.Fprintf(w, "\nREQUIREMENTS  covered %d  failing %d  uncovered (enforced) %d  pending %d\n",
		counts[reqcov.Covered], counts[reqcov.Failing], counts[reqcov.Uncovered], counts[reqcov.Pending])
	g := map[string]int{}
	for _, x := range r.Golden {
		g[x.Result]++
	}
	fmt.Fprintf(w, "GOLDEN        passed %d  failed %d  pending %d  unreviewed %d\n", g["passed"], g["failed"], g["pending"], g["unreviewed"])
	fmt.Fprintf(w, "seed %d\n", r.Seed)
	for _, s := range r.Suites {
		for _, f := range s.Failures {
			fmt.Fprintf(w, "FAIL [%s] %s\n", s.Suite, f)
		}
	}
}

// exitCode follows contracts/make-targets.md: 1 on any failure, 2 when a
// suite or a top-level test was skipped under STRICT=1, 0 otherwise.
func exitCode(r *Report, strict bool) int {
	if r.Totals.Failed > 0 {
		return 1
	}
	for _, s := range r.Suites {
		if s.Status == "failed" {
			return 1
		}
	}
	if strict && r.Totals.SkippedSuites > 0 {
		return 2
	}
	for _, s := range r.Suites {
		if strict && s.Skipped > 0 {
			return 2 // a skipped test is a missing prerequisite too
		}
	}
	return 0
}
