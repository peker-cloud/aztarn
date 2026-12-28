// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build golden

package golden_test

import (
	"testing"

	_ "github.com/peker-cloud/aztarn/internal/agent/pipeline/goldenstage"
	_ "github.com/peker-cloud/aztarn/internal/analysis/goldenstage"
	_ "github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	_ "github.com/peker-cloud/aztarn/internal/correlation/goldenstage"
	"github.com/peker-cloud/aztarn/internal/golden"
	// Features that register golden stages are imported here, so the
	// suite runs every stage on every case.
)

// TestGolden runs every registered stage on every case in testdata/golden.
// Subtests are named <case>/<expected file stem>; a pending stage is
// skipped with "pending (stage not implemented)", an unreviewed case fails.
//
// Requirements: 012/FR-002
func TestGolden(t *testing.T) {
	cases, errs := golden.LoadCorpus("../../testdata/golden")
	for _, err := range errs {
		t.Error(err)
	}
	if len(cases) == 0 {
		t.Fatal("no golden cases found in testdata/golden")
	}
	for _, c := range cases {
		t.Run(c.ID, func(t *testing.T) {
			for _, err := range c.Validate(golden.ValidateOptions{}) {
				t.Error(err)
			}
			for _, r := range golden.Run(c) {
				t.Run(r.Stage, func(t *testing.T) {
					switch r.Status {
					case golden.Passed:
					case golden.Pending:
						t.Skip(r.Detail)
					default:
						t.Fatalf("%s\n%s", r.Status, r.Detail)
					}
				})
			}
		})
	}
}
