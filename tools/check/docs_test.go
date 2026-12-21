// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/tools/docslib"
)

const docsTerminology = "# Terminology\n\n- Do not use: verdict, problem, healthy, dead call. Use measured terms.\n"

// docsTree writes a valid documentation tree: 13 sections, section 1 has
// guide.md (complete) and other.md (stub); the rest have one stub each.
// mutate may change the en and es bodies of guide.md before writing.
func docsTree(t *testing.T, mutate func(en, es *string)) string {
	t.Helper()
	return docsTreeWith(t, mutate, false)
}

// docsTreeWith is docsTree; with fresh the es page records the hash of the
// mutated en body, as after make docs-translated.
func docsTreeWith(t *testing.T, mutate func(en, es *string), fresh bool) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docs/speckit/terminology.md", docsTerminology)
	var m strings.Builder
	m.WriteString("schema: 1\nsections:\n")
	type pg struct{ rel, status, en, es, hashed string } // hashed: the en body the es page translates
	var pages []pg
	for i := 1; i <= SectionCount; i++ {
		fmt.Fprintf(&m, "  - id: %d\n    slug: s%d\n    title: {en: S%d, es: S%d}\n    pages:\n", i, i, i, i)
		if i == 1 {
			m.WriteString("      - s1/guide.md\n      - s1/other.md\n")
			en := "\n# Guide\n\nSee [the other page](other.md#other) and [below](#run-it).\n\n## Run it\n\n<!-- test: quickstart step=1 -->\n```bash\nmake test\n```\n\n```go\nfmt.Println(\"hi\")\n```\n\n![flow](../images/flow.svg)\n"
			es := "\n# Guía\n\nVea [la otra página](other.md#otra) y [abajo](#ejecútelo).\n\n## Ejecútelo\n\n<!-- test: quickstart step=1 -->\n```bash\nmake test\n```\n\n```go\nfmt.Println(\"hola\")\n```\n\n![flujo](../images/flow.svg)\n"
			orig := en
			if mutate != nil {
				mutate(&en, &es)
			}
			if fresh {
				orig = en
			}
			pages = append(pages, pg{"s1/guide.md", "complete", en, es, orig}, pg{"s1/other.md", "stub", "\n# Other\n", "\n# Otra\n", "\n# Other\n"})
			continue
		}
		fmt.Fprintf(&m, "      - s%d/index.md\n", i)
		pages = append(pages, pg{fmt.Sprintf("s%d/index.md", i), "stub", "\n# Page\n", "\n# Página\n", "\n# Page\n"})
	}
	write("docs/map.yaml", m.String())
	write("docs/en/images/flow.svg", "<svg/>")
	write("docs/es/images/flow.svg", "<svg/>")
	for _, p := range pages {
		sec := strings.TrimPrefix(strings.Split(p.rel, "/")[0], "s")
		enDoc := fmt.Sprintf("---\ntitle: T\nsection: %s\nstatus: %s\n---\n%s", sec, p.status, p.en)
		hash, err := docslib.BodyHash([]byte("---\ntitle: T\n---\n" + p.hashed))
		if err != nil {
			t.Fatal(err)
		}
		write("docs/en/"+p.rel, enDoc)
		write("docs/es/"+p.rel, fmt.Sprintf("---\ntitle: T\nsection: %s\nstatus: %s\nsource_sha256: %s\n---\n%s", sec, p.status, hash, p.es))
	}
	return root
}

func docsLines(t *testing.T, root string, strict bool) (bool, string) {
	t.Helper()
	r := checkDocs(root, strict)
	return r.OK, strings.Join(r.Lines, "\n")
}

// Requirements: 012/FR-009, 012/FR-010, 012/FR-013
func TestDocsValidTreePasses(t *testing.T) {
	root := docsTree(t, nil)
	ok, out := docsLines(t, root, false)
	if !ok {
		t.Fatalf("valid tree failed:\n%s", out)
	}
	if !strings.Contains(out, "13 of 14 pages are stubs") {
		t.Errorf("stubs not reported:\n%s", out)
	}
	if ok, out := docsLines(t, root, true); ok || !strings.Contains(out, "docs/en/s1/other.md: stub page (STRICT_REQ=1)") {
		t.Errorf("STRICT_REQ=1 did not fail on stubs:\n%s", out)
	}
}

