// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	parse "golang.org/x/net/html"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// counted stores 30 calls of a quarter of an hour ago that came from
// carrier-a, 24 of them answered, which left by carrier-b, and one without a
// trunk.
func (s *site) counted() time.Time {
	at := s.Clock.Now().UTC().Truncate(15 * time.Minute).Add(-15 * time.Minute)
	var calls []*writeq.CallRecord
	for i := range 31 {
		c := &writeq.CallRecord{
			CallID: "counted-" + strconv.Itoa(i), FirstAt: at.Add(time.Duration(i) * time.Second), Nodes: []string{"edge-a"}, CountNode: new("edge-a"), Trunk: new("carrier-a"), Destination: new("mobile"),
			FinalStatus: new(200), AnswerAt: new(at.Add(time.Minute)), SetupMS: new(int64(1500)), DurationMS: new(int64(60_000)), Outcome: new("answered"),
		}
		switch {
		case i == 30:
			c.Trunk, c.Destination = nil, nil
		case i%5 == 0:
			c.FinalStatus, c.AnswerAt, c.DurationMS, c.Outcome, c.Nodes, c.CountNode = new(503), nil, nil, new("failed"), []string{"edge-b", "edge-a"}, new("edge-b")
			c.Findings = []writeq.Finding{{Rule: "sip.setup-time", Severity: writeq.SeverityWarning}}
		default:
			c.TrunkOut = new("carrier-b")
		}
		calls = append(calls, c)
	}
	s.Count(calls...)
	return at
}

func (s *site) trunks(names ...string) {
	s.change(func(d *definitions.Document) {
		for i, n := range names {
			d.Trunks = append(d.Trunks, definitions.Trunk{Name: n, Label: "Label of " + n, Matches: []definitions.Match{{Network: fmt.Sprintf("203.0.113.%d/32", i+1)}}})
		}
	})
}

// cells returns the cells with calls of a row of the map, or of the list of
// steps.
func cells(x seen, attribute, name string) (out []*parse.Node) {
	for _, row := range all(x.Node, attribute, name) {
		for _, n := range all(row, "data-calls", "") {
			if v, _ := attr(n, "data-calls"); v != "0" {
				out = append(out, n)
			}
		}
	}
	return out
}

func links(n *parse.Node) (out []string) {
	for x := range n.Descendants() {
		if v, ok := attr(x, "href"); ok && x.Data == "a" {
			out = append(out, v)
		}
	}
	return out
}

// Requirements: 006/FR-019, 006/FR-021, 006/FR-033, 006/FR-034, 006/FR-035
func TestQualityMap(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("operator", nil)
	cookie := s.signIn(secret, false)
	x := s.see("/quality", cookie)
	if x.status != http.StatusOK || !strings.Contains(x.one("no-trunks"), "Define trunks") || strings.Contains(x.body, "carrier-a") {
		t.Fatalf("without trunks: %d %s", x.status, x.one("no-trunks"))
	}
	s.trunks("carrier-a", "carrier-b")
	at := s.counted()
	x = s.see("/quality?step=15m", cookie)
	a, b, none := cells(x, "data-group", "carrier-a"), cells(x, "data-group", "carrier-b"), cells(x, "data-group", "none")
	if len(a) != 1 || len(b) != 1 || len(none) != 1 {
		t.Fatalf("%d, %d and %d cells with calls\n%s", len(a), len(b), len(none), x.one("map"))
	}
	if got := words(a[0]); !strings.Contains(plain(got), "▲ 80%") || !strings.Contains(got, "30") {
		t.Errorf("carrier-a: %q", got)
	}
	// 80 % crosses the default of 90: a sign and an outline, without color.
	if len(all(a[0], "class", "crossed default")) != 1 {
		t.Error("a default threshold gives color, or no sign")
	}
	if got := words(none[0]); !strings.Contains(got, "1 · few") || strings.Contains(got, "▲") {
		t.Errorf("one call: %q", got)
	}
	if !strings.Contains(x.one("exceeds"), "counts in both") || !strings.Contains(x.body, "Label of carrier-a") || !strings.Contains(x.body, "no data") {
		t.Error("it does not say what a call with two trunks counts, or when there is no data")
	}
	// The search has the calls of the cell.
	for query, cell := range map[string]*parse.Node{"trunk:carrier-a": a[0], "trunk:none": none[0]} {
		l := links(cell)
		if len(l) != 1 {
			t.Fatalf("links %q", l)
		}
		u, _ := url.Parse(l[0])
		if q := u.Query(); u.Path != "/search" || q.Get("q") != query || q.Get("from") != at.Format(time.RFC3339Nano) {
			t.Errorf("it leads to %s", l[0])
		}
	}

	// A confirmed threshold gives color.
	s.change(func(d *definitions.Document) {
		d.Metrics.All = map[string]definitions.MetricChange{"ner": {Warning: new(90.0)}}
	})
	x = s.see("/quality?step=15m&compare=0", cookie)
	if a = cells(x, "data-group", "carrier-a"); len(a) != 1 || len(all(a[0], "class", "crossed warning")) != 1 {
		t.Error("a threshold that was set has no color")
	}
	for path, want := range map[string]string{
		"by=destination": "mobile", "by=node": "edge-b", "by=destination&metric=mos_p50": "–", "by=trunk&metric=attempts&last=7d": "30", "by=node&step=1d&last=30d": "edge-a", "metric=srd_p95&step=1m&last=30d": "carrier-a",
	} {
		if x := s.see("/quality?"+path, cookie); x.status != http.StatusOK || !strings.Contains(x.one("map"), want) {
			t.Errorf("%s: %d, without %q", path, x.status, want)
		}
	}
	for _, path := range []string{"metric=x", "step=2m", "compare=9", "last=x", "by=x", "cursor=x"} {
		if x := s.see("/quality?"+path, cookie); x.status != http.StatusBadRequest || x.one("why") == "" || x.field("last") == "no field" {
			t.Errorf("%s: %d", path, x.status)
		}
	}

	// Limited to a node: its calls, and the search says the node.
	_, only := s.Token("limited", []access.Permission{access.ViewCalls}, "edge-b")
	limited := s.signIn(only, false)
	x = s.see("/quality?step=15m&compare=0", limited)
	if a = cells(x, "data-group", "carrier-a"); len(a) != 1 || !strings.Contains(words(a[0]), "6 · few") || !strings.Contains(links(a[0])[0], url.QueryEscape("trunk:carrier-a node.first:edge-b")) {
		t.Errorf("limited to edge-b: %d cells", len(a))
	}
	if x = s.see("/quality?by=node", limited); strings.Contains(x.one("map"), "edge-a") {
		t.Error("it shows another node")
	}
	_, blind := s.Token("blind", []access.Permission{access.ManageSettings})
	if x := s.see("/quality", s.signIn(blind, false)); x.status != http.StatusForbidden {
		t.Errorf("without the permission: %d", x.status)
	}
}

