// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"fmt"
	"os"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// Budget is one entry of bench/budgets.yaml (data-model.md Budget).
type Budget struct {
	ID            string  `yaml:"id"`
	Metric        string  `yaml:"metric"`
	Comparator    string  `yaml:"comparator"` // lt, le, eq
	Value         float64 `yaml:"value"`
	Unit          string  `yaml:"unit"`
	Source        string  `yaml:"source"`
	Informational bool    `yaml:"informational"`
}

type budgetsFile struct {
	Schema  int      `yaml:"schema"`
	Budgets []Budget `yaml:"budgets"`
}

// LoadBudgets reads and validates bench/budgets.yaml.
func LoadBudgets(path string) ([]Budget, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f budgetsFile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Schema != 1 {
		return nil, fmt.Errorf("%s: schema %d is not supported", path, f.Schema)
	}
	seen := map[string]bool{}
	for _, bu := range f.Budgets {
		switch {
		case bu.ID == "" || bu.Metric == "" || bu.Unit == "":
			return nil, fmt.Errorf("%s: budget %q needs id, metric and unit", path, bu.ID)
		case seen[bu.ID]:
			return nil, fmt.Errorf("%s: budget %q appears twice", path, bu.ID)
		case bu.Comparator != "lt" && bu.Comparator != "le" && bu.Comparator != "eq":
			return nil, fmt.Errorf("%s: budget %q: comparator %q is not lt, le or eq", path, bu.ID, bu.Comparator)
		}
		seen[bu.ID] = true
	}
	return f.Budgets, nil
}

// Threshold is the human form of the budget, for example "< 1".
func (b Budget) Threshold() string {
	op := map[string]string{"lt": "<", "le": "≤", "eq": "="}[b.Comparator]
	return op + " " + strconv.FormatFloat(b.Value, 'f', -1, 64)
}

// Within reports whether a measured value meets the budget.
func (b Budget) Within(measured float64) bool {
	switch b.Comparator {
	case "lt":
		return measured < b.Value
	case "le":
		return measured <= b.Value
	default:
		return measured == b.Value
	}
}

// Result returns pass, fail or info for a measured value. Informational
// budgets are reported and never fail.
func (b Budget) Result(measured float64) string {
	switch {
	case b.Informational:
		return ResultInfo
	case b.Within(measured):
		return ResultPass
	default:
		return ResultFail
	}
}
