// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package gen

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/tools/docslib"
)

var verbRe = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z]`)

func errorsPage(src Sources) (Page, error) {
	p := Page{Path: "reference/error-codes.md", Generator: "docgen:errors", Section: 5, Title: map[string]string{}, Body: map[string]string{}}
	codes := append([]errcode.Code(nil), src.Errors...)
	sort.Slice(codes, func(i, j int) bool { return codes[i].Number < codes[j].Number })
	for _, lang := range docslib.Languages {
		t := text[lang]
		p.Title[lang] = t["errors.title"]
		var b strings.Builder
		fmt.Fprintf(&b, "\n# %s\n\n%s\n\n%s\n%s\n", t["errors.title"], t["errors.intro"], t["errors.header"], separator(t["errors.header"]))
		for _, c := range codes {
			msg, err := lookup(src, lang, c.MessageKey())
			if err != nil {
				return p, err
			}
			expl, err := lookup(src, lang, c.ExplanationKey())
			if err != nil {
				return p, err
			}
			check, err := lookup(src, lang, CheckKey(c))
			if err != nil {
				return p, err
			}
			msg = verbRe.ReplaceAllString(msg, "…")
			fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", c.ID(), cell(msg), cell(expl), cell(check))
		}
		p.Body[lang] = b.String()
	}
	return p, nil
}

// CheckKey is the catalog key of the "what to check" text of a code.
func CheckKey(c errcode.Code) string { return "err." + c.ID() + ".check" }
