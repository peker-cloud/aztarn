// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTree(t *testing.T, files map[string]string) string {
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

// Requirements: 012/FR-011
func TestTranslationsFindsMissingKeys(t *testing.T) {
	root := writeTree(t, map[string]string{
		"internal/i18n/catalog/en.yaml": "a.one: One\na.two: Two\nonly.en: x\n",
		"internal/i18n/catalog/es.yaml": "a.one: Uno\na.two: Dos\nonly.es: y\n",
		"internal/x/x.go": `package x
import "example.com/i18n"
var k = i18n.Key("a.one")
func f(l i18n.Localizer) string { return l.T("a.two") + i18n.T("used.nowhere") + i18n.English("only.en") }
`,
		"internal/x/x_test.go":     "package x\nvar _ = i18n.T(\"test.only\")\n",
		"testdata/ignored/y.go":    "package y\nvar _ = i18n.T(\"ignored.key\")\n",
		"tools/devtools/z/z.go":    "package z\nvar _ = i18n.T(\"devtools.key\")\n",
		"internal/x/notakey.go":    "package x\nvar _ = fmtT.T(\"Not a key\")\n",
		"internal/x/dynamic.go":    "package x\nvar _ = i18n.T(name)\n",
		"internal/x/multiline.go":  "package x\n",
		"internal/i18n/catalog/xx": "",
	})
	r := checkTranslations(root)
	if r.OK {
		t.Fatal("check passed with missing keys")
	}
	got := strings.Join(r.Lines, "\n")
	for _, want := range []string{
		`catalog es: key "only.en" is missing`,
		`catalog en: key "only.es" is missing`,
		`internal/x/x.go:4: key "used.nowhere" is missing in catalog en`,
		`internal/x/x.go:4: key "used.nowhere" is missing in catalog es`,
		`key "only.en" is missing in catalog es`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing finding %q in:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"test.only", "ignored.key", "devtools.key", "Not a key", `"a.one" is missing`, `"a.two" is missing`} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected finding %q in:\n%s", unwanted, got)
		}
	}
}

// Requirements: 012/FR-011
func TestRepositoryTranslationsPass(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if r := checkTranslations(root); !r.OK {
		t.Errorf("repository translations:\n%s", strings.Join(r.Lines, "\n"))
	}
}
