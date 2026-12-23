// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/testkit/browser"
)

type stubRenderer struct{ calls []string }

func (s *stubRenderer) Render(src string) (string, error) {
	s.calls = append(s.calls, src)
	return "<svg xmlns=\"http://www.w3.org/2000/svg\">\n<text>stub</text>\n</svg>", nil
}

const siteMap = `schema: 1
sections:
  - id: 1
    slug: overview
    title: {en: Overview, es: Descripción general}
    pages:
      - overview/intro.md
  - id: 2
    slug: testing
    title: {en: Testing, es: Pruebas}
    pages:
      - testing/run.md
`

var sitePages = map[string]string{
	"en/overview/intro.md": "---\ntitle: Intro\nsection: 1\nstatus: complete\n---\n\n# Intro\n\nSee [running](../testing/run.md#the-make-test-target).\n\n| A | B |\n|---|---|\n| 1 | 2 |\n\n```mermaid\nsequenceDiagram\n  a->>b: hi\n```\n\nAfter the diagram.\n",
	"es/overview/intro.md": "---\ntitle: Introducción\nsection: 1\nstatus: complete\n---\n\n# Introducción\n\nVea [ejecución](../testing/run.md#el-objetivo-make-test).\n",
	"en/testing/run.md":    "---\ntitle: Running\nsection: 2\nstatus: complete\n---\n\n# Running\n\n## The `make test` target\n\n## Notes\n\n## Notes\n",
	"es/testing/run.md":    "---\ntitle: Ejecución\nsection: 2\nstatus: complete\n---\n\n# Ejecución\n\n## El objetivo `make test`\n",
}

func siteTree(t *testing.T, extra map[string]string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{"docs/map.yaml": siteMap, "docs/en/images/flow.png": "png"}
	for k, v := range sitePages {
		files["docs/"+k] = v
	}
	for k, v := range extra {
		files["docs/"+k] = v
	}
	for p, body := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Requirements: 012/FR-009, 012/FR-010, 012/FR-012
func TestBuildSite(t *testing.T) {
	root := siteTree(t, nil)
	out := filepath.Join(t.TempDir(), "site")
	r := &stubRenderer{}
	n, err := Build(root, out, r)
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Errorf("%d pages, want 4", n)
	}
	intro := read(t, filepath.Join(out, "en", "overview", "intro.html"))
	run := read(t, filepath.Join(out, "en", "testing", "run.html"))
	esIntro := read(t, filepath.Join(out, "es", "overview", "intro.html"))

	checks := []struct{ name, page, want string }{
		{"navigation order", intro, "<h2>Overview</h2>"},
		{"navigation link", intro, `<a href="../testing/run.html">Running</a>`},
		{"current page", intro, `<a href="../overview/intro.html" aria-current="page">Intro</a>`},
		{"es navigation", esIntro, "<h2>Descripción general</h2>"},
		{"GFM table", intro, "<table>"},
		{"md link rewritten", intro, `href="../testing/run.html#the-make-test-target"`},
		{"heading id with code", run, `<h2 id="the-make-test-target">`},
		{"repeated heading", run, `<h2 id="notes-1">`},
		{"es heading id", read(t, filepath.Join(out, "es", "testing", "run.html")), `<h2 id="el-objetivo-make-test">`},
		{"cross-language link", intro, `href="../../es/overview/intro.html"`},
		{"cross-language back", esIntro, `href="../../en/overview/intro.html"`},
		{"stylesheet", intro, `href="../../assets/site.css"`},
		{"authorship footer", intro, `Benjamín Peker — <a href="https://peker.cloud">`},
		{"diagram svg", intro, `<div class="diagram"><svg`},
		{"after diagram", intro, "<p>After the diagram.</p>"},
		{"csp", intro, "Content-Security-Policy"},
	}
	for _, c := range checks {
		if !strings.Contains(c.page, c.want) {
			t.Errorf("%s: output lacks %q", c.name, c.want)
		}
	}
	if strings.Contains(intro, "language-mermaid") || len(r.calls) != 1 || !strings.Contains(r.calls[0], "a->>b: hi") {
		t.Errorf("mermaid block not replaced (calls %q)", r.calls)
	}
	if !strings.Contains(read(t, filepath.Join(out, "index.html")), `href="en/overview/intro.html"`) {
		t.Error("index.html does not link the first page")
	}
	if _, err := os.Stat(filepath.Join(out, "en", "images", "flow.png")); err != nil {
		t.Error("images were not copied:", err)
	}
	if err := verifyNoScript(out); err != nil {
		t.Error(err)
	}
}

