// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Every row of the table of contracts/rules.md: what the link of an alert
// asks for, and that the calls it finds are those that the alert counted.
//
// Requirements: 009/FR-013
func TestCallsBehind(t *testing.T) {
	want := map[string]string{
		"asr": "partial:no (code:none OR code:>=300)", "ner": "partial:no (code:none OR code:>=300)", "ser": "partial:no (code:none OR code:>=300)", "seer": "partial:no (code:none OR code:>=300)",
		"ineffective": "partial:no (code:408 OR code:500 OR code:503 OR code:504)", "one_way": "media:one_way", "no_media": "media:no_media", "acd": "code:200..299",
		"loss": "loss:>1", "srd": "srd:>2s", "jitter": "jitter:>30ms", "mos": "mos:<3.5", "codes": "(code:500..599 OR code:404)", "share of codes": "code:500..599",
		"findings": "finding:media.loss severity:warning", "attempts": "", "attempts below": "", "attempts by destination": "", "concurrency": "", "media in progress": "(finding:media.one-way OR finding:media.none)",
	}
	for _, c := range scenarios() {
		t.Run(c.name, func(t *testing.T) {
			c.rule.For, c.rule.RecoverAfter = new(0), new(3600)
			if live := c.rule.Type == definitions.AlertConcurrency || c.rule.Type == definitions.AlertMediaInProgress; !live {
				c.rule.Window = 60
			}
			var ended []*writeq.CallRecord
			l := newLab(t, c.rule)
			l.calls.Subscribe(&keeper{&ended}, nil)
			l.during(4*time.Minute, func() { c.off(l) })
			l.during(2*time.Minute, func() { c.on(l) })
			a := l.e.Alerts()[0]
			field := map[string]string{"trunk": "trunk", "node": "node", "destination": "destination"}[a.Object.Kind]
			text := field + ":" + c.object
			if w := want[c.name]; w != "" {
				text += " " + w
			}
			got, _, _ := strings.Cut(a.Link.Query, " ended:")
			if got != text {
				t.Fatalf("%q, want %q", got, text)
			}
			switch a.Basis {
			case definitions.BasisNow:
				if a.Link.Kind != LinkLive || a.Last.Matching != int64(a.Last.Value) {
					t.Errorf("%+v, %+v", a.Link, a.Last)
				}
				if _, err := query.Parse(a.Link.Query, query.Live); err != nil {
					t.Error(err)
				}
				return
			case definitions.BasisStarted:
				if a.Link.Kind != LinkSearch || a.Link.To.Sub(a.Link.From) < time.Minute || a.Last.Matching != int64(a.Last.Value) {
					t.Errorf("%+v, %+v", a.Link, a.Last)
				}
				return
			}
			q, err := query.Parse(a.Link.Query, query.Calls)
			if err != nil {
				t.Fatal(err)
			}
			count := func(q *query.Query, l Link) (n int64) {
				for _, r := range ended {
					if !r.FirstAt.Before(l.From) && r.FirstAt.Before(l.To) && q.Match(storage.QueryValues(r)) {
						n++
					}
				}
				return n
			}
			if n := count(q, a.Link); n != a.Last.Matching || n == 0 {
				t.Errorf("the link finds %d calls, and the alert says %d: %s from %v to %v", n, a.Last.Matching, a.Link.Query, a.Link.From, a.Link.To)
			}
			if q, _ := query.Parse(a.HighestLink.Query, query.Calls); count(q, *a.HighestLink) != a.Highest.Matching {
				t.Errorf("the link of the highest value finds %d calls, and it says %d", count(q, *a.HighestLink), a.Highest.Matching)
			}
			// Calls that end later change nothing.
			l.clk.Advance(10 * time.Second)
			c.on(l)
			if n := count(q, a.Link); n != a.Last.Matching {
				t.Errorf("later it finds %d", n)
			}
		})
	}
}

type keeper struct{ to *[]*writeq.CallRecord }

func (k *keeper) Ended(r *writeq.CallRecord, _ *quality.Values) { *k.to = append(*k.to, r) }
func (k *keeper) Moved(_, _ *quality.Presence)                  {}

