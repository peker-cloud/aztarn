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
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const (
	savedNames = `[...document.querySelectorAll("#saved a > span:first-of-type")].map((x) => x.textContent).join(",")`
	found      = `document.querySelectorAll("#matches tr").length`
)

func deepRig(t *testing.T) *webrig.Rig {
	return webrig.Start(t, "../../../testdata/golden", func(c *config.Config) {
		c.Search.MaxRange, c.DeepSearch.MaxRange = config.Duration(400*24*time.Hour), config.Duration(400*24*time.Hour)
	})
}

// startDeep sends the form and returns where the deep search is.
func startDeep(t *testing.T, p *browser.Page, r *webrig.Rig, v url.Values) string {
	t.Helper()
	r.Clock.Forward(5 * time.Second) // below the rate of the API
	p.Go(r.URL + "/deep-searches?" + v.Encode())
	p.Follow("#deep-form button.primary")
	if !strings.HasPrefix(p.URL(), r.URL+"/deep-searches/") {
		t.Fatalf("not started: at %s: %s", p.URL(), p.Text("main"))
	}
	return p.URL()
}

// The scenarios of the story, in both languages and themes.
//
// Requirements: 005/FR-005, 005/FR-012, 005/FR-018, 005/FR-029
func TestSearches(t *testing.T) {
	r := deepRig(t)
	for _, x := range []struct {
		lang                                      string
		dark                                      bool
		busy, running, finished, cancelled, every string
	}{
		{"en", false, "dropped messages", "Paused", "Finished", "Cancelled", "everybody"},
		{"en", true, "dropped messages", "Paused", "Finished", "Cancelled", "everybody"},
		{"es", false, "descartó mensajes", "En pausa", "Terminada", "Cancelada", "todos"},
		{"es", true, "descartó mensajes", "En pausa", "Terminada", "Cancelada", "todos"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark, Zone: "America/Buenos_Aires"})
			fits := func(what string) {
				t.Helper()
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", what, wide)
				}
				browser.Accessible(t, p)
				shot(p, "searches-"+what+"-"+name)
			}

			// 1: saved, in the sidebar, run, changed, and deleted.
			p.Go(everything(r, "code:200"))
			p.Click("#save summary")
			p.Type("#new-name", "Answered "+name)
			fits("save")
			p.Follow("#save button")
			if got := browser.Eval[string](p, savedNames); !strings.HasPrefix(got, "Answered "+name) || sent(t, p, "saved") == "" {
				t.Errorf("the sidebar has %q", got)
			}
			fits("saved")
			browser.Eval[bool](p, `navigator.clipboard.writeText = async (x) => { window.copied = x; }, true`)
			p.Click(`[data-link=""]`)
			p.Until(`window.copied && !window.copied.includes("saved=") && window.copied.includes("q=code%3A200")`)
			p.Go(r.URL + "/live")
			p.Follow(`#saved a`)
			from, _ := time.Parse(time.RFC3339, sent(t, p, "from"))
			to, _ := time.Parse(time.RFC3339, sent(t, p, "to"))
			if tokens(p) != "code:200" || to.Sub(from) != 399*24*time.Hour || r.Clock.Now().Sub(to) > time.Minute {
				t.Errorf("runs %q from %s to %s", tokens(p), from, to)
			}
			p.Type("#q", "codec:PCMA"+kb.Enter)
			p.Until(`document.getElementById("not-saved") !== null`)
			p.Click("#change-saved summary")
			p.Click("#change-saved [name=shared]")
			fits("change")
			p.Follow("#change-saved button")
			if got := p.Text("#saved-search .caption"); !strings.Contains(got, x.every) || browser.Eval[bool](p, `document.getElementById("not-saved") !== null`) {
				t.Errorf("after the change: %q", got)
			}
			p.Go(r.URL + "/search")
			if got := p.Text("#all-saved"); !strings.Contains(got, "code:200 codec:PCMA") {
				t.Errorf("%q", got)
			}
			fits("all-saved")
			p.Follow("#saved a")
			p.Click("#delete-saved summary")
			fits("delete")
			p.Follow("#delete-saved button")
			at(t, p, r.URL+"/search")
			if browser.Eval[bool](p, `document.body.textContent.includes("Answered `+name+`")`) {
				t.Error("it is still there")
			}
			r.Clock.Forward(10 * time.Second)

			// 2: header: is offered as a deep search, which does not start.
			p.Go(everything(r, `node:node-a header:"Via=branch"`))
			fits("offer")
			started := browser.Eval[int](p, `fetch("/api/v1/deep-searches").then((x) => x.json()).then((x) => x.deep_searches.length)`)
			p.Follow("#deep-offer a")
			if q, n := browser.Eval[string](p, `document.getElementById("q").value`), browser.Eval[int](p, `document.querySelectorAll("tbody tr").length`); q != `node:node-a header:"Via=branch"` || n != started {
				t.Errorf("the form has %q, %d started, %d before", q, n, started)
			}
			fits("form")

			// 3: one that is paused says why, also after coming back, and its
			// matches come by themselves.
			first := startDeep(t, p, r, url.Values{"text": {"nothing like this"}, "last": {"1h"}})
			p.Until(fmt.Sprintf(`document.getElementById("deep-state").textContent === %q && document.getElementById("cancel") === null`, x.finished))
			r.Metrics.Counter("collector_drops_total", writeq.ReasonQueueFull).Inc()
			second := startDeep(t, p, r, url.Values{"text": {"branch="}, "header": {"Via"}, "method": {"INVITE"}, "last": {"399d"}})
			if first == second {
				t.Fatal("the same deep search")
			}
			p.Until(fmt.Sprintf(`document.getElementById("deep-state").textContent === %q && document.getElementById("deep-why").textContent.includes(%q)`, x.running, x.busy))
			fits("paused")
			third := startDeep(t, p, r, url.Values{"text": {"x"}, "last": {"1h"}})
			fits("queued")
			p.Follow("#cancel button")
			at(t, p, third)
			if got := p.Text("#deep-state"); got != x.cancelled || browser.Eval[bool](p, `document.getElementById("cancel") !== null`) {
				t.Errorf("after cancelling: %q", got)
			}
			p.Go(r.URL + "/live")
			p.Go(second)
			if got := p.Text("#deep-why"); !strings.Contains(got, x.busy) || browser.Eval[int](p, found) != 0 {
				t.Errorf("after coming back: %q", got)
			}
			r.Clock.Forward(31 * time.Second) // without more drops
			p.Until(`document.getElementById("not-current").hidden`)
			time.Sleep(1500 * time.Millisecond) //aztarn:allow-sleep the deep search has to see that it is calm
			r.Clock.Forward(11 * time.Second)
			p.Until(fmt.Sprintf(`%s >= 100 && document.getElementById("deep-state").textContent === %q && document.getElementById("progress").value === 1 && document.getElementById("cancel") === null`, found, x.finished))
			fits("matches")
			if rows := browser.Eval[int](p, `document.querySelectorAll('#matches [tabindex="0"]').length`); rows != 1 {
				t.Errorf("%d rows are reached with Tab", rows)
			}
			// The rest is on the next page, without a match twice.
			last := browser.Eval[string](p, `document.querySelector("#matches tr:last-child").dataset.row`)
			p.Until(`document.getElementById("next") !== null && !document.getElementById("next").hidden`)
			p.Follow("#next")
			if browser.Eval[int](p, found) == 0 || browser.Eval[bool](p, fmt.Sprintf(`document.querySelector('[data-row="%s"]') !== null`, last)) {
				t.Error("the next page repeats the last match, or is empty")
			}

			// 4: the call opens at the message, and Escape comes back.
			p.Go(second)
			want := browser.Eval[string](p, `new URL(document.querySelectorAll("#matches a")[3].href).searchParams.get("m")`)
			p.Do(blur())
			p.Press("jjjj" + kb.Enter)
			p.Until(fmt.Sprintf(`location.pathname.startsWith("/calls/") && document.querySelector('.hop[aria-selected=true], .hop[tabindex="0"]')?.ariaRowIndex === "%s"`, plus(t, want)))
			p.Press(kb.Escape)
			p.Until(`document.getElementById("matches") !== null`)
			at(t, p, second)
			p.Press(kb.Escape)
			p.Until(`location.pathname === "/deep-searches" && document.querySelectorAll("tbody tr").length === ` + fmt.Sprint(started+3))
			fits("list")
			r.Clock.Forward(10 * time.Second)
		})
	}
}