// Requirements: 012/FR-012
func TestNoJavaScriptInOutput(t *testing.T) {
	for name, body := range map[string]string{
		"script tag":    "<script>alert(1)</script>",
		"event handler": `<img src="x.png" onerror="alert(1)">`,
		"after a sign":  `<img alt="a > b" onerror="alert(1)">`,
		"js url":        `[x](javascript:alert(1))`,
	} {
		t.Run(name, func(t *testing.T) {
			root := siteTree(t, map[string]string{"en/testing/run.md": "---\ntitle: Running\nsection: 2\nstatus: complete\n---\n\n# Running\n\n" + body + "\n"})
			_, err := Build(root, filepath.Join(t.TempDir(), "site"), &stubRenderer{})
			if err == nil || !strings.Contains(err.Error(), "JavaScript in the output") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// Requirements: 012/FR-012
func TestTextIsNotAnEventHandler(t *testing.T) {
	root := siteTree(t, map[string]string{"en/testing/run.md": "---\ntitle: Running\nsection: 2\nstatus: complete\n---\n\n# Running\n\n```ini\n[Timer]\nOnCalendar=*-*-* 03:30\n```\n"})
	if _, err := Build(root, filepath.Join(t.TempDir(), "site"), &stubRenderer{}); err != nil {
		t.Error(err)
	}
}

type failRenderer struct{}

func (failRenderer) Render(string) (string, error) { return "", errors.New("parse error on line 2") }

// Requirements: 012/FR-012
func TestDiagramErrorsFailTheBuild(t *testing.T) {
	root := siteTree(t, nil)
	if _, err := Build(root, filepath.Join(t.TempDir(), "site"), failRenderer{}); err == nil || !strings.Contains(err.Error(), "docs/en/overview/intro.md: parse error") {
		t.Errorf("err = %v", err)
	}
	root = siteTree(t, map[string]string{"en/testing/run.md": "---\ntitle: R\nsection: 2\nstatus: complete\n---\n\n```mermaid\ngraph TD\n"})
	if _, err := Build(root, filepath.Join(t.TempDir(), "site"), &stubRenderer{}); err == nil || !strings.Contains(err.Error(), "unclosed mermaid block") {
		t.Errorf("unclosed block: err = %v", err)
	}
}

// The real renderer, when a browser is installed.
//
// Requirements: 012/FR-012
func TestMermaidInBrowser(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	r, err := newBrowserRenderer(root)
	if errors.Is(err, browser.ErrNotFound) {
		t.Skip(browser.SkipReason)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	svg, err := r.Render("sequenceDiagram\n  agent->>collector: HEP\n  collector-->>agent: ack\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(svg, "<svg") || !strings.Contains(svg, "collector") || regexp.MustCompile(`(?i)<script`).MatchString(svg) {
		t.Errorf("unexpected SVG: %.300s", svg)
	}
	if _, err := r.Render("sequenceDiagram\n  this is not mermaid ->>\n"); err == nil {
		t.Error("an invalid diagram rendered")
	}
}

// The repository's documentation builds.
//
// Requirements: 012/FR-009, 012/FR-010
func TestRepositorySite(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	l := &lazyRenderer{root: root}
	defer l.Close()
	if _, err := Build(root, filepath.Join(t.TempDir(), "site"), l); err != nil {
		t.Fatal(err)
	}
}
