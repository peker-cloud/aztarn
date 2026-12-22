// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeReport(t *testing.T, dir, name, profile string, measured float64) {
	t.Helper()
	r := &Report{
		Schema: 1, Version: strings.TrimSuffix(strings.TrimPrefix(name, "v"), ".json"), Profile: profile,
		Results: []Result{{Micro: "BenchmarkA", Measured: measured, Unit: "ns/op", Result: ResultInfo}},
	}
	if err := r.WriteJSON(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
}

// Requirements: 012/FR-005
func TestBaselineSelectionByProfile(t *testing.T) {
	dir := t.TempDir()
	writeReport(t, dir, "v0.2.0.json", "reference", 1)
	writeReport(t, dir, "v0.10.0.json", "reference", 2) // newer than 0.9 by version, not by name
	writeReport(t, dir, "v0.9.0.json", "reference", 3)
	writeReport(t, dir, "v0.11.0.json", "laptop", 4)
	os.WriteFile(filepath.Join(dir, "v0.12.0.md"), []byte("x"), 0o644)
	got, err := FindBaseline(dir, "reference")
	if err != nil || filepath.Base(got) != "v0.10.0.json" {
		t.Errorf("reference baseline %q %v", got, err)
	}
	if got, _ := FindBaseline(dir, "laptop"); filepath.Base(got) != "v0.11.0.json" {
		t.Errorf("laptop baseline %q", got)
	}
	if got, _ := FindBaseline(dir, "other"); got != "" {
		t.Errorf("no baseline expected, got %q", got)
	}
	if got, err := FindBaseline(filepath.Join(dir, "missing"), "reference"); got != "" || err != nil {
		t.Errorf("missing dir: %q %v", got, err)
	}
	os.WriteFile(filepath.Join(dir, "v9.0.0.json"), []byte(`{"schema": 2}`), 0o644)
	if _, err := FindBaseline(dir, "reference"); err == nil {
		t.Error("unknown schema accepted")
	}
}

// Requirements: 012/FR-005
func TestHostFingerprint(t *testing.T) {
	files := map[string]string{
		"/proc/cpuinfo":              "processor\t: 0\nmodel name\t: Example CPU @ 3.00GHz\nflags\t\t: fpu sse2 avx2\n",
		"/proc/sys/kernel/osrelease": "6.8.0-generic\n",
	}
	read := func(p string) ([]byte, error) {
		if s, ok := files[p]; ok {
			return []byte(s), nil
		}
		return nil, os.ErrNotExist
	}
	h := DetectHost(read)
	if h.Fingerprint != Fingerprint("Example CPU @ 3.00GHz") || !strings.HasPrefix(h.Fingerprint, "sha256:") || len(h.Fingerprint) != 7+16 {
		t.Errorf("fingerprint %q", h.Fingerprint)
	}
	if h.Kernel != "6.8.0-generic" || h.CPUFlags != "fpu sse2 avx2" || h.Cores < 1 || h.Go == "" {
		t.Errorf("host %+v", h)
	}
	if Fingerprint("Example CPU @ 3.00GHz") == Fingerprint("Another CPU") {
		t.Error("different CPUs share a fingerprint")
	}
}

