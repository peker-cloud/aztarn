// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// searching is a collector with the golden calls, and a tab at its search.
func searching(t *testing.T, r *webrig.Rig, o browser.Options) *browser.Page {
	t.Helper()
	_, secret := r.Token(t.Name(), nil)
	p := browser.Open(t, o)
	p.Go(r.URL + "/search")
	signIn(p, secret)
	at(t, p, r.URL+"/search")
	return p
}

func withCalls(t *testing.T) *webrig.Rig {
	return webrig.Start(t, "../../../testdata/golden", func(c *config.Config) { c.Search.MaxRange = config.Duration(400 * 24 * time.Hour) })
}

// everything is the address of a search over every golden call but one.
func everything(r *webrig.Rig, q string) string {
	return r.URL + "/search?" + url.Values{"q": {q}, "last": {"399d"}}.Encode()
}

// sent is a parameter of the address of the page.
func sent(t *testing.T, p *browser.Page, name string) string {
	t.Helper()
	u, err := url.Parse(p.URL())
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get(name)
}

const (
	chips   = `[...document.querySelectorAll("[data-tokens] .chip")].map((x) => x.dataset.token)`
	focused = `(document.activeElement.id || document.activeElement.dataset.row || document.activeElement.textContent)`
	// Nothing goes past the edge, also where the window hides it.
	inside = `[...document.querySelectorAll(".content *, .toolbar *")].filter((e) => e.checkVisibility() && !e.closest(".scroll *, datalist, option, .unseen") && e.getBoundingClientRect().right > Math.min(innerWidth, document.querySelector(".content").getBoundingClientRect().right) + 0.5).map((e) => e.outerHTML.slice(0, 90))`
)

func tokens(p *browser.Page) string { return strings.Join(browser.Eval[[]string](p, chips), " ") }

