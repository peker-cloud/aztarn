// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/stage"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// ui-open opens pages of a collector with the golden calls in a browser of
// this computer (spec 005 FR-019, SC-001, SC-003). Every visit has a browser
// profile of its own, so nothing is in its cache.
func init() {
	RegisterSystem(SystemBench{Name: "ui-open", Named: true, Budgets: []string{"ui.page_weight", "ui.live_first", "ui.call_first", "ui.call_pause"}, Run: openPages})
}

const (
	uiVisits   = 5
	uiMessages = 5000 // of the long call
)

// uiWeight is what a page weighs as it came: its HTML, styles and scripts,
// compressed. The data that arrives later is not in it.
const uiWeight = `performance.getEntries().filter((x) => x.entryType === "navigation" || x.entryType === "resource" && /\.(css|js)$/.test(new URL(x.name).pathname)).reduce((n, x) => n + x.encodedBodySize, 0) / 1024`

func openPages(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	var weight, live, first, pause []float64
	heaviest := ""
	defer browser.Stop()
	err := stage.Run(ctx, os.Stderr, func(t testing.TB) {
		r := webrig.Start(t, filepath.Join(env.Root, "testdata", "golden"), func(c *config.Config) {
			c.Limits.HopsPerCall, c.Limits.RawBytesPerCall = 2*uiMessages, 16<<20
			c.Search.MaxRange = config.Duration(400 * 24 * time.Hour)
		})
		_, secret := r.Token("operator", nil)
		signedIn := func(lang string) *browser.Page {
			p := browser.Open(t, browser.Options{Lang: lang})
			p.Go(r.URL + "/sign-in")
			p.Type("#token", secret)
			p.Follow("button.primary")
			r.Clock.Forward(time.Minute) // below the limits of requests
			return p
		}
		call := func(name string) string { return r.Calls[name][0].String() }
		pages := []string{
			"/sign-in", "/live", "/search?" + url.Values{"q": {""}, "last": {"399d"}}.Encode(), "/calls/" + call("three-node-skew-50ms"),
			"/compare?" + url.Values{"a": {call("busy")}, "b": {call("codec-change")}}.Encode(), "/deep-searches", "/nodes", "/system", "/preferences", "/about",
		}
		for _, lang := range []string{"en", "es"} {
			p := signedIn(lang)
			for _, path := range pages {
				from := p
				if path == "/sign-in" {
					from = browser.Open(t, browser.Options{Lang: lang})
				}
				from.Go(r.URL + path)
				r.Clock.Forward(10 * time.Second)
				w := browser.Eval[float64](from, uiWeight)
				if w < 10 {
					t.Fatalf("%s: a weight of %.1f KiB", path, w)
				}
				if weight = append(weight, w); w >= maxOf(weight) {
					heaviest = path
				}
			}
		}

		uuid := r.LongCall(uiMessages)
		for i := range uiVisits {
			p := signedIn("en")
			id := fmt.Sprintf("live-%d@example.com", i)
			r.Play(webrig.Message{At: r.Clock.Now(), First: "INVITE sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE"})
			r.Live(id, 1)
			p.Go(r.URL + "/live")
			p.Until(`performance.getEntriesByName("live").length > 0 && document.querySelector("[data-row]")`)
			live = append(live, browser.Eval[float64](p, `performance.getEntriesByName("live")[0].startTime`))
			p.Go(r.URL + "/about") // ends its stream: a token has a limit

			p = signedIn("en")
			p.Go(r.URL + "/calls/" + uuid)
			p.Until(`performance.getEntriesByName("ladder").length > 0`)
			first = append(first, browser.Eval[float64](p, `performance.getEntriesByName("ladder")[0].startTime`))
			pause = append(pause, browser.Eval[float64](p, webrig.LadderPause))
			p.Go(r.URL + "/about")
		}
	})
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "bench: ui-open: the heaviest page is %s; %d visits without a cache: first live data after %.0f ms, first messages of %d after %.0f ms, longest pause %.0f ms\n", heaviest, uiVisits, live, uiMessages, first, pause)
	return []Measurement{
		{BudgetID: "ui.page_weight", Values: weight},
		{BudgetID: "ui.live_first", Values: live},
		{BudgetID: "ui.call_first", Values: first},
		{BudgetID: "ui.call_pause", Values: pause},
	}, nil
}

func maxOf(list []float64) (m float64) {
	for _, x := range list {
		m = max(m, x)
	}
	return m
}
