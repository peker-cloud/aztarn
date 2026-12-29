// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/conf"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// store writes both rows of a link.
func (r *legsRig) store(ctx context.Context, l *correlation.Link) error {
	var rows []storage.Link
	for i, x := range [2][2]correlation.Ref{{l.A, l.B}, {l.B, l.A}} {
		k := storage.Link{
			ID: r.ids.Next(r.clk.Now()), Call: storage.CallRef{UUID: writeq.UUID(x[0].ID), Day: storage.Date(x[0].Day)}, Other: storage.CallRef{UUID: writeq.UUID(x[1].ID), Day: storage.Date(x[1].Day)}, First: i == 0,
			Method: string(l.Method()), Kind: l.Method().Kind(), Confidence: l.Confidence, State: string(l.State), Evidence: l.EvidenceJSON(), FoundAt: l.FoundAt, At: r.clk.Now(),
		}
		if v := l.Review; v != nil {
			k.ByID, k.ByName, k.Note, k.At = v.ByID, v.ByName, v.Note, v.At
		}
		rows = append(rows, k)
	}
	_, err := r.db.(storage.LinkWriter).AddLinks(ctx, rows)
	return err
}

// similar stores a probable link that was found some minutes after the calls.
func (r *legsRig) similar(a, b byte, confidence, minute int) {
	r.t.Helper()
	l := correlation.Link{
		A: r.ref(a), B: r.ref(b), Confidence: confidence, State: correlation.Automatic, FoundAt: r.base.Add(time.Duration(minute) * time.Minute),
		Evidence: []correlation.Evidence{{Method: correlation.BySimilarity, Score: confidence}},
	}
	if err := r.store(r.t.Context(), &l); err != nil {
		r.t.Fatal(err)
	}
}

func newReviews(t *testing.T, calls byte) (*legsRig, *auditDouble) {
	r, log := newLegs(t, calls, 2), &auditDouble{}
	r.rebuild(func(o *Options) {
		o.Search = func() config.Search {
			return config.Search{DefaultRange: conf.Duration(24 * time.Hour), MaxRange: conf.Duration(60 * 24 * time.Hour)}
		}
		o.Admin = admin.New(admin.Deps{Audit: log, Clock: r.clk, Log: o.Log})
		o.Collector = &collectorDouble{review: func(ctx context.Context, l correlation.Link) error { return r.store(ctx, &l) }}
	})
	for id, nodes := range map[string][]string{"first": {"edge-1", "edge-2"}, "one": {"edge-1"}} {
		s, err := access.Nodes(nodes...)
		if err != nil {
			t.Fatal(err)
		}
		r.who[id] = &access.Identity{Kind: access.KindToken, ID: id, Name: id, Permissions: []access.Permission{access.ViewCalls, access.ManageCorrelation}, Scope: s}
	}
	return r, log
}

func reviewOf(a, b byte, token, body string) asked {
	out := asked{method: http.MethodPut, path: "/calls/" + uid(a).String() + "/links/" + uid(b).String() + "/review", token: token, body: body}
	if body == "" {
		out.method = http.MethodDelete
	}
	return out
}

