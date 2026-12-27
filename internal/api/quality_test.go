// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func testQuality(t *testing.T, open opener) {
	r, db := newEndpoints(t, open)
	set := definitions.Compile(&definitions.Document{Trunks: []definitions.Trunk{{Name: "carrier-a", Label: "Carrier A"}, {Name: "carrier-b"}}})
	col := quality.NewCollector(quality.Options{Push: func(x writeq.Record) {
		if err := db.Write(t.Context(), []writeq.Record{x}); err != nil {
			t.Error(err)
		}
	}, Limit: 100, Clock: r.clk, Metrics: r.reg})
	r.rebuild(func(o *Options) {
		o.Quality = quality.NewViews(quality.ViewOptions{
			Storage: db, Pending: col.Pending, Definitions: func() *definitions.Set { return set }, Limited: o.Searcher.(*search.Searcher).Limited,
			DefaultRange: func() time.Duration { return time.Hour }, Minutes: func() time.Duration { return 30 * 24 * time.Hour }, Clock: r.clk,
		})
	})
	at := t0.Add(-40 * time.Minute)
	for i := range 40 {
		c := &writeq.CallRecord{
			UUID: uid(byte(100 + i)), Day: storage.DateOf(at), CallID: "q", FirstAt: at, LastAt: at.Add(time.Minute), Nodes: []string{"edge-a"}, CountNode: new("edge-a"), CloseReason: "bye",
			Trunk: new("carrier-a"), TrunkOut: new("carrier-b"), Outcome: new("answered"), FinalStatus: new(200), SetupMS: new(int64(2000)), DurationMS: new(int64(30_000)), AnswerAt: &at,
		}
		if i%4 == 0 {
			c.CountNode, c.TrunkOut, c.Outcome, c.FinalStatus, c.DurationMS, c.AnswerAt = new("edge-b"), nil, new("503"), new(503), nil, nil
			c.Findings = []writeq.Finding{{Rule: "sip.setup-time", Severity: writeq.SeverityWarning}}
		}
		col.Call(c)
	}
	col.FlushAll(r.clk.Now())

	q := answer[Quality](r, asked{path: "/quality?last=2h&by=trunk&metric=ner&metric=asr&weeks=1", token: "all"})
	if q.Step != "30m" || *q.By != "trunk" || q.CountedBy != "every_trunk" || !q.SumExceedsTotal || q.Partial || q.Next != nil || q.Weeks != 1 {
		t.Fatalf("%+v", q.QualityHead)
	}
	if len(q.Groups) != 2 || *q.Groups[0].Trunk != "carrier-a" || *q.Groups[0].Label != "Carrier A" || q.Groups[1].Label != nil || q.Groups[0].Node != nil {
		t.Fatalf("%+v", q.Groups)
	}
	find := func(q Quality, group int) *QualityCell {
		for i := range q.Cells {
			if c := &q.Cells[i]; c.Group == group && c.Calls > 0 {
				return c
			}
		}
		t.Fatalf("no cell with calls: %+v", q.Cells)
		return nil
	}
	c := find(q, 0)
	if ner := c.Values["ner"]; c.Calls != 40 || *ner.Value != 75 || ner.Of != 40 || ner.Few || *ner.Threshold != (QualityThreshold{"critical", 80, "default"}) || ner.Base == nil || ner.Base.Value != nil || ner.Base.Weeks != 0 {
		t.Errorf("%+v %+v %+v", ner, ner.Threshold, ner.Base)
	}
	if asr := c.Values["asr"]; len(c.Values) != 2 || *asr.Value != 75 || asr.Threshold != nil {
		t.Errorf("%+v", c)
	}
	if c := find(q, 1); c.Calls != 30 || *c.Values["ner"].Value != 100 {
		t.Errorf("%+v", c)
	}
	// Limited to edge-a.
	q = answer[Quality](r, asked{path: "/quality?last=2h", token: "calls"})
	if c := find(q, 0); q.By != nil || len(q.Groups) != 1 || c.Calls != 30 || len(c.Values) != len(definitions.ViewMetrics) || q.CountedBy != "first_node" {
		t.Errorf("%+v", q)
	}
	q = answer[Quality](r, asked{path: "/quality?last=2h&by=node", token: "calls"})
	if len(q.Groups) != 1 || *q.Groups[0].Node != "edge-a" {
		t.Errorf("%+v", q.Groups)
	}
	if q = answer[Quality](r, asked{path: "/quality?last=2h&by=destination&destination=x", token: "all"}); len(q.Groups) != 0 {
		t.Errorf("%+v", q.Groups)
	}

	b := answer[QualityBreakdown](r, asked{path: "/quality/breakdown?last=2h&trunk=carrier-a", token: "all"})
	if b.Calls != 40 || len(b.Codes) != 1 || *b.Codes[0].Code != 503 || b.Codes[0].Class != "5xx" || b.Codes[0].Calls != 10 {
		t.Errorf("%+v", b)
	}
	if len(b.Findings) != 1 || b.Findings[0] != (QualityFinding{"sip.setup-time", "warning", false, 10}) {
		t.Errorf("%+v", b.Findings)
	}
	if s := b.SetupTime.Successful; len(s) != 1 || s[0].Calls != 30 || s[0].FromMS > 2000 || s[0].ToMS < 2000 || len(b.SetupTime.Failed) != 1 {
		t.Errorf("%+v", b.SetupTime)
	}
	if b = answer[QualityBreakdown](r, asked{path: "/quality/breakdown?last=2h", token: "calls"}); b.Calls != 30 || len(b.Codes) != 0 {
		t.Errorf("limited to edge-a: %+v", b)
	}
	for path, code := range map[string]errcode.Code{
		"/quality?by=trunk&destination=x": errcode.APIRequestInvalid, "/quality?by=": errcode.APIRequestInvalid, "/quality?by=code": errcode.APIRequestInvalid, "/quality?metric=x": errcode.APIRequestInvalid,
		"/quality?metric=ner&metric=ner": errcode.APIRequestInvalid, "/quality?step=5m": errcode.APIRequestInvalid, "/quality?last=60d&step=1m": errcode.APIRequestInvalid, "/quality?weeks=9": errcode.APIRequestInvalid,
		"/quality?cursor=x": errcode.SearchCursorInvalid, "/quality?cursor=e30": errcode.SearchCursorInvalid, "/quality?last=9000d": errcode.SearchRangeTooLong, "/quality?last=x": errcode.SearchRangeInvalid,
		"/quality/breakdown?trunk=a&trunk=b": errcode.APIRequestInvalid, "/quality/breakdown?trunk=a&destination=b": errcode.APIRequestInvalid,
	} {
		r.failed(r.do(asked{path: path, token: "all"}), 400, code)
	}
	if rec := r.recorded(); len(rec) != 0 {
		t.Errorf("statistics leave a record: %+v", rec)
	}
}

