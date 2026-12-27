// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const repo = "../.."

// rowBudget ties one budget ID to the constitution row that sets it and
// to how its value is read from the row's text.
type rowBudget struct {
	id    string
	re    *regexp.Regexp // first group is the number, unless fixed is set
	scale float64        // multiplier from the constitution's unit to the budget's
	fixed *float64       // value fixed by the plan for wording without a number
}

func fixedValue(v float64) *float64 { return &v }

// constitutionRows maps each row of the "Performance and Resource Budgets"
// table (by its Component cell) to the budgets it sets. A new row, or a
// new number in a row, makes the test fail until budgets.yaml and this
// map are updated together.
// specSource is the source of a budget set by a specification's success
// criterion instead of the constitution, such as "spec 001 SC-005".
var specSource = regexp.MustCompile(`^spec \d{3} (SC|FR)-\d{3}$`)

var constitutionRows = map[string][]rowBudget{
	"Agent, 100 concurrent calls (~10,000 RTP packets/s)": {
		{id: "agent.cpu", re: regexp.MustCompile(`Below (\d+)% of one CPU core on average`), scale: 1},
		{id: "agent.rss", re: regexp.MustCompile(`below (\d+) MB resident memory`), scale: 1},
		{id: "agent.disk_writes", re: regexp.MustCompile(`zero disk writes`), fixed: fixedValue(0)},
	},
	"Agent network to collector": {
		{id: "agent.net_per_call", re: regexp.MustCompile(`A few kilobytes per second per active call`), fixed: fixedValue(4096)},
	},
	"Collector + PostgreSQL on 2 vCPU / 4 GB": {
		{id: "collector.sustain_drops", re: regexp.MustCompile(`Sustain 5,000 concurrent calls and 50 new calls per second without drops`), fixed: fixedValue(0)},
	},
	"Live latency": {
		{id: "live.latency", re: regexp.MustCompile(`Under (\d+) seconds`), scale: 1000},
	},
	"Open a call": {
		{id: "call.open_p95", re: regexp.MustCompile(`Under (\d+) ms at p95`), scale: 1},
	},
	"Time-bounded search (1 day, 2.4 million calls)": {
		{id: "search.1d_p95", re: regexp.MustCompile(`Under (\d+) ms at p95`), scale: 1},
	},
	"Idle footprint": {
		{id: "collector.idle_rss", re: regexp.MustCompile(`under (\d+) MB resident memory when idle`), scale: 1},
	},
	"Storage": {
		{id: "storage.bytes_per_call", re: regexp.MustCompile(`a few kilobytes per call including detail, to be measured and documented`), fixed: fixedValue(8192)},
	},
}

// budgetTable returns the Component → Budget cells of the constitution's
// budget table.
func budgetTable(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile(repo + "/docs/speckit/constitution.md")
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(b), "## Performance and Resource Budgets")
	if !ok {
		t.Fatal("constitution has no Performance and Resource Budgets section")
	}
	rows := map[string]string{}
	inTable := false
	for line := range strings.Lines(after) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "## ") {
			break
		}
		if !strings.HasPrefix(line, "|") {
			if inTable {
				break
			}
			continue
		}
		inTable = true
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) != 2 {
			t.Fatalf("budget row with %d cells: %q", len(cells), line)
		}
		comp, budget := strings.TrimSpace(cells[0]), strings.TrimSpace(cells[1])
		if comp == "Component" || strings.HasPrefix(comp, "---") {
			continue
		}
		rows[comp] = budget
	}
	return rows
}

// Requirements: 012/FR-005
func TestBudgetsMatchConstitution(t *testing.T) {
	rows := budgetTable(t)
	budgets, err := LoadBudgets(repo + "/bench/budgets.yaml")
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Budget{}
	for _, b := range budgets {
		byID[b.ID] = b
	}
	covered := map[string]bool{}
	for comp, text := range rows {
		rbs, ok := constitutionRows[comp]
		if !ok {
			t.Errorf("constitution budget %q has no entry in bench/budgets.yaml (add it there and here)", comp)
			continue
		}
		for _, rb := range rbs {
			m := rb.re.FindStringSubmatch(text)
			if m == nil {
				t.Errorf("constitution budget %q changed: %q no longer says %q; update bench/budgets.yaml", comp, text, rb.re)
				continue
			}
			want := 0.0
			if rb.fixed != nil {
				want = *rb.fixed
			} else {
				n, _ := strconv.ParseFloat(m[1], 64)
				want = n * rb.scale
			}
			b, ok := byID[rb.id]
			switch {
			case !ok:
				t.Errorf("bench/budgets.yaml has no %s (constitution: %q)", rb.id, comp)
			case b.Value != want:
				t.Errorf("%s is %v in bench/budgets.yaml, %v in the constitution", rb.id, b.Value, want)
			case b.Source != "constitution":
				t.Errorf("%s: source %q", rb.id, b.Source)
			}
			covered[rb.id] = true
		}
		// A number in the row that no budget reads is a budget without an
		// entry (for example a new "and under N ms" clause).
		for _, n := range regexp.MustCompile(`\d[\d,.]*`).FindAllString(text, -1) {
			used := false
			for _, rb := range rbs {
				if strings.Contains(rb.re.String(), n) || rb.re.MatchString(text) && strings.Contains(rb.re.FindString(text), n) {
					used = true
				}
			}
			if !used {
				t.Errorf("constitution budget %q mentions %s, which no budget in bench/budgets.yaml covers", comp, n)
			}
		}
	}
	for _, b := range budgets {
		switch {
		case covered[b.ID]:
		case specSource.MatchString(b.Source):
			// A success criterion of a specification (for example 001
			// SC-005), not a constitution budget.
		default:
			t.Errorf("bench/budgets.yaml has %s, which no constitution row or specification criterion sets", b.ID)
		}
	}
	if !byID["storage.bytes_per_call"].Informational {
		t.Error("storage.bytes_per_call must be informational (to be measured and documented)")
	}
}

// Requirements: 012/FR-005
func TestReferenceProfileNamesNoVendor(t *testing.T) {
	p, err := LoadProfile(repo + "/bench/profiles/reference.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "reference" || p.Hardware.CoresPhysical != 4 || p.CollectorLimits.CPUs != 2 || p.CollectorLimits.MemoryGB != 4 ||
		p.Rates.AgentConcurrentCalls != 100 || p.Rates.CollectorNewCPS != 50 || p.Dataset.CallsTargetDay != 2400000 {
		t.Errorf("reference profile %+v", p)
	}
	b, _ := os.ReadFile(repo + "/bench/profiles/reference.yaml")
	for _, w := range []string{"intel", "amd ", "ryzen", "xeon", "epyc", "core i", "graviton", "aws", "azure", "gcp"} {
		if strings.Contains(strings.ToLower(string(b)), w) {
			t.Errorf("reference profile names %q", w)
		}
	}
}
