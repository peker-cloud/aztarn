// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package gen generates the reference pages of the documentation from
// code (spec 012 FR-011, R-13): configuration keys, metrics, error codes
// and the glossary. Text comes from the message catalogs (en and es), so a
// missing key fails generation. tools/docgen writes the pages; the drift
// sub-check of tools/check compares them with a fresh generation.
package gen

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/tools/docslib"
)

// ConfigRoot is the configuration struct of one binary mode. Features
// register theirs (001 adds the agent, 003 the collector).
type ConfigRoot struct {
	Name      string       // agent, collector, standalone
	Type      reflect.Type // root struct
	EnvPrefix string       // environment prefix of every key; AZTARN_ when empty
}

// Metric describes one exported metric. Features register theirs.
type Metric struct {
	Name    string
	Type    string // counter, gauge, histogram
	Labels  []string
	HelpKey string // catalog key of the description
}

// Sources are what the generators read. Default returns the product's.
type Sources struct {
	Config      []ConfigRoot
	Metrics     []Metric
	Errors      []errcode.Code
	Terminology string // path of docs/speckit/terminology.md
	Lookup      func(lang, key string) (string, bool)
}

// configRoots and metrics are filled by features through Register*.
var (
	configRoots []ConfigRoot
	metrics     []Metric
)

// RegisterConfig adds a configuration root.
func RegisterConfig(r ConfigRoot) { configRoots = append(configRoots, r) }

// RegisterMetrics adds metrics.
func RegisterMetrics(ms ...Metric) { metrics = append(metrics, ms...) }

// Default returns the sources of the product in the repository at root.
func Default(root string) Sources {
	return Sources{
		Config: configRoots, Metrics: metrics, Errors: errcode.All(),
		Terminology: filepath.Join(root, "docs", "speckit", "terminology.md"),
		Lookup:      i18n.Lookup,
	}
}

// Page is one generated page.
type Page struct {
	Path      string // relative to docs/<lang>/, for example reference/configuration.md
	Generator string // docgen:config, …
	Section   int
	Title     map[string]string
	Stub      bool              // nothing to list yet
	Body      map[string]string // per language
}

// Implemented lists the generators this pass provides; docgen:api waits
// for 004.
var Implemented = []string{"docgen:config", "docgen:metrics", "docgen:errors", "docgen:glossary"}

// Generate builds every page.
func Generate(src Sources) ([]Page, error) {
	var pages []Page
	for _, g := range []func(Sources) (Page, error){configPage, metricsPage, errorsPage, glossaryPage} {
		p, err := g(src)
		if err != nil {
			return nil, err
		}
		pages = append(pages, p)
	}
	return pages, nil
}

// Files renders the pages to files relative to the repository root:
// docs/<lang>/<path>, with the generated header and front matter. The es
// pages record the hash of the en body.
func Files(pages []Page) map[string][]byte {
	out := map[string][]byte{}
	for _, p := range pages {
		status := "complete"
		if p.Stub {
			status = "stub"
		}
		enBody := p.Body["en"]
		sum := sha256.Sum256([]byte(enBody))
		for _, lang := range docslib.Languages {
			var b strings.Builder
			b.WriteString(docslib.GeneratedHeader + "\n---\n")
			fmt.Fprintf(&b, "title: %s\nsection: %d\nstatus: %s\ngenerated: %s\n", yamlString(p.Title[lang]), p.Section, status, p.Generator)
			if lang != "en" {
				fmt.Fprintf(&b, "source_sha256: %s\n", hex.EncodeToString(sum[:]))
			}
			b.WriteString("---\n")
			b.WriteString(p.Body[lang])
			out[filepath.ToSlash(filepath.Join("docs", lang, p.Path))] = []byte(b.String())
		}
	}
	return out
}

func yamlString(s string) string {
	if strings.ContainsAny(s, ":#'\"") {
		return fmt.Sprintf("%q", s)
	}
	return s
}

// cell escapes text for a Markdown table cell.
func cell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	return strings.ReplaceAll(s, "\n", " ")
}

func lookup(src Sources, lang, key string) (string, error) {
	v, ok := src.Lookup(lang, key)
	if !ok || strings.TrimSpace(v) == "" {
		return "", fmt.Errorf("docgen: catalog %s has no %s", lang, key)
	}
	return v, nil
}

var text = map[string]map[string]string{
	"en": {
		"config.title":     "Configuration reference",
		"config.intro":     "Every configuration key, generated from the configuration structs. Every key can be set through its environment variable. Keys marked `SIGHUP` reload without a restart.",
		"config.empty":     "No configuration keys are registered yet. Each feature adds its keys here when it is built.",
		"config.header":    "| Key | Env var | Type | Default | Reload | Description |",
		"metrics.title":    "Metrics reference",
		"metrics.intro":    "Every metric Aztarn exports, generated from the metric registry.",
		"metrics.empty":    "No metrics are registered yet. Each feature adds its metrics here when it is built.",
		"metrics.header":   "| Name | Type | Labels | Description |",
		"errors.title":     "Error codes",
		"errors.intro":     "Every error code, generated from the error registry. Logs and API responses show the code and the English message; the interface shows the message in your language.",
		"errors.header":    "| Code | Message | Explanation | What to check |",
		"glossary.title":   "Glossary",
		"glossary.intro":   "Generated from the project terminology. These terms are used in the interface, the messages and this documentation.",
		"glossary.header":  "| Term | Spanish | Definition |",
		"glossary.header2": "| Term | Spanish |",
		"mode":             "Mode",
	},
	"es": {
		"config.title":     "Referencia de configuración",
		"config.intro":     "Todas las claves de configuración, generadas a partir de las estructuras de configuración. Cada clave se puede fijar con su variable de entorno. Las claves marcadas con `SIGHUP` se recargan sin reiniciar.",
		"config.empty":     "Todavía no hay claves de configuración registradas. Cada funcionalidad agrega aquí sus claves cuando se construye.",
		"config.header":    "| Clave | Variable de entorno | Tipo | Valor por defecto | Recarga | Descripción |",
		"metrics.title":    "Referencia de métricas",
		"metrics.intro":    "Todas las métricas que exporta Aztarn, generadas a partir del registro de métricas.",
		"metrics.empty":    "Todavía no hay métricas registradas. Cada funcionalidad agrega aquí sus métricas cuando se construye.",
		"metrics.header":   "| Nombre | Tipo | Etiquetas | Descripción |",
		"errors.title":     "Códigos de error",
		"errors.intro":     "Todos los códigos de error, generados a partir del registro de errores. Los registros y las respuestas de la API muestran el código y el mensaje en inglés; la interfaz muestra el mensaje en su idioma.",
		"errors.header":    "| Código | Mensaje | Explicación | Qué revisar |",
		"glossary.title":   "Glosario",
		"glossary.intro":   "Generado a partir de la terminología del proyecto. Estos términos se usan en la interfaz, los mensajes y esta documentación. Las definiciones son las de la terminología normativa, en inglés.",
		"glossary.header":  "| Término (inglés) | Español | Definición |",
		"glossary.header2": "| Término (inglés) | Español |",
		"mode":             "Modo",
	},
}

func separator(header string) string {
	n := strings.Count(header, "|") - 1
	return "|" + strings.Repeat("---|", n)
}