// Requirements: 012/FR-009, 012/FR-013
func TestDocsParityRules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(en, es *string)
		want   string
	}{
		{"heading levels", func(en, es *string) { *es = strings.Replace(*es, "## Ejecútelo", "### Ejecútelo", 1) }, "heading levels"},
		{"code block count", func(en, es *string) { *es = strings.Replace(*es, "```go\nfmt.Println(\"hola\")\n```\n", "", 1) }, "1 code blocks, docs/en/s1/guide.md has 2"},
		{"info string", func(en, es *string) { *es = strings.Replace(*es, "```go", "```golang", 1) }, `code block language "golang"`},
		{"shell block differs", func(en, es *string) { *es = strings.Replace(*es, "make test\n", "make test-unit\n", 1) }, "bash block differs"},
		{"quickstart step", func(en, es *string) { *es = strings.Replace(*es, "step=1", "step=2", 1) }, "quick start step 2"},
		{"image", func(en, es *string) { *es = strings.Replace(*es, "flow.svg", "flujo.svg", 1) }, "images [../images/flujo.svg]"},
		{"translation hash", func(en, es *string) { *en += "\nA new paragraph.\n" }, "source_sha256 does not match"},
		{"broken link", func(en, es *string) { *en = strings.Replace(*en, "other.md#other", "missing.md", 1) }, "link target missing.md does not exist"},
		{"broken anchor", func(en, es *string) { *en = strings.Replace(*en, "other.md#other", "other.md#nowhere", 1) }, "anchor #nowhere does not exist in s1/other.md"},
		{"same-page anchor", func(en, es *string) { *es = strings.Replace(*es, "#ejecútelo", "#ejecutelo", 1) }, "anchor #ejecutelo does not exist"},
		{"banned word", func(en, es *string) { *en += "\nThe call is healthy.\n" }, `"healthy" is not in the project vocabulary`},
		{"banned plural", func(en, es *string) { *en += "\nTwo problems.\n" }, `"problems"`},
		{"spanish banned word", func(en, es *string) { *es += "\nUna llamada muerta.\n" }, `"llamada muerta"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ok, out := docsLines(t, docsTree(t, c.mutate), false)
			if ok || !strings.Contains(out, c.want) {
				t.Errorf("want failure containing %q, got ok=%v:\n%s", c.want, ok, out)
			}
		})
	}
}

// Requirements: 012/FR-013
func TestDocsVocabularyExceptions(t *testing.T) {
	for name, mutate := range map[string]func(en, es *string){
		"vocab-ok":      func(en, es *string) { *en += "\nOther tools call it a verdict. <!-- vocab-ok -->\n" },
		"inline code":   func(en, es *string) { *en += "\nThe flag `--problem-only` exists.\n" },
		"code block":    func(en, es *string) { *en = strings.Replace(*en, "hi", "bad problem", 1) },
		"part of word":  func(en, es *string) { *en += "\nThe problematic word is fine.\n" },
		"link target":   func(en, es *string) { *en += "\nSee [it](other.md).\n"; *es += "\nVea [esto](other.md).\n" },
		"falla allowed": func(en, es *string) { *es += "\nUna falla de red.\n" },
	} {
		t.Run(name, func(t *testing.T) {
			if ok, out := docsLines(t, docsTreeWith(t, mutate, true), false); !ok {
				t.Errorf("flagged:\n%s", out)
			}
		})
	}
}

// Requirements: 012/FR-010, 012/FR-013
func TestDocsMapCoverage(t *testing.T) {
	root := docsTree(t, nil)
	if err := os.WriteFile(filepath.Join(root, "docs", "en", "s1", "orphan.md"), []byte("---\ntitle: O\nsection: 1\nstatus: stub\n---\n# O\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "docs", "es", "s2", "index.md")); err != nil {
		t.Fatal(err)
	}
	mp := filepath.Join(root, "docs", "map.yaml")
	b, _ := os.ReadFile(mp)
	b = []byte(strings.Replace(string(b), "  - id: 13\n", "  - id: 12\n", 1))
	if err := os.WriteFile(mp, b, 0o644); err != nil {
		t.Fatal(err)
	}
	ok, out := docsLines(t, root, false)
	for _, want := range []string{
		"docs/en/s1/orphan.md: page is not in docs/map.yaml",
		"docs/es/s2/index.md:",
		"section 13 of FR-010 is missing",
		"section id 12 is out of 1–13 or repeated",
	} {
		if ok || !strings.Contains(out, want) {
			t.Errorf("want %q:\n%s", want, out)
		}
	}
}

// Requirements: 012/FR-013
func TestTranslatedRecordsHash(t *testing.T) {
	root := docsTree(t, func(en, es *string) { *en += "\nA new paragraph.\n"; *es += "\nUn párrafo nuevo.\n" })
	if ok, _ := docsLines(t, root, false); ok {
		t.Fatal("stale translation passed")
	}
	if err := runTranslated(root, "docs/es/s1/guide.md"); err != nil {
		t.Fatal(err)
	}
	if ok, out := docsLines(t, root, false); !ok {
		t.Errorf("after docs-translated:\n%s", out)
	}
}

// The real tree passes the check; this keeps the repository honest when
// tests run without make check.
//
// Requirements: 012/FR-009, 012/FR-010, 012/FR-013
func TestRepositoryDocs(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if r := checkDocs(root, false); !r.OK {
		t.Errorf("docs check on the repository:\n%s", strings.Join(r.Lines, "\n"))
	}
}