// Requirements: 006/FR-006, 006/FR-033, 006/FR-034, 006/FR-035
func TestQualityTrend(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("operator", nil)
	cookie := s.signIn(secret, false)
	s.trunks("carrier-a", "carrier-b")
	s.counted()
	x := s.see("/quality/trend?trunk=carrier-a&last=6h", cookie)
	if x.status != http.StatusOK || !strings.Contains(x.one("trend-title"), "Label of carrier-a") || len(all(x.Node, "data-metric", "")) != len(definitions.ViewMetrics) {
		t.Fatalf("%d %q", x.status, x.one("trend-title"))
	}
	if got := words(all(x.Node, "data-metric", "asr")[0]); !strings.Contains(plain(got), "80%") {
		t.Errorf("ASR: %q", got)
	}
	sum := 0
	for _, c := range cells(x, "id", "trend") {
		v, _ := attr(c, "data-calls")
		n, _ := strconv.Atoi(v)
		sum += n
		if l := links(c); len(l) != 1 || !strings.Contains(l[0], "trunk%3Acarrier-a") {
			t.Errorf("a step leads to %q", l)
		}
	}
	if sum != 30 || !strings.Contains(x.one("calls"), "30") {
		t.Errorf("%d calls in the steps, %q", sum, x.one("calls"))
	}
	code := all(x.Node, "data-code", "503")
	if len(code) != 1 || !strings.Contains(words(code[0]), "6") || !strings.Contains(links(code[0])[0], url.QueryEscape("trunk:carrier-a code:503")) || len(all(code[0], "class", "number error-code")) != 1 {
		t.Error("the failures by code are not there")
	}
	if f := all(x.Node, "data-finding", "sip.setup-time"); len(f) != 1 || !strings.Contains(links(f[0])[0], url.QueryEscape("finding:sip.setup-time")) {
		t.Error("the findings by rule are not there")
	}
	if got := x.one("setup"); !strings.Contains(got, "24") || !strings.Contains(got, "1.37–1.65") {
		t.Errorf("setup time: %q", got)
	}
	for path, want := range map[string]int{
		"": 200, "?node=edge-a": 200, "?destination=mobile": 200, "?trunk=none": 200, "?trunk=nobody": 200, "?trunk=a&node=b": 400, "?trunk=": 400, "?step=x": 400, "?last=1h&step=1m": 200,
	} {
		if x := s.see("/quality/trend"+path, cookie); x.status != want {
			t.Errorf("%q: %d", path, x.status)
		}
	}
}

// plain writes ordinary spaces for those that do not break.
func plain(s string) string { return strings.ReplaceAll(s, "\u00a0", " ") }

// Before the first call is counted, the live view says so in place of a
// table without rows.
//
// Requirements: 006/FR-033
func TestLiveWithoutStatistics(t *testing.T) {
	s := withCalls(t)
	_, secret := s.Token("operator", nil)
	cookie := s.signIn(secret, false)
	hidden := func(x seen) (note, table bool) {
		_, note = attr(all(x.Node, "id", "no-strip")[0], "hidden")
		_, table = attr(all(x.Node, "class", "scroll map strip")[0], "hidden")
		return note, table
	}
	x := s.see("/live", cookie)
	if note, table := hidden(x); note || !table || x.one("no-strip") == "" {
		t.Errorf("with no statistics: note hidden %v, table hidden %v", note, table)
	}
	if got := x.one("hour-ner-of"); strings.Contains(got, "few") {
		t.Errorf("no call is %q", got)
	}
	s.counted()
	s.Clock.Forward(2 * time.Minute) // the live view reads them once a minute
	if note, table := hidden(s.see("/live", cookie)); !note || table {
		t.Errorf("with statistics: note hidden %v, table hidden %v", note, table)
	}
}
