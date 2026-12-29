// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/analysis/lab"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// withLoss is a call of 20 s that loses 5 % of the media of the caller
// between two nodes.
func withLoss(t *testing.T, n byte, at time.Time, analyzed bool) (*writeq.CallRecord, *callv1.CallDetail) {
	lab.Start = at.UnixNano()
	l := lab.New(t)
	l.Nodes = []string{"edge-a", "edge-b"}
	for _, n := range l.Nodes {
		l.Clock(n, 0)
	}
	l.Answered("0")
	a, b := lab.At(lab.A, 10000), lab.At(lab.B, 20000)
	for i, lost := range []uint64{0, 50} {
		f := l.Stream(l.Nodes[i], a, b, lab.Caller, 1000+int64(20*i), 21000+int64(20*i), lost)
		l.Print(f, 1)
		f.Series = &callv1.StreamSeries{StartNs: lab.MS(1000), StepMs: 10_000, Packets: []uint32{500, 450}, Bytes: []uint32{80_000, 72_000}, Lost: []int32{0, int32(lost)}, JitterUs: []int32{1500, -1}}
		if i == 0 {
			f.Series.Gap = []uint32{1}
		}
	}
	l.Bye(21100)
	r, d := l.Rec, l.Detail
	r.UUID, r.Day, r.Nodes, r.CloseReason, r.Hops = uid(n), storage.DateOf(at), l.Nodes, "bye", len(d.Hops)
	d.CallUuid = r.UUID[:]
	for i, h := range d.Hops {
		h.Seq = uint32(i + 1)
	}
	if analyzed {
		set := lab.Defaults()
		analysis.Analyze(r, d, set, analysis.Options{Rules: rules.All}).Fill(r, d, set.Ref())
	}
	return r, d
}

// lists reports the lists that were null: who reads them expects a list.
func lists(t *testing.T, v reflect.Value, at string) {
	t.Helper()
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			lists(t, v.Elem(), at)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				lists(t, v.Field(i), at+"."+v.Type().Field(i).Name)
			}
		}
	case reflect.Slice:
		if v.IsNil() {
			t.Errorf("%s is null", at)
		}
		for i := range v.Len() {
			lists(t, v.Index(i), at)
		}
	}
}

