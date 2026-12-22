// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os"
	"strings"
	"testing"
)

const licensesFixture = `
modules:
  - path: go.yaml.in/yaml/v3
    license: MIT AND Apache-2.0
  - path: golang.org/x/...
    license: BSD-3-Clause
  - path: example.com/dual
    license: GPL-2.0-only OR MIT
  - path: example.com/gpl2
    license: GPL-2.0-only
  - path: example.com/sspl
    license: SSPL-1.0
  - path: example.com/busl
    license: BUSL-1.1
  - path: example.com/elastic
    license: Elastic-2.0
  - path: example.com/commons
    license: Apache-2.0 AND Commons-Clause
`

// Requirements: 011/FR-018
func TestLicensesAcceptedAndRejected(t *testing.T) {
	list := []string{
		"github.com/peker-cloud/aztarn",
		"go.yaml.in/yaml/v3 v3.0.6",
		"golang.org/x/sys v0.30.0",
		"golang.org/x/perf v0.0.0-2026",
		"example.com/dual v1.0.0",
		"example.com/gpl2 v1.0.0",
		"example.com/sspl v1.0.0",
		"example.com/busl v1.0.0",
		"example.com/elastic v1.0.0",
		"example.com/commons v1.0.0",
		"example.com/unlisted v0.1.0",
	}
	r := checkLicenses([]byte(licensesFixture), list)
	if r.OK {
		t.Fatal("check passed with rejected licenses")
	}
	got := strings.Join(r.Lines, "\n")
	for _, bad := range []string{"example.com/gpl2: license", "example.com/sspl: license", "example.com/busl: license", "example.com/elastic: license", "example.com/commons: license", "example.com/unlisted: not listed"} {
		if !strings.Contains(got, bad) {
			t.Errorf("missing finding %q in:\n%s", bad, got)
		}
	}
	for _, good := range []string{"go.yaml.in/yaml/v3:", "golang.org/x/sys", "golang.org/x/perf", "example.com/dual:"} {
		if strings.Contains(got, good) {
			t.Errorf("accepted module reported: %q in:\n%s", good, got)
		}
	}
}

// Requirements: 011/FR-018
func TestRepositoryLicensesFileIsValid(t *testing.T) {
	raw, err := os.ReadFile("licenses.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if r := checkLicenses(raw, []string{"main"}); !r.OK {
		t.Errorf("licenses.yaml has rejected entries:\n%s", strings.Join(r.Lines, "\n"))
	}
}

func TestLicenseExpressions(t *testing.T) {
	cases := map[string]bool{
		"MIT": true, "Apache-2.0 OR MIT": true, "(MIT AND BSD-3-Clause)": true,
		"GPL-2.0-only": false, "GPL-2.0-only AND MIT": false, "": false,
		"MPL-2.0": true, "LGPL-3.0-or-later": true, "AGPL-3.0-or-later": true, "0BSD": true,
	}
	for expr, want := range cases {
		if got, _ := licenseAccepted(expr); got != want {
			t.Errorf("licenseAccepted(%q) = %v, want %v", expr, got, want)
		}
	}
}
