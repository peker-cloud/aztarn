// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build golden

package pipeline_test

import (
	"bytes"
	"testing"

	_ "github.com/peker-cloud/aztarn/internal/agent/pipeline/goldenstage"
	"github.com/peker-cloud/aztarn/internal/golden"
)

// TestGoldenStages checks that the agent's stages are registered and
// deterministic: two runs over every case give the same bytes, and they
// match the expected files whether or not the case was reviewed yet.
//
// Requirements: 001/FR-006, 001/FR-008, 001/FR-010, 001/FR-011, 001/FR-013
func TestGoldenStages(t *testing.T) {
	cases, errs := golden.LoadCorpus("../../../testdata/golden")
	for _, err := range errs {
		t.Error(err)
	}
	for _, name := range []string{"sip", "counters", "rtcp", "dialogs"} {
		st, ok := golden.Lookup(name)
		if !ok {
			t.Fatalf("stage %s not registered", name)
		}
		for _, c := range cases {
			t.Run(c.ID+"/"+name, func(t *testing.T) {
				a, err := golden.Actual(c, st, "")
				if err != nil {
					t.Fatal(err)
				}
				b, _ := golden.Actual(c, st, "")
				if !bytes.Equal(a, b) {
					t.Fatal("stage is not deterministic")
				}
				files, _ := c.ExpectedFiles()
				for _, f := range files {
					if f == name+".yaml" {
						want, err := readExpected(c, f)
						if err != nil {
							t.Fatal(err)
						}
						if !bytes.Equal(a, want) {
							t.Errorf("differs from expected/%s:\n%s", f, golden.Diff("expected", "actual", string(want), string(a)))
						}
					}
				}
			})
		}
	}
}
