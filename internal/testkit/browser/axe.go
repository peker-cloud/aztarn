// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package browser

import (
	_ "embed"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

//go:embed vendor/axe.min.js
var axe string

// axeSHA256 is the digest in vendor/README.md.
const axeSHA256 = "29348999450cdf2849a8e70b7912fc2da85a849da39c0d0d5394f51d4a9ed95c"

// Violation is a rule of WCAG 2.1 A or AA that an element does not meet.
type Violation struct {
	Rule    string `json:"rule"`
	Help    string `json:"help"`
	Element string `json:"element"`
	Why     string `json:"why"`
}

// Violations runs axe-core on the page as it is now.
func (p *Page) Violations() []Violation {
	p.t.Helper()
	p.Do(chromedp.Evaluate[chromedp.Void](axe + ";0"))
	return Eval[[]Violation](p, `axe.run(document, {runOnly: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]}).then(r =>
		r.violations.flatMap(v => v.nodes.map(n => ({rule: v.id, help: v.help, element: n.html.slice(0, 300), why: n.failureSummary || ""}))))`)
}

// Accessible fails the test for every violation, with its rule and element.
func Accessible(t testing.TB, p *Page) {
	t.Helper()
	for _, v := range p.Violations() {
		t.Errorf("%s: %s: %s\n%s\n%s", p.URL(), v.Rule, v.Help, v.Element, strings.TrimSpace(v.Why))
	}
}
