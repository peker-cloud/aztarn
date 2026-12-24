// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/tools/docgen/gen"
	"github.com/peker-cloud/aztarn/tools/docslib"
)

type fixtureTLS struct {
	CA string `yaml:"ca" doc:"doc.tls.ca"`
}

type fixtureConfig struct {
	Listen   string        `yaml:"listen" default:"0.0.0.0:9060" doc:"doc.listen"`
	Interval time.Duration `yaml:"interval" default:"5s" reload:"sighup" doc:"doc.interval"`
	Tags     []string      `yaml:"tags" doc:"doc.tags"`
	TLS      fixtureTLS    `yaml:"tls"`
	Hidden   string        `yaml:"-"`
}

var fixtureCatalog = map[string]map[string]string{
	"en": {
		"doc.listen": "Address to listen on.", "doc.interval": "Report interval.", "doc.tags": "Extra tags.", "doc.tls.ca": "CA bundle | PEM.",
		"metric.drops":        "Packets dropped.",
		"err.AZ-9001.message": "cannot open %s: %v", "err.AZ-9001.explanation": "The file could not be opened.", "err.AZ-9001.check": "Check the path.",
	},
	"es": {
		"doc.listen": "Dirección de escucha.", "doc.interval": "Intervalo de reporte.", "doc.tags": "Etiquetas extra.", "doc.tls.ca": "Paquete de CA | PEM.",
		"metric.drops":        "Paquetes descartados.",
		"err.AZ-9001.message": "no se puede abrir %s: %v", "err.AZ-9001.explanation": "No se pudo abrir el archivo.", "err.AZ-9001.check": "Revise la ruta.",
	},
}

const fixtureTerminology = `# Terminology

## Diagnostics

| English | Spanish | Definition |
|---|---|---|
| finding | hallazgo | A measured condition. |

## Product terms

| English | Spanish |
|---|---|
| leg | leg |
`

func fixtureSources(t *testing.T, catalog map[string]map[string]string) gen.Sources {
	t.Helper()
	term := filepath.Join(t.TempDir(), "terminology.md")
	if err := os.WriteFile(term, []byte(fixtureTerminology), 0o644); err != nil {
		t.Fatal(err)
	}
	return gen.Sources{
		Config:      []gen.ConfigRoot{{Name: "agent", Type: reflect.TypeFor[fixtureConfig]()}},
		Metrics:     []gen.Metric{{Name: "aztarn_drops_total", Type: "counter", Labels: []string{"reason"}, HelpKey: "metric.drops"}},
		Errors:      []errcode.Code{{Number: 9001, Spec: 12}},
		Terminology: term,
		Lookup: func(lang, key string) (string, bool) {
			v, ok := catalog[lang][key]
			return v, ok
		},
	}
}

func generate(t *testing.T, src gen.Sources) map[string]string {
	t.Helper()
	pages, err := gen.Generate(src)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for k, v := range gen.Files(pages) {
		out[k] = string(v)
	}
	return out
}

// Requirements: 012/FR-011, 012/FR-013
func TestConfigurationFromStructTags(t *testing.T) {
	files := generate(t, fixtureSources(t, fixtureCatalog))
	en := files["docs/en/reference/configuration.md"]
	for _, want := range []string{
		"## Mode: agent",
		"| `listen` | `AZTARN_LISTEN` | string | `0.0.0.0:9060` | restart | Address to listen on. |",
		"| `interval` | `AZTARN_INTERVAL` | duration | `5s` | `SIGHUP` | Report interval. |",
		"| `tags` | `AZTARN_TAGS` | list of string | - | restart | Extra tags. |",
		"| `tls.ca` | `AZTARN_TLS_CA` | string | - | restart | CA bundle \\| PEM. |",
		"status: complete",
	} {
		if !strings.Contains(en, want) {
			t.Errorf("configuration.md lacks %q:\n%s", want, en)
		}
	}
	if strings.Contains(en, "hidden") {
		t.Error("a yaml:\"-\" field was documented")
	}
	if es := files["docs/es/reference/configuration.md"]; !strings.Contains(es, "| `listen` | `AZTARN_LISTEN` | string | `0.0.0.0:9060` | restart | Dirección de escucha. |") {
		t.Errorf("es configuration lacks the translated row:\n%s", es)
	}
}

// Requirements: 012/FR-011, 012/FR-013
func TestMetricsErrorsAndGlossary(t *testing.T) {
	files := generate(t, fixtureSources(t, fixtureCatalog))
	checks := map[string][]string{
		"docs/en/reference/metrics.md":     {"| `aztarn_drops_total` | counter | `reason` | Packets dropped. |"},
		"docs/en/reference/error-codes.md": {"| `AZ-9001` | cannot open …: … | The file could not be opened. | Check the path. |"},
		"docs/es/reference/error-codes.md": {"| `AZ-9001` | no se puede abrir …: … | No se pudo abrir el archivo. | Revise la ruta. |"},
		"docs/en/glossary/index.md":        {"## Diagnostics", "| finding | hallazgo | A measured condition. |", "## Product terms", "| leg | leg |"},
		"docs/es/glossary/index.md":        {"## Diagnóstico", "## Términos del producto"},
	}
	for name, wants := range checks {
		for _, w := range wants {
			if !strings.Contains(files[name], w) {
				t.Errorf("%s lacks %q:\n%s", name, w, files[name])
			}
		}
	}
}