// The scenarios of the story, in both languages and themes.
//
// Requirements: 005/FR-005, 005/FR-006, 005/FR-012, 005/FR-018, 005/FR-029
func TestSearch(t *testing.T) {
	r := withCalls(t)
	for _, x := range []struct {
		lang                                          string
		dark                                          bool
		calls, none, notMeasured, longest, meant, add string
	}{
		{"en", false, "calls", "No stored call", "does not measure: tenant", "400d", "Did you mean", "Add a filter"},
		{"en", true, "calls", "No stored call", "does not measure: tenant", "400d", "Did you mean", "Add a filter"},
		{"es", false, "llamadas", "Ninguna llamada", "no mide: tenant", "400d", "Quizás quiso decir", "Agregar un filtro"},
		{"es", true, "llamadas", "Ninguna llamada", "no mide: tenant", "400d", "Quizás quiso decir", "Agregar un filtro"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark, Zone: "America/Buenos_Aires"})
			p.Until(`document.activeElement.id === "q"`)
			browser.Accessible(t, p)
			shot(p, "search-empty-"+name)

			// 1: tokens and results; a mistake is marked and the text stays.
			p.Go(everything(r, "-code:486 callid:none OR code:200"))
			if got := tokens(p); got != "-code:486 callid:none OR code:200" {
				t.Errorf("tokens %q", got)
			}
			if browser.Eval[string](p, `document.getElementById("q").value`) != "" || !strings.Contains(p.Text("#count"), x.calls) {
				t.Errorf("%q", p.Text("#count"))
			}
			if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
				t.Errorf("wider than the window: %q", wide)
			}
			browser.Accessible(t, p)
			shot(p, "search-results-"+name)

			p.Go(everything(r, `node:"ñ" too:*0142`))
			p.Until(`document.activeElement.id === "q" && getSelection().toString() === "too"`)
			if got := browser.Eval[string](p, `document.getElementById("q").value`); got != `node:"ñ" too:*0142` || !strings.Contains(p.Text("main"), x.meant) {
				t.Errorf("kept %q", got)
			}
			browser.Accessible(t, p)
			shot(p, "search-mistake-"+name)

			// 2: only a number, and the assisted filter.
			p.Go(r.URL + "/search")
			p.Type("#q", "+54 11 5555-0142"+kb.Enter)
			p.Until(`location.search.includes("number%3A541155550142")`)
			if !strings.Contains(p.Text("main"), x.none) {
				t.Error("no calls, and the page does not say so")
			}
			r.Clock.Forward(10 * time.Second) // below the rate of the API

			p.Go(everything(r, "code:200"))
			if got := p.Text("summary.button"); got != x.add {
				t.Errorf("%q", got)
			}
			p.Click("summary.button")
			p.Do(focusOn("#field"))
			p.Press("codec")
			p.Until(`document.getElementById("field").value === "codec" && document.querySelector("#op [value=greater]").disabled`)
			p.Type("#value", "PCMA")
			browser.Accessible(t, p)
			shot(p, "search-filter-"+name)
			p.Follow(".filters button")
			if got := sent(t, p, "q"); got != "code:200 codec:PCMA" {
				t.Errorf("with the filter: %q", got)
			}

			// 4: over the maximum, with the counts.
			p.Go(r.URL + "/search?" + url.Values{"q": {"code:200"}, "last": {"1000d"}}.Encode())
			if !strings.Contains(p.Text("#why"), x.longest) || browser.Eval[int](p, `document.querySelectorAll("#counts rect").length`) == 0 {
				t.Errorf("over the maximum: %q", p.Text("#why"))
			}
			browser.Accessible(t, p)
			shot(p, "search-counts-"+name)

			// 5: what is not measured.
			p.Go(everything(r, "tenant:a"))
			if !strings.Contains(p.Text("main .notice"), x.notMeasured) {
				t.Errorf("%q", p.Text("main .notice"))
			}
			browser.Accessible(t, p)

			// 6: back to the list.
			p.Go(everything(r, ""))
			was := p.URL()
			p.Do(blur())
			p.Press("jjjjjjjjjjjjjjjjjjjj") // the first one goes to the first row
			row := browser.Eval[string](p, `document.querySelectorAll("[data-row]")[19].dataset.row`)
			p.Until(focused + ` === "` + row + `"`)
			shot(p, "search-row-"+name)
			y := browser.Eval[float64](p, "scrollY")
			p.Go(r.URL + "/license")
			p.Do(back())
			p.Until(`document.querySelector("[data-list]") !== null`)
			at(t, p, was)
			p.Until(fmt.Sprintf(`%s === %q && Math.abs(scrollY - %f) < 40`, focused, row, y))
			if got := browser.Eval[string](p, "JSON.stringify(history.state) + JSON.stringify(sessionStorage) + JSON.stringify(localStorage)"); got != `{"row":"`+row+`"}{}{}` {
				t.Errorf("the browser keeps %s", got)
			}
			r.Clock.Forward(10 * time.Second)
		})
	}
}