// Requirements: 009/FR-013
func TestLinkText(t *testing.T) {
	at := times{first: noon.Add(-5*time.Hour + 300*time.Millisecond), last: noon.Add(-time.Second), since: noon.Add(-5 * time.Minute), now: noon}
	r := &definitions.AlertRule{Type: definitions.AlertCodes, Parameters: definitions.AlertParameters{Codes: []string{"503"}}, Limits: definitions.AlertLimits{Tenants: []string{"x"}, Trunks: []string{"a", "b"}, Nodes: []string{"192.0.2.9/7"}}}
	calls, _ := behind(r, nil)
	l := linkOf(r, Object{Kind: "trunk", Name: "a"}, calls, at)
	if want := `trunk:a tenant:x node.first:192.0.2.9/7 code:503 ended:2026-12-29T11:55:00Z..2026-12-29T11:59:59Z`; !same(t, l.Query, want) {
		t.Errorf("%s", l.Query)
	}
	if !l.From.Equal(noon.Add(-5*time.Hour-time.Second)) || !l.To.Equal(noon.Add(time.Second)) {
		t.Errorf("from %v to %v", l.From, l.To)
	}
	u, err := url.Parse(l.Path())
	if err != nil || u.Path != "/search" || u.Query().Get("q") != l.Query || u.Query().Get("from") != "2026-12-29T06:59:59Z" {
		t.Errorf("%s %v", l.Path(), err)
	}
	// A search of the rule stays between parentheses.
	r = &definitions.AlertRule{Type: definitions.AlertMetric, By: "all", Parameters: definitions.AlertParameters{Metric: "one_way"}, Limits: definitions.AlertLimits{Query: "from:1* OR to:2*"}}
	if got := linkOf(r, Object{Kind: "all"}, "media:one_way", at).Query; !same(t, got, "(from:1* OR to:2*) media:one_way ended:2026-12-29T11:55:00Z..2026-12-29T11:59:59Z") {
		t.Error(got)
	}
	// Nobody calls: two hours, by the start.
	r = &definitions.AlertRule{Type: definitions.AlertNoCalls}
	if l := linkOf(r, Object{Kind: "trunk", Name: "none"}, "", at); l.Query != "trunk:none" || l.To.Sub(l.From) != 2*time.Hour+time.Second {
		t.Errorf("%+v", l)
	}
	for want, l := range map[string]Link{"/nodes": {Kind: LinkNode, Node: "edge-a"}, "/system": {Kind: LinkState}, "/live?q=trunk%3Aa": {Kind: LinkLive, Query: "trunk:a"}, "": {}} {
		if l.Path() != want {
			t.Errorf("%q, want %q", l.Path(), want)
		}
	}
}

func same(t *testing.T, a, b string) bool {
	x, err := query.Parse(a, query.Calls)
	if err != nil {
		t.Fatalf("%s: %v", a, err)
	}
	y, err := query.Parse(b, query.Calls)
	if err != nil {
		t.Fatal(err)
	}
	return x.String() == y.String()
}

// A rule that is limited by a search counts only its calls.
//
// Requirements: 009/FR-003
func TestLimitedBySearch(t *testing.T) {
	r := oneWayRule()
	r.Limits.Query = "to:1555* -code:none"
	l := newLab(t, r)
	to := func(number string) func(*writeq.CallRecord) {
		return func(r *writeq.CallRecord) { r.Callee, r.CalleeDigits = &number, &number }
	}
	l.during(5*time.Minute, func() {
		l.ends(5, "carrier-a", to("15550001"))
		l.ends(5, "carrier-a", to("5550001"), oneWay)
		l.ends(5, "carrier-b", oneWay)
	})
	if s, v := l.state("carrier-a"); s != StateWithin || v.Calls != 20 || v.Value != 0 {
		t.Errorf("%s %+v", s, v)
	}
	if s, _ := l.state("carrier-b"); s == StateFiring {
		t.Error("calls without the number are counted")
	}
	l.during(5*time.Minute, func() { l.ends(5, "carrier-a", to("15550001"), oneWay) })
	l.tells("noc started carrier-a/critical 1")
	if a := l.e.Alerts()[0]; !strings.HasPrefix(a.Link.Query, "trunk:carrier-a to:1555* -code:none media:one_way ended:") {
		t.Error(a.Link.Query)
	}
}