// Requirements: 012/FR-011
func TestMissingCatalogKeyFails(t *testing.T) {
	for _, key := range []string{"doc.tags", "metric.drops", "err.AZ-9001.check"} {
		cat := map[string]map[string]string{"en": {}, "es": {}}
		for lang, m := range fixtureCatalog {
			for k, v := range m {
				cat[lang][k] = v
			}
		}
		delete(cat["es"], key)
		if _, err := gen.Generate(fixtureSources(t, cat)); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("without es %s: err = %v, want it named", key, err)
		}
	}
	src := fixtureSources(t, fixtureCatalog)
	type noDoc struct {
		X string `yaml:"x"`
	}
	src.Config = []gen.ConfigRoot{{Name: "agent", Type: reflect.TypeFor[noDoc]()}}
	if _, err := gen.Generate(src); err == nil || !strings.Contains(err.Error(), "doc tag") {
		t.Errorf("a key without a doc tag: err = %v", err)
	}
}

// Requirements: 012/FR-011
func TestGeneratedHeaderAndTranslationHash(t *testing.T) {
	files := generate(t, fixtureSources(t, fixtureCatalog))
	if len(files) != 10 {
		t.Fatalf("%d files, want 10 (5 pages × 2 languages)", len(files))
	}
	for name, body := range files {
		if !strings.HasPrefix(body, docslib.GeneratedHeader+"\n---\n") {
			t.Errorf("%s does not start with the generated header", name)
		}
		p, err := docslib.ParsePage([]byte(body))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.Generated == "" || p.Section == 0 || p.Title == "" {
			t.Errorf("%s: front matter incomplete: %+v", name, p.FrontMatter)
		}
		if !strings.HasPrefix(name, "docs/es/") {
			continue
		}
		hash, err := docslib.BodyHash([]byte(files["docs/en/"+strings.TrimPrefix(name, "docs/es/")]))
		if err != nil || p.SourceSHA256 != hash {
			t.Errorf("%s: source_sha256 %q, want %q (%v)", name, p.SourceSHA256, hash, err)
		}
	}
	// Empty registries give stub pages.
	src := fixtureSources(t, fixtureCatalog)
	src.Config, src.Metrics = nil, nil
	files = generate(t, src)
	if !strings.Contains(files["docs/en/reference/metrics.md"], "status: stub") {
		t.Error("metrics page with no metrics is not a stub")
	}
}

// Requirements: 012/FR-011
func TestRunWritesFiles(t *testing.T) {
	root := t.TempDir()
	term := filepath.Join(root, "docs", "speckit", "terminology.md")
	if err := os.MkdirAll(filepath.Dir(term), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(term, []byte(fixtureTerminology), 0o644); err != nil {
		t.Fatal(err)
	}
	copySources(t, root)
	if err := Run(root); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"docs/en/reference/error-codes.md", "internal/api/openapi.json", "docs/es/glossary/index.md"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Error(err)
		}
	}
}

// copySources copies the Go files whose comments the API reference shows.
func copySources(t *testing.T, root string) {
	t.Helper()
	from := filepath.Join("..", "..")
	err := filepath.WalkDir(filepath.Join(from, "internal"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		to := filepath.Join(root, rel)
		return errors.Join(os.MkdirAll(filepath.Dir(to), 0o755), os.WriteFile(to, b, 0o644))
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Requirements: 004/FR-011
func TestAPIReference(t *testing.T) {
	pages, err := gen.Generate(gen.Default(filepath.Join("..", "..")))
	if err != nil {
		t.Fatal(err)
	}
	files := gen.Files(pages)
	doc := string(files["internal/api/openapi.json"])
	for _, w := range []string{`"openapi": "3.0.3"`, `"url": "/api/v1"`, `"operationId": "getCallsByUuid"`, `"x-aztarn-permission": "calls.view"`, `"name": "AGPL-3.0-or-later"`} {
		if !strings.Contains(doc, w) {
			t.Errorf("the document lacks %s", w)
		}
	}
	for _, lang := range docslib.Languages {
		page := string(files["docs/"+lang+"/reference/api.md"])
		for _, e := range api.Describe() {
			if !strings.Contains(page, "\n"+e.Method+" "+api.Base+e.Path+"\n") {
				t.Errorf("%s: no %s %s", lang, e.Method, e.Path)
			}
		}
		for _, f := range query.Fields() {
			if !strings.Contains(page, "\n| `"+f.Name+"`") {
				t.Errorf("%s: no search field %s", lang, f.Name)
			}
		}
	}
	// A type of which the sources are not there cannot be described.
	src := gen.Default(t.TempDir())
	src.Terminology = filepath.Join("..", "..", "docs", "speckit", "terminology.md")
	if _, err := gen.Generate(src); err == nil || !strings.Contains(err.Error(), "internal/api") {
		t.Errorf("without the sources: %v", err)
	}
}