// Requirements: 007/FR-006, 007/FR-027
func TestReview(t *testing.T) {
	r, log := newReviews(t, 4)
	r.similar(1, 2, 82, 1)
	r.link(2, 3, correlation.Withdrawn, "")
	legs := func(n byte) int {
		g := answer[CallGroup](r.rig, asked{path: r.at(n, ""), token: "all"}).Group
		if g == nil {
			return 1
		}
		return len(g.Legs)
	}
	const confirm, reject = `{"state":"confirmed"}`, `{"state":"rejected","note":" two customers \n"}`
	l := answer[Link](r.rig, reviewOf(1, 2, "all", confirm))
	if l.State != "confirmed" || l.Review == nil || l.Review.By != "everything" || l.Review.Note != nil || *l.Confidence != 82 || l.Method != "similarity" || legs(1) != 2 {
		t.Errorf("%+v", l)
	}
	// The last person counts, from any of the two sides.
	l = answer[Link](r.rig, reviewOf(2, 1, "first", reject))
	if l.State != "rejected" || l.Review.By != "first" || *l.Review.Note != "two customers" || l.Legs[0] != uid(1).String() || legs(1) != 1 || legs(2) != 1 {
		t.Errorf("%+v", l)
	}
	if g := answer[CallGroup](r.rig, asked{path: r.at(1, "?rejected=true"), token: "all"}).Group; g == nil || len(g.Links) != 1 || g.Links[0].Review.By != "first" {
		t.Errorf("%+v", g)
	}
	if l = answer[Link](r.rig, reviewOf(1, 2, "all", "")); l.State != "automatic" || l.Review != nil || legs(1) != 2 {
		t.Errorf("%+v", l)
	}
	done := len(log.records)
	if l = answer[Link](r.rig, reviewOf(1, 2, "all", "")); l.State != "automatic" || len(log.records) != done || done != 3 {
		t.Errorf("nothing to undo: %+v, %d records", l, len(log.records))
	}
	if x := log.records[1]; x.Action != admin.ActionLinkReview || x.Target != uid(1).String()+" "+uid(2).String() || x.Actor.User != "first" || x.Result != admin.ResultOK ||
		!slices.Equal(x.Changes, []string{"state: confirmed -> rejected", "note: two customers"}) {
		t.Errorf("%+v", x)
	}

	for name, x := range map[string]struct {
		asked
		status int
		code   errcode.Code
	}{
		"withdrawn":        {reviewOf(2, 3, "all", confirm), 404, errcode.NotLinked},
		"without a link":   {reviewOf(1, 4, "all", confirm), 404, errcode.NotLinked},
		"unknown":          {reviewOf(1, 77, "all", confirm), 404, errcode.NotLinked},
		"itself":           {reviewOf(1, 1, "all", confirm), 404, errcode.NotLinked},
		"other out":        {reviewOf(1, 2, "one", confirm), 404, errcode.NotLinked},
		"call out":         {reviewOf(2, 1, "one", confirm), 404, errcode.APINotFound},
		"undo out":         {reviewOf(1, 2, "one", ""), 404, errcode.NotLinked},
		"permission":       {reviewOf(1, 2, "calls", confirm), 403, errcode.APIPermissionMissing},
		"no state":         {reviewOf(1, 2, "all", `{}`), 400, errcode.APIRequestInvalid},
		"automatic":        {reviewOf(1, 2, "all", `{"state":"automatic"}`), 400, errcode.APIRequestInvalid},
		"by the collector": {reviewOf(1, 2, "all", `{"state":"withdrawn"}`), 400, errcode.APIRequestInvalid},
		"long note":        {reviewOf(1, 2, "all", `{"state":"rejected","note":"`+strings.Repeat("x", storage.MaxNote+1)+`"}`), 400, errcode.APIRequestInvalid},
	} {
		t.Run(name, func(*testing.T) { r.failed(r.do(x.asked), x.status, x.code) })
	}
	r.failed(r.do(asked{method: http.MethodPut, path: "/calls/" + uid(1).String() + "/links/x/review", token: "all", body: confirm}), 404, errcode.NotLinked)
	if len(log.records) != done || legs(1) != 2 {
		t.Errorf("%d records", len(log.records))
	}

	// One that is not stored yet.
	r.similar(3, 9, 80, 2)
	r.s.o.Opener.Queue.Push(r.record(9, 1))
	r.failed(r.do(reviewOf(3, 9, "all", confirm)), 409, errcode.LinkInProgress)
	r.failed(r.do(reviewOf(9, 3, "all", confirm)), 409, errcode.LinkInProgress)

	// The audit is first: without it nothing changes, and a storage that
	// refuses leaves a second record.
	r.rebuild(func(o *Options) { o.Collector = &collectorDouble{} })
	r.failed(r.do(reviewOf(1, 2, "all", reject)), 503, errcode.APIStorageNotAvailable)
	if n := len(log.records); n != done+2 || log.records[n-1].Result != admin.ResultRefused || log.records[n-1].Code != errcode.APIStorageNotAvailable.ID() {
		t.Errorf("%+v", log.records)
	}
	r.rebuild(func(o *Options) {
		o.Collector = &collectorDouble{review: func(context.Context, correlation.Link) error { t.Error("without its record"); return nil }}
	})
	log.fail = errcode.Wrap(errcode.CollectorAuditUnwritable, errors.New("full"))
	r.failed(r.do(reviewOf(1, 2, "all", reject)), 503, errcode.CollectorAuditUnwritable)
	r.rebuild(func(o *Options) { o.Groups = nil })
	r.failed(r.do(reviewOf(1, 2, "all", reject)), 503, errcode.APIStorageNotAvailable)
	r.failed(r.do(asked{path: "/correlation/links", token: "all"}), 503, errcode.APIStorageNotAvailable)
}

