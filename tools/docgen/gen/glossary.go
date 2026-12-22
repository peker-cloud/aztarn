// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package gen

import (
	"fmt"
	"os"
	"strings"

	"github.com/peker-cloud/aztarn/tools/docslib"
)

type glossaryTable struct {
	heading string
	rows    [][]string
}

// parseTerminology reads the tables of terminology.md under ## headings.
func parseTerminology(path string) ([]glossaryTable, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []glossaryTable
	var cur *glossaryTable
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "## "):
			out = append(out, glossaryTable{heading: strings.TrimPrefix(line, "## ")})
			cur = &out[len(out)-1]
		case cur != nil && strings.HasPrefix(line, "|"):
			cells := strings.Split(strings.Trim(line, "|"), "|")
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			if strings.HasPrefix(cells[0], "---") || cells[0] == "English" {
				continue
			}
			cur.rows = append(cur.rows, cells)
		}
	}
	var tables []glossaryTable
	for _, t := range out {
		if len(t.rows) > 0 {
			tables = append(tables, t)
		}
	}
	if len(tables) == 0 {
		return nil, fmt.Errorf("docgen: %s has no term tables", path)
	}
	return tables, nil
}

// sectionNames translates the terminology headings for the es glossary.
var sectionNames = map[string]string{
	"Diagnostics":                   "Diagnóstico",
	"Media path analysis":           "Análisis de la ruta de media",
	"Media metrics":                 "Métricas de media",
	"Signaling and session metrics": "Métricas de señalización y sesión",
	"Product terms":                 "Términos del producto",
}

func glossaryPage(src Sources) (Page, error) {
	p := Page{Path: "glossary/index.md", Generator: "docgen:glossary", Section: 13, Title: map[string]string{}, Body: map[string]string{}}
	tables, err := parseTerminology(src.Terminology)
	if err != nil {
		return p, err
	}
	for _, lang := range docslib.Languages {
		t := text[lang]
		p.Title[lang] = t["glossary.title"]
		var b strings.Builder
		fmt.Fprintf(&b, "\n# %s\n\n%s\n", t["glossary.title"], t["glossary.intro"])
		for _, tb := range tables {
			heading := tb.heading
			if lang == "es" {
				h, ok := sectionNames[heading]
				if !ok {
					return p, fmt.Errorf("docgen: no Spanish name for terminology section %q", heading)
				}
				heading = h
			}
			header := t["glossary.header"]
			if len(tb.rows[0]) < 3 {
				header = t["glossary.header2"]
			}
			fmt.Fprintf(&b, "\n## %s\n\n%s\n%s\n", heading, header, separator(header))
			for _, r := range tb.rows {
				cells := make([]string, len(r))
				for i, c := range r {
					cells[i] = cell(c)
				}
				fmt.Fprintf(&b, "| %s |\n", strings.Join(cells, " | "))
			}
		}
		p.Body[lang] = b.String()
	}
	return p, nil
}