// Tokens, suggestions and results, with the keyboard only.
//
// Requirements: 005/FR-006, 005/FR-007, 005/FR-012, 005/FR-026
func TestSearchKeyboard(t *testing.T) {
	r := withCalls(t)
	p := searching(t, r, browser.Options{})
	p.Until(`document.activeElement.id === "q" && document.activeElement.getAttribute("role") === "combobox"`)
	before := browser.Eval[int](p, `performance.getEntriesByType("resource").filter((x) => !x.name.endsWith(".svg")).length`)
	// A field, by its beginning.
	p.Press("rele")
	p.Until(`document.querySelectorAll("#suggestions [role=option]").length === 1`)
	browser.Accessible(t, p)
	p.Press(kb.ArrowDown + kb.Enter)
	p.Until(`document.getElementById("q").value === "release:" && document.querySelectorAll("#suggestions [role=option]").length === 3`)
	p.Press(kb.ArrowDown + kb.ArrowDown)
	p.Until(`document.getElementById(document.getElementById("q").getAttribute("aria-activedescendant")).textContent === "release:callee"`)
	p.Press(kb.Enter)
	expect := func(want, value string) {
		t.Helper()
		p.Until(fmt.Sprintf(`%s.join(" ") === %q && document.getElementById("q").value === %q`, chips, want, value))
	}
	expect("release:callee", "")
	// A space ends a condition, but not inside quotes nor without a field.
	p.Press(`-ua:"a b`)
	expect("release:callee", `-ua:"a b`)
	p.Press(`" code:200 `)
	expect(`release:callee -ua:"a b" code:200`, "")
	p.Press("John Smith")
	expect(`release:callee -ua:"a b" code:200`, "John Smith")
	p.Press(strings.Repeat(kb.Backspace, 10))
	// Back into the last one.
	p.Press(kb.Backspace)
	expect(`release:callee -ua:"a b"`, "code:200")
	p.Press(kb.Backspace + kb.Backspace + kb.Backspace + "486 ")
	expect(`release:callee -ua:"a b" code:486`, "")
	// To the one in the middle, which goes; then the first one, which changes.
	p.Press(kb.ArrowLeft + kb.ArrowLeft + kb.Delete)
	expect("release:callee code:486", "")
	p.Until(focused + ` === "code:486"`)
	p.Press(kb.ArrowLeft + kb.Enter)
	expect("code:486", "release:callee")
	p.Press(kb.Escape + strings.Repeat(kb.Backspace, 6) + "caller")
	if n := browser.Eval[int](p, `performance.getEntriesByType("resource").filter((x) => !x.name.endsWith(".svg")).length`); n != before {
		t.Errorf("%d requests while writing", n-before)
	}
	p.Press(kb.Escape + kb.Enter)
	p.Until(`location.search.includes("release")`)
	if got := sent(t, p, "q"); got != "release:caller code:486" {
		t.Errorf("sent %q", got)
	}

	// Shortcuts: the list, the field, and the screen.
	p.Go(everything(r, ""))
	p.Press("j")
	p.Until(`document.activeElement.matches("tr[data-row]")`)
	p.Press("/")
	p.Until(`document.activeElement.id === "q"`)
	p.Do(blur())
	p.Press("gs")
	p.Until(`location.pathname === "/search" && location.search === ""`)

	// Copying: always the period, unless the other link is chosen.
	p.Go(everything(r, "code:200"))
	for button, want := range map[string]string{`[data-link=""]`: p.URL(), `[data-link=again]`: everything(r, "code:200")} {
		p.Do(blur())
		browser.Eval[bool](p, `navigator.clipboard.writeText = async (x) => { window.copied = x; }, true`)
		p.Click(button)
		p.Until("window.copied")
		got, _ := url.Parse(browser.Eval[string](p, "window.copied"))
		if w, _ := url.Parse(want); got.Query().Encode() != w.Query().Encode() {
			t.Errorf("%s copies %s, want %s", button, got, want)
		}
		p.Until(`document.querySelector(".said")?.textContent === "Copied."`)
		browser.Eval[bool](p, `window.copied = "", document.getElementById("said").textContent = "", true`)
	}
}

// Requirements: 005/FR-002, 005/FR-012
func TestSearchWithoutScript(t *testing.T) {
	r := withCalls(t)
	p := searching(t, r, browser.Options{NoScript: true})
	p.Type("#q", "code:200")
	p.Follow("button.primary")
	if sent(t, p, "q") != "code:200" || sent(t, p, "last") != "" || sent(t, p, "from") == "" {
		t.Errorf("at %s", p.URL())
	}
	p.Go(everything(r, "code:200"))
	if !strings.Contains(p.Text("#count"), "calls") || p.Text("tbody tr") == "" {
		t.Error("no results")
	}
	p.Click("summary.button")
	p.Type("#value", "PCMA")
	p.Do(focusOn("#field"))
	p.Press("codec")
	p.Follow(".filters button")
	if got := sent(t, p, "q"); got != "code:200 codec:PCMA" {
		t.Errorf("with the filter: %q", got)
	}
	shot(p, "search-noscript")
	p.Follow("#again")
	if sent(t, p, "last") != "" || p.Text("#count") == "" {
		t.Errorf("at %s", p.URL())
	}
}

// Requirements: 005/FR-006
func TestSearchOnSmallScreens(t *testing.T) {
	r := withCalls(t)
	for _, width := range []int{1024, 1920, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			p := searching(t, r, browser.Options{Width: width, Lang: "es"})
			for name, address := range map[string]string{
				"empty": r.URL + "/search", "results": everything(r, ""), "mistake": everything(r, "too:"+strings.Repeat("1", 300)),
				"counts": r.URL + "/search?" + url.Values{"q": {""}, "last": {"1000d"}}.Encode(),
			} {
				p.Go(address)
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", name, wide)
				}
				browser.Accessible(t, p)
				shot(p, fmt.Sprintf("search-%s-%d", name, width))
			}
		})
	}
}