func testAnalysis(t *testing.T, open opener) {
	r, db := newEndpoints(t, open)
	enc, err := calldetail.NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	var recs []writeq.Record
	for i, c := range []struct {
		n        byte
		at       time.Time
		analyzed bool
	}{{31, t0.Add(-time.Minute), true}, {32, t0.Add(-2 * time.Minute), false}, {33, t0.Add(-3 * time.Minute), true}} {
		rec, d := withLoss(t, c.n, c.at, c.analyzed)
		b, err := enc.Detail(d)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Detail, rec.DetailDictID = b.Data, b.DictID; i == 2 {
			rec.Detail = b.Data[:10] // cannot be read
		}
		recs = append(recs, rec)
		if i == 0 {
			h := hop("edge-b", c.at.Add(-time.Second), "", 100, "SIP/2.0 100 Trying\r\n\r\n")
			late, err := enc.Late(&callv1.LateAddition{Schema: callv1.Schema_SCHEMA_V1, Uuid: []byte("0123456789abcdeg"), CallUuid: rec.UUID[:], Hops: []*callv1.Hop{h}})
			if err != nil {
				t.Fatal(err)
			}
			recs = append(recs, &writeq.LateAddition{UUID: uid(40), CallUUID: rec.UUID, Day: rec.Day, Detail: late.Data, DetailDictID: late.DictID})
		}
	}
	if err := db.Write(t.Context(), recs); err != nil {
		t.Fatal(err)
	}
	path := func(n byte) string { return "/calls/" + uid(n).String() + "/analysis" }

	x := answer[Analysis](r, asked{path: path(31), token: "all"})
	if !x.Analyzed || !x.Stored || *x.Profile != "conservative" || *x.Version != 0 || x.State != "stored" || x.LateMessages != 1 || len(x.Outcomes) != len(definitions.Rules) || len(x.Findings) != 1 {
		t.Fatalf("%+v", x)
	}
	lists(t, reflect.ValueOf(x), "analysis")
	f := x.Findings[0]
	if f.Rule != "media.loss" || f.Severity != "info" || *f.Threshold.Origin != "default" || f.Threshold.Value != 3 || *f.Direction != "from_caller" || !slices.Contains(f.Evidence, "stream:edge-b:1") {
		t.Errorf("%+v", f)
	}
	if len(x.Streams) != 2 || x.Streams[1].Node != "edge-b" || x.Streams[1].Answered.Lost != 50 || *x.Streams[1].MOS.Delay != "assumed" || x.Streams[0].Thresholds[0] != (Threshold{"loss", "media.loss", 3, "%", "default", true, "info"}) {
		t.Errorf("%+v", x.Streams)
	}
	if len(x.Segments) != 1 || *x.Segments[0].After != "edge-a" || *x.Segments[0].Before != "edge-b" || *x.Segments[0].BeforeFlow != 1 {
		t.Errorf("%+v", x.Segments)
	}
	if s := x.Series; len(s) != 2 || s[1].Lost[1] != 50 || *s[0].JitterMS[0] != 1.5 || s[0].JitterMS[1] != nil || !slices.Equal(s[0].Gaps, []uint32{1}) || !s[0].StartAt.Equal(t0.Add(-59*time.Second)) {
		t.Errorf("%+v", s)
	}
	if rec := r.recorded(); len(rec) != 1 || slices.ContainsFunc(rec, func(x accesslog.Record) bool { return x.Action != accesslog.CallOpen }) {
		t.Errorf("records without captured text: %+v", rec)
	}
	c := answer[CallDetail](r, asked{path: "/calls/" + uid(31).String() + "?raw=false", token: "all"}).Call
	if *c.AnalysisRef != "conservative@0" || !slices.Equal(*c.Findings, []string{"media.loss"}) || *c.FindingSeverity != "info" || c.MOS == nil || !*c.MOSEstimated || *c.CountNode != "edge-a" {
		t.Errorf("%+v", c)
	}

	// Evaluated now, with nothing stored.
	y := answer[Analysis](r, asked{path: path(31) + "?profile=strict", token: "all"})
	if !y.Analyzed || y.Stored || *y.Profile != "strict" || len(y.Outcomes) != len(definitions.Rules) || y.Findings[0].Threshold.Value != 1 || y.Findings[0].Severity != "warning" || y.Streams[0].Thresholds[0].Value != 1 {
		t.Errorf("%+v", y)
	}
	if again := answer[Analysis](r, asked{path: path(31), token: "all"}); !reflect.DeepEqual(again, x) {
		t.Errorf("another evaluation changed what is stored: %+v", again)
	}

	x = answer[Analysis](r, asked{path: path(32), token: "all"})
	if x.Analyzed || x.Stored || x.Profile != nil || len(x.Outcomes)+len(x.Findings) != 0 || len(x.Streams) != 2 {
		t.Errorf("not analyzed: %+v", x)
	}
	if y = answer[Analysis](r, asked{path: path(32) + "?profile=conservative", token: "all"}); !y.Analyzed || y.Stored || len(y.Findings) != 1 {
		t.Errorf("not analyzed, evaluated now: %+v", y)
	}
	x = answer[Analysis](r, asked{path: path(33), token: "all"})
	if !x.Analyzed || !x.Stored || x.DetailState == "found" || len(x.Findings) != 1 || len(x.Outcomes)+len(x.Streams)+len(x.Series) != 0 {
		t.Errorf("without its detail: %+v", x)
	}
	lists(t, reflect.ValueOf(x), "without its detail")
	r.failed(r.do(asked{path: path(33) + "?profile=strict", token: "all"}), 409, errcode.NoDetailToEvaluate)
	r.failed(r.do(asked{path: path(31) + "?profile=nothing", token: "all"}), 404, errcode.DefinitionNotFound)
	r.failed(r.do(asked{path: path(2), token: "calls"}), 404, errcode.APINotFound)

	for range evaluations {
		r.s.evaluating <- struct{}{}
	}
	if w := r.do(asked{path: path(31) + "?profile=strict", token: "all"}); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), errcode.SearchBusy.ID()) {
		t.Errorf("a third one at the same time: %d %s", w.Code, w.Body)
	}
	answer[Analysis](r, asked{path: path(31), token: "all"}) // reading does not wait
}

// Requirements: 006/FR-014, 006/FR-024, 006/FR-025, 006/FR-037
func TestAnalysisEndpoint(t *testing.T) { testAnalysis(t, openSQLite) }

// The number of a message in the evidence is its position in the call, which
// one that arrives late moves.
//
// Requirements: 006/FR-011
func TestEvidenceOfMessages(t *testing.T) {
	d := &callv1.CallDetail{Hops: []*callv1.Hop{hop("a", t0, "INVITE", 0, "x"), hop("a", t0.Add(2*time.Second), "", 200, "x")}}
	d.Hops[1].Seq = 2
	late := []*callv1.LateAddition{{Hops: []*callv1.Hop{hop("a", t0.Add(time.Second), "", 100, "x")}}}
	f := finding(&writeq.Finding{Evidence: []string{"message:1", "message:2", "message:9", "stream:a:2"}}, positions(d, late))
	if !slices.Equal(f.Evidence, []string{"message:1", "message:3", "message:9", "stream:a:2"}) {
		t.Error(f.Evidence)
	}
}
