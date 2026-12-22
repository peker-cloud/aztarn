// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/tools/docgen/gen"
)

func driftSources(t *testing.T, root string) gen.Sources {
	t.Helper()
	term := filepath.Join(root, "terminology.md")
	if err := os.WriteFile(term, []byte("## Diagnostics\n\n| English | Spanish | Definition |\n|---|---|---|\n| finding | hallazgo | A measured condition. |\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cat := map[string]string{"err.AZ-9001.message": "m", "err.AZ-9001.explanation": "e", "err.AZ-9001.check": "c"}
	return gen.Sources{
		Errors: []errcode.Code{{Number: 9001, Spec: 12}}, Terminology: term,
		Lookup: func(_, key string) (string, bool) { v, ok := cat[key]; return v, ok },
	}
}

func writeGenerated(t *testing.T, root string, src gen.Sources) {
	t.Helper()
	pages, err := gen.Generate(src)
	if err != nil {
		t.Fatal(err)
	}
	for n, b := range gen.Files(pages) {
		p := filepath.Join(root, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Requirements: 012/FR-011, 012/FR-013
func TestDrift(t *testing.T) {
	root := t.TempDir()
	src := driftSources(t, root)
	writeGenerated(t, root, src)
	if r := checkDrift(root, src); !r.OK {
		t.Fatalf("fresh generation reported drift: %v", r.Lines)
	}

	// A hand edit fails.
	p := filepath.Join(root, "docs", "es", "reference", "error-codes.md")
	b, _ := os.ReadFile(p)
	if err := os.WriteFile(p, append(b, "edited\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	r := checkDrift(root, src)
	if r.OK || !strings.Contains(strings.Join(r.Lines, "\n"), "docs/es/reference/error-codes.md: differs") {
		t.Errorf("hand edit not reported: %v", r.Lines)
	}

	// A new error code without a regenerated page fails, and a missing page too.
	writeGenerated(t, root, src)
	src.Errors = append(src.Errors, errcode.Code{Number: 9002, Spec: 12})
	src.Lookup = func(_, key string) (string, bool) { return "x", true }
	if r := checkDrift(root, src); r.OK {
		t.Error("a new error code did not cause drift")
	}
	os.Remove(filepath.Join(root, "docs", "en", "glossary", "index.md"))
	if r := checkDrift(root, src); !strings.Contains(strings.Join(r.Lines, "\n"), "docs/en/glossary/index.md: missing") {
		t.Errorf("missing page not reported: %v", r.Lines)
	}
}
