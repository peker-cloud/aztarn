// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// The calls in progress over time: the highest value and when it was can be
// seen in steps of any length, and a time without the collector is no zero.
//
// Requirements: 006/FR-019, 006/FR-021, 006/FR-033, 006/FR-034
func TestConcurrentCalls(t *testing.T) {
	r := webrig.Start(t, "")
	r.Traffic()
	p := searching(t, r, browser.Options{Height: 1100})
	seen := func(p *browser.Page, shown string) {
		t.Helper()
		if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
			t.Errorf("%s: wider than the window: %q", shown, wide)
		}
		browser.Accessible(t, p)
		shot(p, "concurrency-"+shown)
		r.Clock.Forward(5 * time.Second)
	}
	const most = `document.querySelector("#charts [data-max]").dataset.max`

	// 1: from the trend of a trunk, with the same period.
	p.Go(r.URL + "/quality/trend?trunk=carrier-b&last=6h")
	p.Follow("#concurrency")
	if got := p.Text("#concurrency-title"); got != "Carrier B" || sent(t, p, "last") != "6h" || sent(t, p, "trunk") != "carrier-b" {
		t.Errorf("the calls in progress of %q: %s", got, p.URL())
	}
	top := browser.Eval[string](p, most)
	if top == "0" {
		t.Error("no call was in progress")
	}
	seen(p, "trunk")
	for _, step := range []string{"1m", "15m", "30m", "1h"} {
		p.Go(r.URL + "/concurrency?trunk=carrier-b&last=6h&step=" + step)
		if got := browser.Eval[string](p, most); got != top {
			t.Errorf("in steps of %s the most is %s, and not %s", step, got, top)
		}
		if got := plain(p.Text("#charts .whole")); !strings.Contains(got, ":") {
			t.Errorf("in steps of %s it does not say when: %q", step, got)
		}
	}
	// The pointer reads a step, with everything that the table has.
	browser.Eval[bool](p, `(() => {
  const svg = document.querySelector("#charts svg"), at = svg.getBoundingClientRect();
  svg.dispatchEvent(new PointerEvent("pointermove", { clientX: at.left + at.width / 2, clientY: at.top + 5, bubbles: true }));
  return true;
})()`)
	if got := p.Text("#charts .trend .caption:last-child"); !strings.Contains(got, "Maximum: ") || !strings.Contains(got, "Mean: ") {
		t.Errorf("under the pointer: %q", got)
	}

	// 2: before the collector ran there is no data, and that is no zero.
	p.Go(r.URL + "/concurrency?last=30d&step=1d")
	first := `#concurrent tbody tr`
	browser.Eval[bool](p, `(document.getElementById("steps").open = true)`)
	if got := plain(p.Text(first)); !strings.HasSuffix(got, "no data no data") {
		t.Errorf("before the collector ran: %q", got)
	}
	if n := browser.Eval[int](p, `document.querySelectorAll("#charts .unobserved").length`); n < 25 {
		t.Errorf("%d days are marked", n)
	}
	seen(p, "month")

	// Divided, one chart for each, which leads to it alone.
	p.Go(r.URL + "/concurrency?by=trunk&last=12h")
	if n := browser.Eval[int](p, `document.querySelectorAll("#charts .chart").length`); n != 3 {
		t.Errorf("%d charts for three trunks", n)
	}
	seen(p, "trunks")
	p.Follow(`#charts [data-group="carrier-a"] h3 a`)
	if got := p.Text("#concurrency-title"); got != "Carrier A" {
		t.Errorf("it leads to %q", got)
	}

	// Limited to two nodes, in the other language and theme.
	_, secret := r.Token("limited", []access.Permission{access.ViewCalls}, "edge-a", "edge-b")
	other := browser.Open(t, browser.Options{Lang: "es", Dark: true, Height: 1100})
	other.Go(r.URL + "/concurrency?last=6h")
	signIn(other, secret)
	if got := other.Text("#at-most"); !strings.Contains(got, "Como mucho") {
		t.Errorf("limited to two nodes: %q", got)
	}
	seen(other, "limited")
}
