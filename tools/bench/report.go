// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// Report is build/bench/report.json (contracts/reports.md, data-model.md
// Benchmark report).
type Report struct {
	Schema      int      `json:"schema"`
	Version     string   `json:"version"`
	Commit      string   `json:"commit"`
	Date        string   `json:"date"`
	Profile     string   `json:"profile"`
	Host        Host     `json:"host"`
	Baseline    string   `json:"baseline"`
	Results     []Result `json:"results"`
	NotMeasured []string `json:"not_measured,omitempty"` // budgets no registered benchmark produces yet
	Summary     Summary  `json:"summary"`
}

// Host describes the machine that ran the benchmarks (R-17).
type Host struct {
	Fingerprint string `json:"fingerprint"`
	Cores       int    `json:"cores"`
	Kernel      string `json:"kernel"`
	Go          string `json:"go"`
	Arch        string `json:"arch"`
	CPUFlags    string `json:"cpu_flags,omitempty"`
}

// Result is one budget or micro benchmark result.
type Result struct {
	BudgetID   string    `json:"budget_id,omitempty"`
	Micro      string    `json:"micro,omitempty"`
	Measured   float64   `json:"measured"`
	Unit       string    `json:"unit"`
	Allocs     *float64  `json:"allocs,omitempty"`
	Samples    int       `json:"samples"`
	Values     []float64 `json:"values,omitempty"` // kept for the significance test of the next run
	Threshold  string    `json:"threshold,omitempty"`
	Result     string    `json:"result"`
	Previous   *float64  `json:"previous"`
	DeltaPct   *float64  `json:"delta_pct"`
	Regression bool      `json:"regression"`
}

func (r Result) key() string {
	if r.BudgetID != "" {
		return "budget:" + r.BudgetID
	}
	return "micro:" + r.Micro
}

func (r Result) name() string {
	if r.BudgetID != "" {
		return r.BudgetID
	}
	return r.Micro
}

// Summary counts the results; its exit code is the exit code of the run.
type Summary struct {
	BudgetsPass   int `json:"budgets_pass"`
	BudgetsFail   int `json:"budgets_fail"`
	Informational int `json:"informational"`
	Regressions   int `json:"regressions"`
	NotMeasured   int `json:"not_measured"`
}

// LoadReport reads a report and rejects unknown schema versions.
func LoadReport(path string) (*Report, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if r.Schema != 1 {
		return nil, fmt.Errorf("%s: schema %d is not supported", path, r.Schema)
	}
	return &r, nil
}

var releaseRe = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)\.json$`)

// FindBaseline returns the newest release report in dir (by version) that
// was measured with the given profile, or "" when there is none.
func FindBaseline(dir, profile string) (string, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	type cand struct {
		path string
		ver  [3]int
	}
	var cs []cand
	for _, e := range ents {
		m := releaseRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		var v [3]int
		for i := range v {
			v[i], _ = strconv.Atoi(m[i+1])
		}
		cs = append(cs, cand{filepath.Join(dir, e.Name()), v})
	}
	sort.Slice(cs, func(i, j int) bool {
		a, b := cs[i].ver, cs[j].ver
		for k := range a {
			if a[k] != b[k] {
				return a[k] > b[k]
			}
		}
		return false
	})
	for _, c := range cs {
		r, err := LoadReport(c.path)
		if err != nil {
			return "", err
		}
		if r.Profile == profile {
			return filepath.ToSlash(c.path), nil
		}
	}
	return "", nil
}

// Fingerprint returns "sha256:" and the first 16 hex digits of a hash of
// the CPU model string, so reports from the same machine class compare.
func Fingerprint(cpuModel string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(cpuModel)))
	return "sha256:" + hex.EncodeToString(sum[:8])
}

// DetectHost fills Host from /proc on Linux and from the runtime elsewhere.
func DetectHost(readFile func(string) ([]byte, error)) Host {
	h := Host{Cores: runtime.NumCPU(), Go: runtime.Version(), Arch: runtime.GOARCH}
	model := runtime.GOOS + "/" + runtime.GOARCH
	if b, err := readFile("/proc/cpuinfo"); err == nil {
		for line := range strings.Lines(string(b)) {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "model name":
				model = strings.TrimSpace(v)
			case "flags":
				h.CPUFlags = strings.TrimSpace(v)
			}
		}
	}
	if b, err := readFile("/proc/sys/kernel/osrelease"); err == nil {
		h.Kernel = strings.TrimSpace(string(b))
	}
	h.Fingerprint = Fingerprint(model)
	return h
}

// WriteJSON writes the report with stable indentation.
func (r *Report) WriteJSON(path string) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func fmtNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Markdown renders report.md: one table with Budget | Threshold |
// Measured | Result | Previous | Change. The wording sticks to
// measurements (Principle XV).
func (r *Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Benchmark report %s\n\n", r.Version)
	fmt.Fprintf(&b, "- Commit: `%s`\n- Date: %s\n- Profile: `%s`\n- Host: `%s`, %d cores, kernel %s, %s\n- Baseline: %s\n\n",
		r.Commit, r.Date, r.Profile, r.Host.Fingerprint, r.Host.Cores, orDash(r.Host.Kernel), r.Host.Go, r.Baseline)
	b.WriteString("| Budget | Threshold | Measured | Result | Previous | Change |\n|---|---|---|---|---|---|\n")
	for _, res := range r.Results {
		result := res.Result
		if res.Regression && res.DeltaPct != nil {
			result += fmt.Sprintf(" regression (%+.1f%%)", *res.DeltaPct)
		}
		prev, change := "-", "-"
		if res.Previous != nil {
			prev = fmtNum(*res.Previous) + " " + res.Unit
		}
		if res.DeltaPct != nil {
			change = fmt.Sprintf("%+.1f%%", *res.DeltaPct)
		}
		fmt.Fprintf(&b, "| %s | %s | %s %s | %s | %s | %s |\n",
			res.name(), orDash(res.Threshold), fmtNum(res.Measured), res.Unit, result, prev, change)
	}
	for _, id := range r.NotMeasured {
		fmt.Fprintf(&b, "| %s | - | not measured yet | - | - | - |\n", id)
	}
	s := r.Summary
	fmt.Fprintf(&b, "\nBudgets passed %d, failed %d, informational %d, not measured %d; regressions %d.\n",
		s.BudgetsPass, s.BudgetsFail, s.Informational, s.NotMeasured, s.Regressions)
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