// Requirements: 007/FR-022, 007/FR-027
func TestLinks(t *testing.T) {
	r, _ := newReviews(t, 8)
	r.link(1, 3, correlation.Automatic, "") // certain: nobody has to look at it
	r.link(2, 3, correlation.Withdrawn, "")
	r.similar(1, 2, 82, 1)
	r.similar(3, 4, 76, 2)
	r.similar(5, 6, 91, 3)
	r.similar(7, 8, 77, 4)
	r.similar(6, 9, 99, 5) // the other one is not stored any more
	answer[Link](r.rig, reviewOf(5, 6, "all", `{"state":"rejected"}`))
	answer[Link](r.rig, reviewOf(7, 8, "all", `{"state":"confirmed"}`))
	r.recorded()

	list := func(token, params string) (out string) {
		t.Helper()
		got := answer[Links](r.rig, asked{path: "/correlation/links?" + params, token: token})
		for _, x := range got.Links {
			if len(x.Legs) != 2 || x.Legs[0].CallUUID != x.Link.Legs[0] || x.Legs[1].CallUUID != x.Link.Legs[1] || x.Legs[0].State != "stored" || x.Legs[0].Open || *x.Legs[0].Caller != "5550001" {
				t.Errorf("%+v", x)
			}
			n := legNumbers(x.Link.Legs)
			out += string([]byte{'0' + n[0], '-', '0' + n[1], ' '})
		}
		if got.Next != nil {
			out += "more"
		}
		return strings.TrimSpace(out)
	}
	for _, c := range []struct{ token, params, want string }{
		{"all", "", "3-4 1-2"},
		{"all", "state=pending&confidence_below=80", "3-4"},
		{"all", "state=confirmed", "7-8"},
		{"all", "state=rejected&method=similarity", "5-6"},
		{"all", "state=withdrawn", "2-3"},
		{"all", "state=all", "7-8 5-6 3-4 1-2 2-3"},
		{"all", "method=media_fingerprint", ""},
		{"all", "limit=1", "3-4 more"},
		{"first", "state=all", "1-2"},
		{"first", "limit=1", "1-2"},
		{"one", "state=all", ""},
	} {
		if got := list(c.token, c.params); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.token, c.params, got, c.want)
		}
	}
	rec := r.recorded()
	if x := rec[1]; x.Action != accesslog.Search || x.Object.State != "pending" || x.Object.Method != "any" || *x.Calls != 2 || x.Object.From == nil {
		t.Errorf("%+v %+v", x, x.Object)
	}

	var pages []string
	path := "/correlation/links?state=all&limit=2"
	for next := ""; ; {
		got := answer[Links](r.rig, asked{path: path + next, token: "all"})
		for _, x := range got.Links {
			pages = append(pages, x.Link.Legs[0][:2])
		}
		if got.Next == nil {
			break
		}
		next = "&cursor=" + *got.Next
	}
	if !slices.Equal(pages, []string{"07", "05", "03", "01", "02"}) {
		t.Errorf("in pages: %v", pages)
	}
	if n := len(r.recorded()); n != 1 {
		t.Errorf("%d records of one list", n)
	}

	for path, code := range map[string]errcode.Code{
		"state=automatic": errcode.APIRequestInvalid, "method=x": errcode.APIRequestInvalid, "confidence_below=0": errcode.APIRequestInvalid, "confidence_below=101": errcode.APIRequestInvalid,
		"limit=0": errcode.APIRequestInvalid, "cursor=x": errcode.SearchCursorInvalid, "last=x": errcode.SearchRangeInvalid, "last=9000d": errcode.SearchRangeTooLong,
	} {
		r.failed(r.do(asked{path: "/correlation/links?" + path, token: "all"}), 400, code)
	}
	r.unwriten = errcode.New(errcode.AccessLogUnwritable)
	r.failed(r.do(asked{path: "/correlation/links", token: "all"}), 503, errcode.AccessLogUnwritable)
}

