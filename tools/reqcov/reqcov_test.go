// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package reqcov

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const specA = `# Feature Specification: A

**Status**: Implementing

- **FR-001**: One.
- **FR-002**: Two.
- **FR-003**: Three, deferred.
- **FR-004a**: Four a.

## Delivery Passes

- FR-003: later.

## Assumptions

- FR-001 is mentioned here but is not deferred.
`

const specB = `# Feature Specification: B

**Status**: Draft

- **FR-001**: Draft one.
`

const testsGo = `package x

import "testing"

// Requirements: 001/FR-001, 001/FR-004a
func TestOne(t *testing.T) {}

// Requirements: 001/FR-002
func TestTwo(t *testing.T) {}

// Requirements: 001/FR-999, FR-001
func TestTypos(t *testing.T) {}

// A helper, not a test.
// Requirements: 001/FR-003
func helper() {}

func TestNoAnnotation(t *testing.T) {}

// "Requirements: 001/FR-003" inside a string does not count.
func TestString(t *testing.T) { _ = "// Requirements: 001/FR-003" }
`

const goldenGo = `//go:build golden

package x

import "testing"

// Requirements: 002/FR-001
func TestGoldenThing(t *testing.T) {}
`

func fixture(t *testing.T) string {
	return tree(t, map[string]string{
		"go.mod":                        "module example.com/m\n",
		"specs/001-a/spec.md":           specA,
		"specs/002-b/spec.md":           specB,
		"specs/README.md":               "- **FR-001**: not a spec\n",
		"internal/x/x_test.go":          testsGo,
		"internal/x/golden_test.go":     goldenGo,
		"deploy/install_test.sh":        "#!/bin/sh\n# Requirements: 001/FR-003\necho ok\n",
		"internal/x/testdata/y_test.go": "package y\n// Requirements: 001/FR-003\nfunc TestIgnored(t *testing.T) {}\n",
	})
}

// Requirements: 012/FR-007
func TestCatalogParsesStatusAndDeliveryPasses(t *testing.T) {
	cat, err := LoadCatalog(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(cat) != 5 {
		t.Fatalf("catalog has %d entries: %v", len(cat), cat)
	}
	r := cat["001/FR-003"]
	if r.SpecStatus != "Implementing" || !r.Deferred || r.Text != "Three, deferred." {
		t.Errorf("001/FR-003 = %+v", r)
	}
	if cat["001/FR-001"].Deferred {
		t.Error("FR-001 mentioned outside Delivery Passes is marked deferred")
	}
	if cat["002/FR-001"].SpecStatus != "Draft" {
		t.Errorf("002 status %q", cat["002/FR-001"].SpecStatus)
	}
	if _, ok := cat["001/FR-004a"]; !ok {
		t.Error("lettered requirement missing")
	}
}

// Requirements: 012/FR-007
func TestAnnotationsAndCoverage(t *testing.T) {
	root := fixture(t)
	cat, _ := LoadCatalog(root)
	anns, probs, err := Scan(root, "example.com/m")
	if err != nil {
		t.Fatal(err)
	}
	if len(probs) != 1 || !strings.Contains(probs[0].Msg, `"FR-001" is not a qualified`) {
		t.Errorf("problems %v", probs)
	}
	var suites []string
	for _, a := range anns {
		suites = append(suites, a.Test+"@"+a.Suite)
		if strings.Contains(a.Test, "Ignored") || strings.Contains(a.Test, "helper") || strings.Contains(a.Test, "TestString") {
			t.Errorf("unexpected annotation %+v", a)
		}
	}
	joined := strings.Join(suites, " ")
	for _, want := range []string{"example.com/m/internal/x.TestOne@unit", "example.com/m/internal/x.TestGoldenThing@golden", "deploy/install_test.sh@integration"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %s in %s", want, joined)
		}
	}

	results := map[string]Outcome{
		"example.com/m/internal/x.TestOne": Pass,
		"example.com/m/internal/x.TestTwo": Fail,
	}
	cov, probs := Compute(cat, anns, results, false)
	if len(probs) != 1 || !strings.Contains(probs[0].Msg, "unknown requirement 001/FR-999") {
		t.Errorf("compute problems %v", probs)
	}
	status := map[string]string{}
	for _, c := range cov {
		status[c.ID] = c.Status
	}
	want := map[string]string{
		"001/FR-001":  Covered,
		"001/FR-002":  Failing,
		"001/FR-003":  Pending, // only the shell test, which did not run; deferred anyway
		"001/FR-004a": Covered,
		"002/FR-001":  Pending, // draft spec, golden test not run
	}
	for id, w := range want {
		if status[id] != w {
			t.Errorf("%s: %s, want %s", id, status[id], w)
		}
	}
}

// Requirements: 012/FR-007
func TestEnforcementByStatusAndStrictMode(t *testing.T) {
	cat := Catalog{
		"001/FR-001": {Spec: "001", ID: "FR-001", SpecStatus: "Implementing"},
		"001/FR-002": {Spec: "001", ID: "FR-002", SpecStatus: "Implementing", Deferred: true},
		"002/FR-001": {Spec: "002", ID: "FR-001", SpecStatus: "Draft"},
		"003/FR-001": {Spec: "003", ID: "FR-001", SpecStatus: "Implemented", Deferred: true},
	}
	get := func(strict bool) map[string]string {
		cov, _ := Compute(cat, nil, nil, strict)
		m := map[string]string{}
		for _, c := range cov {
			m[c.ID] = c.Status
		}
		return m
	}
	normal := get(false)
	if normal["001/FR-001"] != Uncovered || normal["001/FR-002"] != Pending || normal["002/FR-001"] != Pending || normal["003/FR-001"] != Uncovered {
		t.Errorf("normal mode: %v", normal)
	}
	for id, s := range get(true) {
		if s != Uncovered {
			t.Errorf("strict mode: %s is %s", id, s)
		}
	}
}

func TestRepositoryAnnotationsResolve(t *testing.T) {
	root, _ := filepath.Abs("../..")
	cat, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := ModulePath(root)
	if err != nil {
		t.Fatal(err)
	}
	anns, probs, err := Scan(root, mod)
	if err != nil {
		t.Fatal(err)
	}
	_, more := Compute(cat, anns, nil, false)
	for _, p := range append(probs, more...) {
		t.Error(p)
	}
}

// Requirements: 012/FR-001
func TestFileSuite(t *testing.T) {
	for constraint, want := range map[string]string{
		"integration":             "integration",
		"linux && integration":    "integration",
		"integration && linux":    "integration",
		"storage && !integration": "storage",
		"linux":                   "unit",
		"!windows":                "unit",
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "x_test.go", "//go:build "+constraint+"\n\npackage x\n", parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if got := FileSuite(f); got != want {
			t.Errorf("%s: suite %s, want %s", constraint, got, want)
		}
	}
}