// plus is the row of a message in the ladder, whose first row has the names.
func plus(t *testing.T, seq string) string {
	t.Helper()
	var n int
	if _, err := fmt.Sscan(seq, &n); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(n + 1)
}

// Requirements: 005/FR-012, 005/FR-032
func TestSavedSearchesAfterARenewal(t *testing.T) {
	r := webrig.Start(t, "")
	id, secret := r.Token("person", nil)
	p := browser.Open(t, browser.Options{})
	p.Go(r.URL + "/search?q=to:*0142&last=24h")
	signIn(p, secret)
	p.Click("#save summary")
	p.Type("#new-name", "My searches")
	p.Follow("#save button")
	_, renewed, _, err := r.APITokens.Renew(id, 0, operator, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Go(r.URL + "/search")
	signIn(p, renewed)
	if got := browser.Eval[string](p, savedNames); got != "My searches" {
		t.Errorf("after the renewal: %q", got)
	}
	p.Follow("#saved a")
	if tokens(p) != "to:*0142" {
		t.Errorf("runs %q", tokens(p))
	}
}

// Requirements: 005/FR-002, 005/FR-012
func TestSearchesWithoutScript(t *testing.T) {
	r := deepRig(t)
	p := searching(t, r, browser.Options{NoScript: true})
	p.Go(everything(r, "code:200"))
	p.Click("#save summary")
	p.Type("#new-name", "Plain")
	p.Follow("#save button")
	p.Follow("#saved a")
	if p.Text("#saved-search h2") != "Plain" {
		t.Error("not open")
	}
	startDeep(t, p, r, url.Values{"text": {"branch="}, "last": {"399d"}})
	r.Until("the end of the deep search", func() bool { return r.Deep.Counts()["finished"] == 1 })
	p.Go(p.URL())
	if p.Text("#deep-state") != "Finished" || p.Text("#matches tr") == "" {
		t.Errorf("%q", p.Text("#deep-state"))
	}
	p.Follow("#next")
	if p.Text("#matches tr") == "" {
		t.Error("the next page is empty")
	}
}

// Requirements: 005/FR-006
func TestSearchesOnSmallScreens(t *testing.T) {
	r := deepRig(t)
	for _, width := range []int{390, 1024, 1920} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			p := searching(t, r, browser.Options{Width: width, Lang: "es"})
			p.Go(everything(r, "code:200"))
			p.Click("#save summary")
			p.Type("#new-name", strings.Repeat("Larga", 15)+fmt.Sprint(width))
			p.Follow("#save button")
			job := startDeep(t, p, r, url.Values{"text": {"branch=" + strings.Repeat("z", 200)}, "q": {"-code:486"}, "last": {"399d"}})
			for name, address := range map[string]string{
				"saved": r.URL + "/search", "list": r.URL + "/deep-searches", "job": job,
				"refused": r.URL + "/search?q=" + url.QueryEscape(`header:"X=`+strings.Repeat("y", 200)+`"`),
			} {
				p.Go(address)
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", name, wide)
				}
				browser.Accessible(t, p)
				shot(p, fmt.Sprintf("searches-%s-%d", name, width))
			}
			r.Clock.Forward(10 * time.Second)
		})
	}
}
