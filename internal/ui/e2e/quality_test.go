// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const (
	// counted are the calls of the search that is open; its pages have 200.
	counted = `document.querySelectorAll("tbody tr[data-row]").length`
	// widest are the calls of the cell with most of them, of a row that has a
	// link; it is marked to be selected.
	widest = `((row) => {
  const cells = [...document.querySelectorAll(row + " td[data-calls]")].filter((x) => x.querySelector("a"));
  const [cell] = cells.toSorted((a, b) => b.dataset.calls - a.dataset.calls);
  if (cell) cell.querySelector("a").id = "chosen";
  return cell ? Number(cell.dataset.calls) : -1;
})(%q)`
)

// The scenarios of quality over time, and those of trunks that need it: each
// value leads to its calls, and says what it does not know.
//
// Requirements: 006/FR-019, 006/FR-021, 006/FR-033, 006/FR-034, 006/FR-035
func TestQuality(t *testing.T) {
	r := webrig.Start(t, "")
	p := searching(t, r, browser.Options{Height: 1300})
	prefer(p, r, map[string]string{"page_size": "200"})
	oneWay := silent(t, r, "one-way@example.com", false, false, false)
	seen := func(p *browser.Page, shown string) {
		t.Helper()
		if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
			t.Errorf("%s: wider than the window: %q", shown, wide)
		}
		browser.Accessible(t, p)
		shot(p, "quality-"+shown)
		r.Clock.Forward(5 * time.Second)
	}

	// 4 of the trunks: without any, by node, with the way to define them.
	p.Do(blur())
	p.Press("gq")
	p.Until(`location.pathname === "/quality" && document.readyState === "complete"`)
	if got := p.Text("#no-trunks"); !strings.Contains(got, "Define trunks") || p.Text(`.segmented [aria-current]`) != "Nodes" {
		t.Errorf("without trunks: %q", got)
	}
	seen(p, "without-trunks")

	// 5: ASR has no threshold of the product. 3: one call is few, and is not
	// compared, although its media went one way only.
	p.Go(r.URL + "/quality?by=trunk&metric=one_way&last=1h")
	if got := p.Text(`#map tr[data-group="none"]`); !strings.Contains(got, "100%") || !strings.Contains(got, "few") || strings.Contains(got, "▲") {
		t.Errorf("one call: %q", got)
	}
	// 4: from before the collector ran.
	p.Go(r.URL + "/quality?by=trunk&metric=one_way&last=6h&step=1h")
	if got := p.Text(`#map tr[data-group="none"]`); !strings.Contains(got, "no data") {
		t.Errorf("before the collector ran: %q", got)
	}
	// One action to the calls, and two more to the evidence.
	if n := browser.Eval[int](p, fmt.Sprintf(widest, `#map tr[data-group="none"]`)); n != 1 {
		t.Fatalf("the cell has %d calls", n)
	}
	p.Follow("#chosen")
	if n := browser.Eval[int](p, counted); n != 1 || sent(t, p, "q") != "trunk:none" {
		t.Errorf("%d calls of %s", n, p.URL())
	}
	p.Follow(fmt.Sprintf(`[data-row="%s"] a`, oneWay))
	p.Until(`document.querySelector("#findings a[data-stream]") !== null`)
	p.Click("#findings a[data-stream]")
	p.Until(`document.querySelector("#streams tr[aria-current]") !== null`)

	r.Traffic()
	// The same hours a week before, with fewer that failed.
	now := r.Clock.Now()
	from := now.Add(-7*24*time.Hour - 3*time.Hour).Truncate(time.Hour)
	r.Observed(from, from.Add(4*time.Hour))
	var before []*writeq.CallRecord
	for i := range 80 {
		at := from.Add(time.Duration(i) * time.Minute)
		before = append(before, &writeq.CallRecord{
			CallID: "week-" + strconv.Itoa(i), FirstAt: at, Nodes: []string{"edge-a"}, CountNode: new("edge-a"), Trunk: new("carrier-a"), FinalStatus: new(200), AnswerAt: new(at.Add(time.Second)), DurationMS: new(int64(1000)), Outcome: new("answered"),
		})
	}
	r.Count(before...)
	r.Quality.FlushAll(r.Clock.Now())

	// 1: the value of each cell is that of its calls.
	for by, names := range map[string][]string{"trunk": {"carrier-a", "carrier-b"}, "destination": {"mobile", "none"}, "node": {"edge-b"}} {
		for _, name := range names {
			p.Go(r.URL + "/quality?last=6h&step=1h&metric=ner&by=" + by)
			row := fmt.Sprintf(`#map tr[data-group=%q]`, name)
			n := browser.Eval[int](p, fmt.Sprintf(widest, row))
			value := browser.Eval[string](p, `document.getElementById("chosen")?.textContent ?? ""`)
			p.Follow("#chosen")
			if got := browser.Eval[int](p, counted); n < 1 || got != n {
				t.Errorf("%s %s: the cell has %d calls, its search %d: %s", by, name, n, got, p.URL())
			}
			if name != "carrier-b" {
				continue
			}
			// NER counts those that were answered, were busy or were cancelled.
			address := strings.Replace(p.URL(), "q=trunk%3Acarrier-b", "q=trunk%3Acarrier-b+code%3A503", 1)
			p.Go(address)
			ineffective := browser.Eval[int](p, counted)
			percent, _ := strconv.ParseFloat(strings.Trim(value, "▲ %"), 64)
			if want := 100 * float64(n-ineffective) / float64(n); ineffective < 1 || percent-want > 0.051 || want-percent > 0.051 {
				t.Errorf("the cell says %s, and %d of its %d calls failed", value, ineffective, n)
			}
		}
	}

	p.Go(r.URL + "/quality?last=12h&step=1h")
	if got := p.Text("#exceeds"); !strings.Contains(got, "counts in both") {
		t.Errorf("calls with two trunks: %q", got)
	}
	if n := browser.Eval[int](p, `document.querySelectorAll("#map .crossed.default").length`); n == 0 || browser.Eval[int](p, colored) != 0 {
		t.Errorf("%d cells beyond the threshold, or one has color", n)
	}
	// 2: the difference with the weeks before, and how many had data.
	if got := plain(p.Text(`#map tr[data-group="carrier-a"]`)); !strings.Contains(got, "∆ −") || !strings.Contains(got, "pp") || !strings.Contains(got, "100% · 1 wk") {
		t.Errorf("compared: %q", got)
	}
	seen(p, "map")
	// With the keys, from cell to cell.
	browser.Eval[bool](p, fmt.Sprintf(widest, `#map tr[data-group="carrier-a"]`)+` > 0 && (document.getElementById("chosen").focus(), true)`)
	column := browser.Eval[int](p, `document.activeElement.closest("td").cellIndex`)
	p.Press(kb.ArrowDown)
	if got := browser.Eval[[]any](p, `[document.activeElement.closest("tr").dataset.group, document.activeElement.closest("td").cellIndex]`); got[0] != "carrier-b" || int(got[1].(float64)) != column {
		t.Errorf("one row down is %v", got)
	}

	// The trend: every metric, and what the failures were.
	p.Follow(`#map tr[data-group="carrier-b"] th a`)
	if got := p.Text("#trend-title"); got != "Carrier B" || sent(t, p, "last") != "12h" || browser.Eval[int](p, `document.querySelectorAll("[data-metric]").length`) != len(definitions.ViewMetrics) {
		t.Errorf("the trend of %q: %s", got, p.URL())
	}
	total := browser.Eval[int](p, `Number(document.getElementById("calls").textContent.replace(/\D/g, ""))`)
	sum := browser.Eval[int](p, `[...document.querySelectorAll("#trend tr[data-calls]")].reduce((n, x) => n + Number(x.dataset.calls), 0)`)
	if cells := browser.Eval[int](p, `[...document.querySelectorAll("#trend [data-calls]")].reduce((n, x) => n + Number(x.dataset.calls), 0)`); total < 100 || max(sum, cells) != total {
		t.Errorf("%d calls, and %d in the steps", total, max(sum, cells))
	}
	seen(p, "trend")
	failed := browser.Eval[int](p, `Number(document.querySelector('#codes tr[data-code="503"] td:last-child').textContent)`)
	p.Follow(`#codes tr[data-code="503"] a`)
	if n := browser.Eval[int](p, counted); failed < 1 || n != failed {
		t.Errorf("%d calls with 503, and %d in the search", failed, n)
	}

	// The live panel, by trunk, and the trunks with their last hour.
	p.Go(r.URL + "/live")
	p.Until(`document.querySelectorAll('#strip tr[data-strip="carrier-b"] a').length > 5`)
	if got := plain(p.Text("#hour-ner") + p.Text("#hour-ner-of")); !strings.Contains(got, "%") || !strings.Contains(got, "calls") {
		t.Errorf("the last hour: %q", got)
	}
	r.Clock.Forward(time.Minute)
	browser.Eval[bool](p, `(document.querySelector("#strip tr").dataset.old = "yes", true)`)
	p.Until(`document.querySelector("#strip tr[data-old]") === null && document.querySelectorAll("#strip tr").length >= 3`) // written by the script
	at := r.Clock.Now()
	r.Play(webrig.Message{At: at, First: "INVITE sip:5550002@example.com SIP/2.0", CallID: "now@example.com", CSeq: "1 INVITE"})
	r.Live("now@example.com", 1)
	p.Until(`[...document.querySelectorAll("#strip [data-active]")].some((x) => x.textContent === "1")`)
	seen(p, "live")
	p.Go(r.URL + "/trunks")
	if got := plain(rowOf(p, "trunk", "carrier-a")); strings.Count(got, "%") != 3 {
		t.Errorf("the last hour of a trunk: %q", got)
	}

	// Limited to a node, in the other language and theme.
	_, secret := r.Token("limited", []access.Permission{access.ViewCalls}, "edge-b")
	other := browser.Open(t, browser.Options{Lang: "es", Dark: true, Height: 1300})
	other.Go(r.URL + "/quality?last=6h&step=1h&by=trunk")
	signIn(other, secret)
	prefer(other, r, map[string]string{"page_size": "200"})
	other.Go(r.URL + "/quality?last=6h&step=1h&by=trunk")
	n := browser.Eval[int](other, fmt.Sprintf(widest, `#map tr[data-group="carrier-b"]`))
	seen(other, "limited")
	other.Follow("#chosen")
	if got := browser.Eval[int](other, counted); n < 1 || got != n || !strings.Contains(sent(t, other, "q"), "node.first:edge-b") {
		t.Errorf("limited: the cell has %d calls, its search %d", n, got)
	}
	other.Go(r.URL + "/quality/trend?trunk=carrier-b&last=6h")
	seen(other, "trend-limited")
	other.Go(r.URL + "/live")
	seen(other, "live-limited")

	// A threshold that somebody confirmed has color.
	d := r.Definitions.Current().Document().Clone()
	d.Metrics.All = map[string]definitions.MetricChange{"ner": {Warning: new(90.0), Critical: new(80.0)}}
	if _, err := r.Definitions.Change(d.Version, "root", d, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	p.Go(r.URL + "/quality?last=12h&step=1h&compare=0")
	if n := browser.Eval[int](p, `document.querySelectorAll("#map .crossed.critical").length`); n == 0 {
		t.Error("no color for a threshold that was confirmed")
	}
	seen(p, "confirmed")
}
