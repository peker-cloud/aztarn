// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"
)

// Requirements: 012/FR-002
func TestGoldenCheckReportsBadAndUnreviewedCases(t *testing.T) {
	root := writeTree(t, map[string]string{
		"specs/012-x/spec.md":                          "**Status**: Implementing\n\n- **FR-002**: golden.\n",
		"testdata/golden/no-case-file/expected/a.yaml": "a: 1\n",
		"testdata/golden/bad-req/case.yaml": `id: bad-req
description: d
origin: synthetic
requirements: [012/FR-099]
reviewed: false
`,
	})
	r := checkGolden(root)
	if r.OK {
		t.Fatal("check passed")
	}
	got := strings.Join(r.Lines, "\n")
	for _, want := range []string{"no-case-file", `requirement "012/FR-099" does not exist`, "bad-req is unreviewed", "no expected file", "capture.pcapng"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}
