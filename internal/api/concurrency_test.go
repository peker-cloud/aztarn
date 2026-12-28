// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func testConcurrency(t *testing.T, open opener) {
	r, db := newEndpoints(t, func(t *testing.T, days ...storage.Date) (backend, storage.Maintainer) {
		return open(t, append([]storage.Date{storage.DateOf(t0).Add(-7)}, days...)...)
	})
	now := r.clk.Now()
	begin := now.Truncate(time.Hour).Add(-3 * time.Hour)
	clk := clock.NewFake(begin.AddDate(0, 0, -7))
	begun := func() *quality.Collector {
		return quality.NewCollector(quality.Options{Push: func(x writeq.Record) {
			if err := db.Write(t.Context(), []writeq.Record{x}); err != nil {
				t.Error(err)
			}
		}, Limit: 100, Clock: clk, Metrics: r.reg})
	}
	var col *quality.Collector
	pass := func(d time.Duration) {
		for end := clk.Now().Add(d); clk.Now().Before(end); col.Flush(clk.Now()) {
			clk.Advance(min(quality.FlushEvery, end.Sub(clk.Now())))
		}
	}
	a, b := &quality.Presence{Node: "edge-a", TrunkIn: "carrier-a"}, &quality.Presence{Node: "edge-b", TrunkIn: "carrier-a", TrunkOut: "carrier-b", Finding: true}
	hold := func(d time.Duration, list ...*quality.Presence) {
		for _, p := range list {
			col.Moved(nil, p)
		}
		pass(d)
		for _, p := range list {
			col.Moved(p, nil)
		}
	}
	// The week before: four calls at once.
	col = begun()
	hold(time.Minute, a, a, a, a)
	col.FlushAll(clk.Now())
	// Today: three at once at 37 minutes, two nodes in different minutes, and
	// a restart that leaves 20 minutes without data.
	clk.AdvanceTo(begin)
	col = begun()
	pass(37 * time.Minute)
	hold(time.Minute, a, a, b)
	pass(2 * time.Minute)
	hold(time.Minute, b, b)
	pass(19 * time.Minute) // one hour
	col.FlushAll(clk.Now())
	clk.Advance(20 * time.Minute)
	col = begun()
	pass(now.Sub(clk.Now()))
	set := definitions.Compile(&definitions.Document{Trunks: []definitions.Trunk{{Name: "carrier-a", Label: "Carrier A"}, {Name: "carrier-b"}}})
	r.rebuild(func(o *Options) {
		o.Quality = quality.NewViews(quality.ViewOptions{
			Storage: db, Pending: col.Pending, Definitions: func() *definitions.Set { return set }, Limited: o.Searcher.(*search.Searcher).Limited,
			DefaultRange: func() time.Duration { return time.Hour }, Minutes: func() time.Duration { return 30 * 24 * time.Hour }, Clock: r.clk,
		})
	})
	text := func(at time.Time) string { return at.Format(time.RFC3339) }
	path := "/concurrency?from=" + text(begin) + "&to=" + text(begin.Add(2*time.Hour))

	for step, at := range map[string]time.Time{"1m": begin.Add(37 * time.Minute), "15m": begin.Add(30 * time.Minute), "30m": begin.Add(30 * time.Minute), "1h": begin.Add(30 * time.Minute)} {
		x := answer[Concurrency](r, asked{path: path + "&step=" + step, token: "all"})
		var most *ConcurrencyPoint
		for i := range x.Points {
			if p := &x.Points[i]; p.Max != nil && (most == nil || *p.Max > *most.Max) {
				most = p
			}
		}
		if x.Step != step || most == nil || *most.Max != 3 || !most.MaxAt.Equal(at) || most.MaxAtMost || *most.FindingMax < 1 {
			t.Errorf("by %s the most is %+v at %v", step, most, at)
		}
	}
	// Without a step it goes by minute up to six hours.
	x := answer[Concurrency](r, asked{path: path, token: "all"})
	if x.Step != "1m" || len(x.Points) != 120 || x.By != nil {
		t.Fatalf("%+v", x.QualityHead)
	}
	if p := x.Points[65]; p.ObservedSeconds != 0 || p.Max != nil || p.Mean != nil || p.MaxAt != nil || p.FindingMax != nil {
		t.Errorf("while it was stopped: %+v", p)
	}
	if p := x.Points[90]; p.ObservedSeconds != 60 || p.Max == nil || *p.Max != 0 || *p.Mean != 0 || p.MaxAt != nil {
		t.Errorf("without calls: %+v", p)
	}
	x = answer[Concurrency](r, asked{path: path + "&step=1h&weeks=1", token: "all"})
	if p := x.Points[0]; p.Base == nil || p.Base.Max == nil || *p.Base.Max != 4 || p.Base.ObservedSeconds != 60 || *p.Base.Mean != 4 {
		t.Errorf("the week before: %+v", p.Base)
	}
	if p := x.Points[1]; p.ObservedSeconds != 40*60 || p.Base == nil || p.Base.Max != nil {
		t.Errorf("%+v %+v", p, p.Base)
	}
	x = answer[Concurrency](r, asked{path: path + "&step=1h&by=trunk", token: "all"})
	if len(x.Groups) != 2 || *x.Groups[0].Label != "Carrier A" || *x.Points[0].Max != 3 || *x.Points[1].Max != 2 || x.Points[1].Group != 1 || !x.SumExceedsTotal {
		t.Errorf("by trunk: %+v %+v", x.Groups, x.Points)
	}
	x = answer[Concurrency](r, asked{path: path + "&step=1h&trunk=carrier-b", token: "all"})
	if *x.Points[0].Max != 2 {
		t.Errorf("one trunk: %+v", x.Points[0])
	}
	// Limited to edge-a it is exact.
	x = answer[Concurrency](r, asked{path: path + "&step=1h", token: "calls"})
	if p := x.Points[0]; *p.Max != 2 || p.MaxAtMost || *p.FindingMax != 0 {
		t.Errorf("limited to a node: %+v", p)
	}
	// Limited to two, those of each could have been at different moments.
	both, err := access.Nodes("edge-a", "edge-b")
	if err != nil {
		t.Fatal(err)
	}
	r.who["both"] = &access.Identity{Kind: access.KindToken, ID: "both", Permissions: []access.Permission{access.ViewCalls}, Scope: both}
	x = answer[Concurrency](r, asked{path: path + "&step=1h", token: "both"})
	if p := x.Points[0]; *p.Max != 4 || !p.MaxAtMost {
		t.Errorf("limited to two nodes: %+v", p)
	}
	x = answer[Concurrency](r, asked{path: path + "&step=1h&node=edge-b", token: "both"})
	if p := x.Points[0]; *p.Max != 2 || p.MaxAtMost {
		t.Errorf("one of two nodes: %+v", p)
	}
	for _, q := range []string{"by=destination", "by=", "destination=x", "trunk=a&trunk=b", "weeks=2", "step=5m", "cursor=x"} {
		code := errcode.APIRequestInvalid
		if q == "cursor=x" {
			code = errcode.SearchCursorInvalid
		}
		r.failed(r.do(asked{path: "/concurrency?" + q, token: "all"}), 400, code)
	}
	if rec := r.recorded(); len(rec) != 0 {
		t.Errorf("it leaves a record: %+v", rec)
	}
}

// Requirements: 006/FR-019, 006/FR-021, 006/FR-037
func TestConcurrencyEndpoint(t *testing.T) { testConcurrency(t, openSQLite) }