// runFixture runs the tool with stubbed micro and system halves.
func runFixture(t *testing.T, mode string, env map[string]string, micro []Result, system []Result) (int, *Report, string) {
	t.Helper()
	root, _ := filepath.Abs(repo)
	c, err := ConfigFromEnv(root, mode, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	c.OutDir = t.TempDir()
	c.Version, c.Commit = "dev", "abc1234"
	c.Now = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	c.host = Host{Fingerprint: "sha256:0123456789abcdef", Cores: 4, Kernel: "6.8.0", Go: "go1.27.1"}
	c.micro = func(context.Context, string, []string, io.Writer) ([]Result, error) { return micro, nil }
	c.system = func(_ context.Context, _ *SystemEnv, budgets []Budget) ([]Result, []string, error) {
		seen := map[string]bool{}
		for _, r := range system {
			seen[r.BudgetID] = true
		}
		var nm []string
		for _, b := range budgets {
			if !seen[b.ID] && b.Source == "constitution" { // the reference profile's budgets
				nm = append(nm, b.ID)
			}
		}
		return system, nm, nil
	}
	var out, errb bytes.Buffer
	code := Run(context.Background(), c, &out, &errb)
	b, err := os.ReadFile(filepath.Join(c.OutDir, "report.json"))
	if err != nil {
		t.Fatalf("exit %d, %s: %v", code, errb.String(), err)
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	md, _ := os.ReadFile(filepath.Join(c.OutDir, "report.md"))
	return code, &r, string(md)
}

// Requirements: 012/FR-005
func TestReportsJSONAndMarkdown(t *testing.T) {
	micro := []Result{
		{Micro: "BenchmarkDecodeRTPFrame", Measured: 260, Unit: "ns/op", Samples: 6, Values: []float64{258, 259, 260, 260, 261, 262}, Result: ResultInfo, Allocs: f(2)},
		{Micro: "BenchmarkDecodeSIP", Measured: 250, Unit: "ns/op", Samples: 6, Values: []float64{249, 250, 250, 250, 251, 252}, Result: ResultInfo},
	}
	system := []Result{
		{BudgetID: "agent.cpu", Measured: 0.62, Unit: "percent_of_core", Samples: 120, Threshold: "< 1", Result: ResultPass},
	}
	code, r, md := runFixture(t, "all", map[string]string{"BENCH_BASELINE": "testdata/bench/baseline-faster.json"}, micro, system)
	if code != ExitRegression {
		t.Errorf("exit %d against a faster baseline, want %d", code, ExitRegression)
	}
	if r.Schema != 1 || r.Profile != "reference" || r.Commit != "abc1234" || r.Date != "2026-12-19T10:00:00Z" ||
		r.Host.Fingerprint == "" || r.Baseline != "testdata/bench/baseline-faster.json" {
		t.Errorf("report header %+v", r)
	}
	if len(r.Results) != 3 || !r.Results[1].Regression || !r.Results[2].Regression || r.Results[0].Regression {
		t.Errorf("results %+v", r.Results)
	}
	if r.Summary.BudgetsPass != 1 || r.Summary.Regressions != 2 || r.Summary.NotMeasured != 9 || len(r.NotMeasured) != 9 {
		t.Errorf("summary %+v not measured %v", r.Summary, r.NotMeasured)
	}
	for _, want := range []string{
		"| Budget | Threshold | Measured | Result | Previous | Change |",
		"| agent.cpu | < 1 | 0.62 percent_of_core | pass | - | - |",
		"| BenchmarkDecodeSIP | - | 250 ns/op | info regression (+24900.0%) | 1 ns/op | +24900.0% |",
		"| live.latency | - | not measured yet |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("report.md lacks %q:\n%s", want, md)
		}
	}
	for _, banned := range []string{"good", "bad", "healthy", "poor"} {
		if strings.Contains(strings.ToLower(md), banned) {
			t.Errorf("report.md uses %q", banned)
		}
	}

	// A failed budget wins over a regression.
	system[0] = Result{BudgetID: "agent.cpu", Measured: 1.5, Unit: "percent_of_core", Threshold: "< 1", Result: ResultFail}
	if code, _, _ := runFixture(t, "all", map[string]string{"BENCH_BASELINE": "testdata/bench/baseline-faster.json"}, micro, system); code != ExitBudgetFail {
		t.Errorf("exit %d with a failed budget", code)
	}
	// Without a baseline nothing is a regression; micro mode leaves the
	// budgets out of the not-measured list.
	code, r, _ = runFixture(t, "micro", map[string]string{"BENCH_BASELINE": "none"}, micro, nil)
	if code != ExitPass || r.Baseline != "none" || r.Summary.NotMeasured != 0 || r.Results[0].Previous != nil {
		t.Errorf("micro without baseline: exit %d %+v", code, r.Summary)
	}
}

// Requirements: 012/FR-005
func TestConfigFromEnv(t *testing.T) {
	env := map[string]string{"BENCH_PROFILE": "laptop", "BENCH_REGRESSION": "15", "BENCH_PKGS": "./internal/netpkt ./internal/hep"}
	c, err := ConfigFromEnv("/r", "micro", func(k string) string { return env[k] })
	if err != nil || c.Profile != "laptop" || c.RegressionPct != 15 || len(c.Pkgs) != 2 {
		t.Errorf("%+v %v", c, err)
	}
	if _, err := ConfigFromEnv("/r", "everything", func(string) string { return "" }); err == nil {
		t.Error("unknown mode accepted")
	}
	if _, err := ConfigFromEnv("/r", "all", func(k string) string { return map[string]string{"BENCH_REGRESSION": "-1"}[k] }); err == nil {
		t.Error("negative BENCH_REGRESSION accepted")
	}
}

// Requirements: 012/FR-005
func TestParseBenchOutput(t *testing.T) {
	out := `goos: linux
goarch: amd64
pkg: github.com/peker-cloud/aztarn/internal/netpkt
BenchmarkDecodeRTPFrame-8   	 4567890	       263.0 ns/op	 813.69 MB/s	     244 B/op	       2 allocs/op
BenchmarkDecodeRTPFrame-8   	 4567890	       261.0 ns/op	 820.00 MB/s	     244 B/op	       2 allocs/op
BenchmarkDecodeRTPFrame-16  	 4567890	       265.0 ns/op	 810.00 MB/s	     244 B/op	       2 allocs/op
PASS
ok  	github.com/peker-cloud/aztarn/internal/netpkt	3.1s
`
	s, order, err := ParseBench(strings.NewReader(out), nil)
	if err != nil {
		t.Fatal(err)
	}
	rs := MicroResults(s, order)
	if len(rs) != 1 || rs[0].Micro != "BenchmarkDecodeRTPFrame" || rs[0].Measured != 263 || rs[0].Samples != 3 || *rs[0].Allocs != 2 {
		t.Errorf("parsed %+v", rs)
	}
	if args := strings.Join(microArgs([]string{"./..."}), " "); args != "test -run ^$ -bench . -benchmem -count=6 ./..." {
		t.Errorf("go %s", args)
	}
}