// Requirements: 006/FR-006, 006/FR-019, 006/FR-021, 006/FR-037
func TestQualityEndpoints(t *testing.T) { testQuality(t, openSQLite) }

// Requirements: 006/FR-037
func TestQualityPages(t *testing.T) {
	r, db := newEndpoints(t, openSQLite)
	doc := &definitions.Document{}
	for i := range 150 {
		doc.Trunks = append(doc.Trunks, definitions.Trunk{Name: fmt.Sprintf("t%03d", i)})
	}
	set := definitions.Compile(doc)
	r.rebuild(func(o *Options) {
		o.Quality = quality.NewViews(quality.ViewOptions{
			Storage: db, Pending: func(bool, time.Time, time.Time, func(time.Time, quality.Key, *quality.Values)) {}, Definitions: func() *definitions.Set { return set },
			Limited: o.Searcher.(*search.Searcher).Limited, DefaultRange: func() time.Duration { return time.Hour }, Minutes: func() time.Duration { return time.Hour }, Clock: r.clk,
		})
	})
	q := answer[Quality](r, asked{path: "/quality?by=trunk&metric=ner", token: "all"})
	if len(q.Groups) != 100 || q.Next == nil || !q.Range.Default {
		t.Fatalf("%+v", q.QualityHead)
	}
	next := answer[Quality](r, asked{path: "/quality?by=trunk&metric=ner&cursor=" + *q.Next, token: "all"})
	if len(next.Groups) != 50 || *next.Groups[0].Trunk != "t100" || next.Next != nil || next.Range.From != q.Range.From || next.Range.To != q.Range.To {
		t.Errorf("%+v", next.QualityHead)
	}
	r.rebuild(func(o *Options) { o.Quality = nil })
	for _, path := range []string{"/quality", "/quality/breakdown"} {
		r.failed(r.do(asked{path: path, token: "all"}), 503, errcode.APIStorageNotAvailable)
	}
}

// Requirements: 006/FR-037, 012/FR-009
func FuzzQualityCursor(f *testing.F) {
	f.Add(base64.RawURLEncoding.EncodeToString([]byte(`{"f":"2026-03-04T12:00:00Z","t":"2026-03-04T13:00:00Z","a":"x"}`)))
	f.Add(base64.RawURLEncoding.EncodeToString([]byte(`{"t":"2026-03-04T13:00:00Z","a":"x"}`)))
	f.Fuzz(func(t *testing.T, s string) {
		r := quality.Request{Identity: &access.Identity{}}
		if err := OpenGroups(s, &r); err != nil {
			if !errcode.Is(err, errcode.SearchCursorInvalid) || r.After != "" {
				t.Errorf("%v", err)
			}
			return
		}
		if _, err := r.Range.Parse(t0, time.Hour); err != nil && !errcode.Is(err, errcode.SearchRangeInvalid) {
			t.Errorf("%q gives the range %+v: %v", s, r.Range, err)
		}
	})
}
