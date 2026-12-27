// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
)

const ruleOf = `document.querySelector('#rules tr[data-rule="media.loss"][data-scope="%s"]')?.textContent ?? ""`

// Requirements: 006/FR-009, 006/FR-010, 006/FR-012, 006/FR-027, 006/FR-034
func TestRules(t *testing.T) {
	r := withCalls(t)
	for _, x := range []struct {
		lang                                      string
		dark                                      bool
		standard, whole, node, refused, now, back string
	}{
		{"en", false, "Loss over: 3% default", "2.5% the whole installation", "not enabled the node edge-a", "from 0.01 to 100", "Saved now: 7%", "Without a value: 3%, default"},
		{"es", true, "Pérdida por encima de: 3% predeterminado", "2,5% toda la instalación", "no habilitada el nodo edge-a", "de 0.01 a 100", "Guardado ahora: 7%", "Sin un valor: 3%, predeterminado"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			agent(t, r, "edge-a")
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1300})
			seen := func(shown string) {
				t.Helper()
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", shown, wide)
				}
				browser.Accessible(t, p)
				shot(p, "rules-"+shown+"-"+name)
				r.Clock.Forward(5 * time.Second)
			}
			rule := func(scope string) string {
				p.Go(r.URL + "/rules")
				return plain(browser.Eval[string](p, fmt.Sprintf(ruleOf, scope)))
			}
			set := func(id, value string) {
				browser.Eval[bool](p, fmt.Sprintf(`(document.getElementById(%q).value = %q, true)`, id, value))
			}

			p.Do(blur())
			p.Press("gr")
			p.Until(`location.pathname === "/rules" && document.getElementById("rules") !== null`)
			seen("list")
			if got := rule(""); !strings.Contains(got, x.standard) {
				t.Errorf("the rule is %q", got)
			}

			// A value that is refused stays, with the reason, and then one
			// that is not.
			p.Follow(`a[href="/rules/media.loss"]`)
			seen("one")
			set("max_loss_pct", "120")
			p.Allow("400")
			p.Follow("#rule button.primary")
			if got := p.Text("#not-accepted"); !strings.Contains(got, x.refused) || browser.Eval[string](p, `document.getElementById("max_loss_pct").value`) != "120" || browser.Eval[string](p, `document.getElementById("max_loss_pct").ariaInvalid`) != "true" {
				t.Errorf("refused: %q", got)
			}
			seen("refused")
			set("max_loss_pct", "2,5")
			p.Follow("#rule button.primary")
			if got := rule(""); !strings.Contains(got, x.whole) {
				t.Errorf("the rule is %q", got)
			}

			// 3: another value for a node, which the list has below.
			p.Go(r.URL + "/rules/media.loss")
			set("scope", "node:edge-a")
			p.Follow("#scopes button")
			set("enabled", "off")
			p.Follow("#rule button.primary")
			if got := rule("node:edge-a"); !strings.Contains(got, x.node) {
				t.Errorf("the rule of the node is %q", got)
			}
			seen("scopes")

			// 10: two people change the same rule.
			other := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1300})
			_, secret := r.Token("other "+name, []access.Permission{access.ViewCalls, access.ManageRules})
			other.Go(r.URL + "/rules/media.loss")
			signIn(other, secret)
			p.Go(r.URL + "/rules/media.loss")
			set("max_loss_pct", "7")
			p.Follow("#rule button.primary")
			browser.Eval[bool](other, `(document.getElementById("max_loss_pct").value = "4", true)`)
			other.Allow("412")
			other.Follow("#rule button.primary")
			if got := plain(other.Text("#max_loss_pct-now")); got != x.now || browser.Eval[string](other, `document.getElementById("max_loss_pct").value`) != "4" || !strings.Contains(other.Text("#why"), "AZ-1502") {
				t.Errorf("changed meanwhile: %q, %q", got, other.Text("#why"))
			}
			browser.Accessible(t, other)
			shot(other, "rules-changed-"+name)
			other.Follow("#rule button.primary")
			if got := rule(""); !strings.Contains(got, ": 4%") {
				t.Errorf("after saving again: %q", got)
			}

			// Back to the default, here and at the node.
			for _, scope := range []string{"?scope=node:edge-a", ""} {
				p.Go(r.URL + "/rules/media.loss" + scope)
				p.Follow("#return")
			}
			if got := plain(p.Text("#max_loss_pct-about")); !strings.HasPrefix(got, x.back) {
				t.Errorf("after returning: %q", got)
			}
			if got := rule(""); !strings.Contains(got, x.standard) {
				t.Errorf("after returning: %q", got)
			}

			// A profile of their own, and the metrics of the views.
			p.Go(r.URL + "/rules/profiles")
			p.Type("#name", "own-"+x.lang)
			p.Follow("#clone button")
			if got := p.Text("#clones"); !strings.Contains(got, "own-"+x.lang) {
				t.Errorf("the profiles are %q", got)
			}
			seen("profiles")
			p.Go(r.URL + "/rules/metric.asr")
			p.Type("#warning", "60"+kb.Enter)
			p.Until(`document.getElementById("kept") !== null`)
			seen("metric")
			p.Follow("#return")
		})
	}

	// Who can only look sees the values, and no way to change them.
	t.Run("viewer", func(t *testing.T) {
		_, secret := r.Token("viewer", []access.Permission{access.ViewCalls})
		p := browser.Open(t, browser.Options{})
		p.Go(r.URL + "/rules")
		signIn(p, secret)
		if browser.Eval[int](p, `document.querySelectorAll("main a, main form").length`) != 0 || !strings.Contains(p.Text("#rules"), "3%") {
			t.Errorf("the page has %q", p.Text("main"))
		}
		p.Allow("403")
		p.Go(r.URL + "/rules/media.loss")
		if got := p.Text("main"); !strings.Contains(got, "AZ-1321") {
			t.Errorf("one rule: %q", got)
		}
	})
}

// Requirements: 006/FR-009, 006/FR-034
func TestRulesOnSmallScreensAndWithoutScript(t *testing.T) {
	r := withCalls(t)
	agent(t, r, strings.Repeat("node-", 12)+"last")
	for _, width := range []int{390, 1024, 1920} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			p := searching(t, r, browser.Options{Width: width, Lang: "es"})
			for i, path := range []string{"/rules", "/rules/media.one-way", "/rules/metric.srd_p95", "/rules/profiles"} {
				p.Go(r.URL + path)
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", path, wide)
				}
				browser.Accessible(t, p)
				shot(p, fmt.Sprintf("rules-%d-%d", width, i))
				r.Clock.Forward(5 * time.Second)
			}
		})
	}
	t.Run("without script", func(t *testing.T) {
		p := searching(t, r, browser.Options{NoScript: true})
		p.Go(r.URL + "/rules/media.loss")
		p.Type("#max_loss_pct", "9")
		p.Follow("#rule button.primary")
		if p.Text("#kept") == "" {
			t.Errorf("not saved: %q", p.Text("main"))
		}
	})
}
