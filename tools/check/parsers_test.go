// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// Requirements: 012/FR-004
func TestParserPackagesNeedFuzzFunctions(t *testing.T) {
	root := writeTree(t, map[string]string{
		"internal/good/p.go":      "// x\n\n//aztarn:parser\n\npackage good\n",
		"internal/good/f_test.go": "package good\nimport \"testing\"\nfunc FuzzParse(f *testing.F) {}\n",
		"internal/bad/p.go":       "//aztarn:parser\npackage bad\n",
		"internal/bad/x_test.go":  "package bad\n// func FuzzX(f *testing.F) only in a comment\nfunc TestX(t *testing.T) {}\n",
		"internal/plain/p.go":     "package plain\n// mentions //aztarn:parser inside a sentence\n",
	})
	r := checkParsersFuzzed(root)
	if r.OK {
		t.Fatal("check passed")
	}
	got := strings.Join(r.Lines, "\n")
	if !strings.Contains(got, "internal/bad: marked //aztarn:parser but has no Fuzz function") {
		t.Errorf("bad package not reported:\n%s", got)
	}
	if strings.Contains(got, "internal/good:") || strings.Contains(got, "internal/plain") {
		t.Errorf("false positive:\n%s", got)
	}
}

// Requirements: 012/FR-004
func TestRepositoryParsersAreFuzzed(t *testing.T) {
	root, _ := filepath.Abs("../..")
	if r := checkParsersFuzzed(root); !r.OK {
		t.Error(strings.Join(r.Lines, "\n"))
	}
}