// Requirements: 007/FR-022, 012/FR-009
func FuzzLinksCursor(f *testing.F) {
	for _, s := range []string{
		`{"f":"2026-03-04T12:00:00Z","t":"2026-03-04T13:00:00Z","a":"1772625600000000 01020304-0506-7708-890a-0b0c0d0e0f10"}`,
		`{"f":"2026-03-04T12:00:00Z","t":"2026-03-04T13:00:00Z","a":"1 x"}`,
	} {
		f.Add(base64.RawURLEncoding.EncodeToString([]byte(s)))
	}
	f.Fuzz(func(t *testing.T, s string) {
		x, after, err := openLinks(s)
		if err != nil {
			if !errcode.Is(err, errcode.SearchCursorInvalid) || after != nil {
				t.Errorf("%v", err)
			}
			return
		}
		if after.FoundAt.Before(x.From) || !after.FoundAt.Before(x.To) {
			t.Errorf("%q begins at %s, out of %+v", s, after.FoundAt, x)
		}
	})
}

// A proposal comes from the links that were reviewed, and changes nothing.
//
// Requirements: 007/FR-007, 007/FR-022
func TestRecalibration(t *testing.T) {
	r, _ := newReviews(t, 4)
	ask := asked{method: http.MethodPost, path: "/correlation/recalibration", token: "all"}
	for _, who := range []string{"one", "first"} {
		if a := r.do(asked{method: ask.method, path: ask.path, token: who}); a.Code != http.StatusForbidden {
			t.Errorf("%s: %d", who, a.Code)
		}
	}
	r.failed(r.do(ask), http.StatusConflict, errcode.FewReviewedLinks)

	var seq storage.Sequence
	for i := range 160 {
		l := correlation.Link{Confidence: 80, State: correlation.Confirmed, FoundAt: r.base.Add(time.Duration(i) * time.Second), Review: &correlation.Review{ByID: "first", ByName: "first", At: r.base}}
		numbers, end := 0.0, 1.0
		if i%2 == 1 {
			l.State, numbers, end = correlation.Rejected, 1, 0.5
		}
		for _, x := range []*correlation.Ref{&l.A, &l.B} {
			*x = correlation.Ref{ID: correlation.ID(seq.Next(r.base)), Day: int32(storage.DateOf(r.base))}
		}
		l.Evidence = []correlation.Evidence{{Method: correlation.BySimilarity, Score: 80, Signals: []correlation.Signal{
			{Name: "numbers", Value: &numbers}, {Name: "start", Value: &end}, {Name: "ringing", Value: new(0.9)}, {Name: "answer", Value: new(0.9)}, {Name: "end", Value: &end}, {Name: "ports"}, {Name: "silences"},
		}}}
		if err := r.store(t.Context(), &l); err != nil {
			t.Fatal(err)
		}
	}
	version := r.defs.Current().Document().Version
	got := answer[Recalibration](r.rig, ask)
	if got.Reviewed != (ReviewedLinks{80, 80}) || got.Measured.Confirmed == 0 || got.Measured.Rejected == 0 || got.Current.Threshold != 75 || got.Current.Weights["numbers"] != 25 || got.Proposed.Weights["numbers"] >= 25 {
		t.Errorf("%+v", got)
	}
	if got.Proposed.Precision == nil || *got.Proposed.Precision != 100 || got.Proposed.Found == nil || *got.Proposed.Found != 100 || got.Current.Precision == nil || *got.Current.Precision >= 100 {
		t.Errorf("%+v", got)
	}
	if v := r.defs.Current().Document().Version; v != version {
		t.Errorf("the definitions changed: %d", v)
	}
}
