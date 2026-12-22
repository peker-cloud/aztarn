// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command bench runs the micro and system benchmarks, compares them with
// the constitution budgets (bench/budgets.yaml) and with the previous
// release report, and writes build/bench/report.{json,md} (spec 012
// FR-005, R-16, contracts/reports.md).
//
//	go run ./tools/bench all|micro|system
//
// Environment: BENCH_PROFILE (default reference), BENCH_REGRESSION
// (percent, default 10), BENCH_BASELINE (a report path; default the newest
// bench/reports/vX.Y.Z.json with the same profile; "none" disables the
// comparison), BENCH_PKGS (packages for micro benchmarks, default ./...),
// AZTARN_VERSION (version recorded in the report, default dev).
//
// Exit codes: 0 pass; 1 a budget failed; 3 regression only; 2 the run
// itself failed.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ExitError is the exit code when the benchmarks could not run.
const ExitError = 2

// Config is the run configuration from the command line and environment.
type Config struct {
	Root          string
	Mode          string // all, micro, system
	Profile       string
	RegressionPct float64
	Baseline      string // path, "" for automatic, "none"
	Pkgs          []string
	Version       string
	Commit        string
	Now           time.Time
	OutDir        string

	// Hooks for tests.
	micro  func(ctx context.Context, root string, pkgs []string, echo io.Writer) ([]Result, error)
	system func(ctx context.Context, env *SystemEnv, budgets []Budget) ([]Result, []string, error)
	host   Host
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	mode := "all"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(ExitError)
	}
	cfg, err := ConfigFromEnv(root, mode, os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(ExitError)
	}
	cfg.Commit = gitCommit(root)
	cfg.host = DetectHost(os.ReadFile)
	os.Exit(Run(ctx, cfg, os.Stdout, os.Stderr))
}

// ConfigFromEnv builds the configuration.
func ConfigFromEnv(root, mode string, getenv func(string) string) (*Config, error) {
	if mode != "all" && mode != "micro" && mode != "system" {
		return nil, fmt.Errorf("mode %q is not all, micro or system", mode)
	}
	c := &Config{
		Root: root, Mode: mode, Profile: "reference", RegressionPct: 10, Version: "dev",
		Pkgs: []string{"./..."}, Now: time.Now().UTC(), OutDir: filepath.Join(root, "build", "bench"),
	}
	if v := getenv("BENCH_PROFILE"); v != "" {
		c.Profile = v
	}
	if v := getenv("BENCH_REGRESSION"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 {
			return nil, fmt.Errorf("BENCH_REGRESSION=%q is not a non-negative percentage", v)
		}
		c.RegressionPct = f
	}
	c.Baseline = getenv("BENCH_BASELINE")
	if v := getenv("BENCH_PKGS"); v != "" {
		c.Pkgs = strings.Fields(v)
	}
	if v := getenv("AZTARN_VERSION"); v != "" {
		c.Version = v
	}
	return c, nil
}

func gitCommit(root string) string {
	cmd := exec.Command("git", "rev-parse", "--short", "HEAD")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

// Run executes the benchmarks and writes the reports; it returns the exit
// code.
func Run(ctx context.Context, c *Config, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "bench:", err)
		return ExitError
	}
	if c.micro == nil {
		c.micro = RunMicro
	}
	if c.system == nil {
		c.system = RunSystem
	}
	budgets, err := LoadBudgets(filepath.Join(c.Root, "bench", "budgets.yaml"))
	if err != nil {
		return fail(err)
	}
	profile, err := LoadProfile(filepath.Join(c.Root, "bench", "profiles", c.Profile+".yaml"))
	if err != nil {
		return fail(err)
	}
	rep := &Report{
		Schema: 1, Version: c.Version, Commit: c.Commit, Date: c.Now.Format(time.RFC3339),
		Profile: profile.Name, Host: c.host, Baseline: "none",
	}

	if c.Mode == "all" || c.Mode == "system" {
		res, notMeasured, err := c.system(ctx, &SystemEnv{Root: c.Root, Profile: profile}, budgets)
		if err != nil {
			return fail(err)
		}
		rep.Results = append(rep.Results, res...)
		rep.NotMeasured = notMeasured
	}
	if c.Mode == "all" || c.Mode == "micro" {
		res, err := c.micro(ctx, c.Root, c.Pkgs, stderr)
		if err != nil {
			return fail(err)
		}
		rep.Results = append(rep.Results, res...)
	}

	baseline := c.Baseline
	if baseline == "" {
		if baseline, err = FindBaseline(filepath.Join(c.Root, "bench", "reports"), profile.Name); err != nil {
			return fail(err)
		}
	}
	if baseline != "" && baseline != "none" {
		path := baseline
		if !filepath.IsAbs(path) {
			path = filepath.Join(c.Root, path)
		}
		prev, err := LoadReport(path)
		if err != nil {
			return fail(err)
		}
		if prev.Profile != profile.Name {
			return fail(fmt.Errorf("baseline %s was measured with profile %q, not %q", baseline, prev.Profile, profile.Name))
		}
		if prev.Host.Fingerprint != "" && rep.Host.Fingerprint != "" && prev.Host.Fingerprint != rep.Host.Fingerprint {
			fmt.Fprintf(stderr, "bench: baseline host %s differs from this host %s; changes may reflect the machine\n",
				prev.Host.Fingerprint, rep.Host.Fingerprint)
		}
		Compare(rep.Results, prev, c.RegressionPct)
		rep.Baseline = filepath.ToSlash(baseline)
	}
	rep.Summary = Summarize(rep.Results, rep.NotMeasured)

	if err := os.MkdirAll(c.OutDir, 0o755); err != nil {
		return fail(err)
	}
	if err := rep.WriteJSON(filepath.Join(c.OutDir, "report.json")); err != nil {
		return fail(err)
	}
	md := rep.Markdown()
	if err := os.WriteFile(filepath.Join(c.OutDir, "report.md"), []byte(md), 0o644); err != nil {
		return fail(err)
	}
	io.WriteString(stdout, md)
	code := rep.Summary.ExitCode()
	switch code {
	case ExitBudgetFail:
		fmt.Fprintln(stderr, "bench: a budget was not met (exit 1)")
	case ExitRegression:
		fmt.Fprintln(stderr, "bench: budgets met; regression against the baseline (exit 3)")
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return ExitError
	}
	return code
}
