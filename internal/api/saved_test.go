// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Requirements: 004/FR-009, 004/FR-010, 004/FR-025
func TestSavedSearches(t *testing.T) {
	r := newRig(t)
	const all = "/saved-searches"
	if l := got[SavedSearches](r, asked{path: all, token: "all"}, 200); l.SavedSearches == nil || len(l.SavedSearches) != 0 {
		t.Errorf("%+v", l)
	}
	x := got[SavedSearch](r, asked{method: http.MethodPost, path: all, token: "all", body: `{"name":"busy","query":"code:486","last":"24h"}`}, 201)
	if x.ID == "" || x.Version != 1 || x.Shared || x.Error != nil || *x.Range.Last != "24h" || x.Range.From != nil || x.Owner != (SavedSearchOwner{"token", "all", "everything"}) {
		t.Errorf("%+v", x)
	}
	one := all + "/" + x.ID
	for _, a := range []asked{
		{path: one},
		{method: http.MethodDelete, path: one},
		{method: http.MethodPut, path: one, body: `{"name":"mine","query":"","last":"1h","version":1}`},
	} {
		a.token = "other"
		r.failed(r.do(a), 404, errcode.APINotFound)
	}
	x = got[SavedSearch](r, asked{method: http.MethodPut, path: one, token: "all", body: `{"name":"busy","query":"code:486","last":"24h","shared":true,"version":1}`}, 200)
	if x.Version != 2 || !x.Shared {
		t.Errorf("%+v", x)
	}
	if l := got[SavedSearches](r, asked{path: all, token: "calls"}, 200); len(l.SavedSearches) != 1 || l.SavedSearches[0].ID != x.ID {
		t.Errorf("%+v", l)
	}
	got[SavedSearch](r, asked{path: one, token: "other"}, 200)
	r.clk.Advance(time.Second)
	r.failed(r.do(asked{method: http.MethodPut, path: one, token: "all", body: `{"name":"late","query":"","last":"1h","version":1}`}), 409, errcode.SavedSearchChanged)
	r.failed(r.do(asked{method: http.MethodPut, path: one, token: "other", body: `{"name":"x","query":"","last":"1h","version":2}`}), 403, errcode.APIRequestInvalid)
	r.failed(r.do(asked{method: http.MethodDelete, path: one, token: "other"}), 403, errcode.APIRequestInvalid)
	if e := r.failed(r.do(asked{method: http.MethodPost, path: all, token: "all", body: `{"name":"x","query":"code:200 colour:red","last":"1h"}`}), 400, errcode.QueryUnknownField); e.Details == nil || e.Details.Position != 9 {
		t.Errorf("%+v", e.Details)
	}
	r.savedMost = 1
	r.failed(r.do(asked{method: http.MethodPost, path: all, token: "all", body: `{"name":"x","query":"","last":"1h"}`}), 409, errcode.SavedSearchLimit)
	// One that is over the limits of now is shown with the reason.
	r.savedRange = time.Hour
	if y := got[SavedSearch](r, asked{path: one, token: "all"}, 200); y.Error == nil || y.Error.Code != errcode.SearchRangeTooLong.ID() || y.Error.Message == "" || y.Query != "code:486" {
		t.Errorf("%+v", y)
	}
	if y := got[SavedSearch](r, asked{method: http.MethodDelete, path: one, token: "all"}, 200); y.ID != x.ID {
		t.Errorf("%+v", y)
	}
	r.failed(r.do(asked{path: one, token: "all"}), 404, errcode.APINotFound)
}

// Requirements: 004/FR-009, 004/FR-018, 004/FR-030
func TestRunSavedSearch(t *testing.T) {
	r, _ := newEndpoints(t, openSQLite)
	save := func(body string) string {
		t.Helper()
		return got[SavedSearch](r, asked{method: http.MethodPost, path: "/saved-searches", token: "all", body: body}, 201).ID
	}
	run := func(token, params string) Calls {
		t.Helper()
		return got[Calls](r, asked{path: "/calls?saved=" + params, token: token}, 200)
	}
	id := save(`{"name":"last hour","query":"to:5550002","last":"1h","shared":true}`)
	private := save(`{"name":"private","query":"","last":"1h"}`)
	r.failed(r.do(asked{path: "/calls?saved=" + private, token: "calls"}), 404, errcode.APINotFound)
	r.recorded()
	// Everybody gets the calls that they may see: "calls" is limited to edge-a.
	if p := run("all", id); len(p.Calls) != 2 || p.Range.Default || !p.Range.To.Equal(t0) || !p.Range.From.Equal(t0.Add(-time.Hour)) {
		t.Errorf("%+v", p)
	}
	if p := run("calls", id); len(p.Calls) != 1 || p.Calls[0].CallUUID != uid(1).String() {
		t.Errorf("%+v", p.Calls)
	}
	rec := r.recorded()
	if len(rec) != 2 || rec[0].Action != accesslog.Search || rec[0].Object.Saved != id || *rec[0].Object.Query != "to:5550002" || !rec[0].Object.To.Equal(t0) || rec[1].Who.ID != "calls" {
		t.Errorf("%+v", rec)
	}
	// The next pages keep the range of the first one; a new run does not.
	first := run("all", id+"&limit=1")
	r.clk.Advance(5 * time.Minute)
	if first.Next == nil {
		t.Fatal("one page")
	}
	if p := run("all", id+"&limit=1&cursor="+*first.Next); len(p.Calls) != 1 || !p.Range.To.Equal(t0) || p.Calls[0].CallUUID != uid(2).String() {
		t.Errorf("%+v", p)
	}
	if p := run("all", id); !p.Range.To.Equal(t0.Add(5 * time.Minute)) {
		t.Errorf("%+v", p.Range)
	}
	got[SavedSearch](r, asked{method: http.MethodPut, path: "/saved-searches/" + id, token: "all", body: `{"name":"last hour","query":"code:200","last":"1h","shared":true,"version":1}`}, 200)
	r.failed(r.do(asked{path: "/calls?saved=" + id + "&limit=1&cursor=" + *first.Next, token: "all"}), 400, errcode.SearchCursorInvalid)
	r.clk.Advance(time.Minute)
	// A fixed range stays.
	fixed := save(`{"name":"yesterday","query":"","from":"2026-12-22","to":"2026-12-23"}`)
	if p := run("all", fixed); len(p.Calls) != 1 || p.Calls[0].CallUUID != uid(3).String() {
		t.Errorf("%+v", p.Calls)
	}
	r.recorded()
	for _, p := range []string{"&q=code:200", "&last=1h", "&from=2026-12-22", "&to=2026-12-23", "&tz=UTC"} {
		r.failed(r.do(asked{path: "/calls?saved=" + id + p, token: "all"}), 400, errcode.APIRequestInvalid)
	}
	r.recorded()
	r.failed(r.do(asked{path: "/calls?saved=unknown", token: "all"}), 404, errcode.APINotFound)
	if rec := r.recorded(); len(rec) != 1 || rec[0].Result != accesslog.Refused || rec[0].Object.Saved != "unknown" {
		t.Errorf("%+v", rec)
	}
	r.failed(r.do(asked{path: "/transactions?saved=" + id, token: "all"}), 400, errcode.APIRequestInvalid)
}
