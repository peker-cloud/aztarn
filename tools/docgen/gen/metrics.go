// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package gen

import (
	"fmt"
	"sort"
	"strings"

	"github.com/peker-cloud/aztarn/tools/docslib"
)

func metricsPage(src Sources) (Page, error) {
	p := Page{Path: "reference/metrics.md", Generator: "docgen:metrics", Section: 5, Title: map[string]string{}, Body: map[string]string{}}
	ms := append([]Metric(nil), src.Metrics...)
	sort.Slice(ms, func(i, j int) bool { return ms[i].Name < ms[j].Name })
	p.Stub = len(ms) == 0
	for _, lang := range docslib.Languages {
		t := text[lang]
		p.Title[lang] = t["metrics.title"]
		var b strings.Builder
		fmt.Fprintf(&b, "\n# %s\n\n%s\n", t["metrics.title"], t["metrics.intro"])
		if len(ms) == 0 {
			fmt.Fprintf(&b, "\n%s\n", t["metrics.empty"])
		} else {
			fmt.Fprintf(&b, "\n%s\n%s\n", t["metrics.header"], separator(t["metrics.header"]))
		}
		for _, m := range ms {
			desc, err := lookup(src, lang, m.HelpKey)
			if err != nil {
				return p, err
			}
			labels := "-"
			if len(m.Labels) > 0 {
				labels = "`" + strings.Join(m.Labels, "`, `") + "`"
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", m.Name, m.Type, labels, cell(desc))
		}
		p.Body[lang] = b.String()
	}
	return p, nil
}
