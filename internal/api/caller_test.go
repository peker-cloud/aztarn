// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/netip"
	"reflect"
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/query"
)

// What a page gets and what the API answers are the same: data, records and
// refusals.
//
// Requirements: 005/FR-022
func TestCallerIsTheAPI(t *testing.T) {
	r, _ := newEndpoints(t, openSQLite)
	registry := nodes.New()
	for _, n := range []string{"edge-a", "edge-b"} {
		registry.Update(n, nodes.KindAgent, nodes.AuthCertificate, func(s *nodes.Status) { s.Connection = nodes.Connected })
	}
	r.rebuild(func(o *Options) { o.Nodes = registry })
	r.s.perIdentity, r.s.perAddress = unlimited(), unlimited()
	view := access.Rule{Permission: access.ViewCalls}
	all := []accesslog.Action{accesslog.Search, accesslog.CallReadRaw, accesslog.CallOpen, accesslog.LiveSearch}
	id := uid(1).String()
	for token, who := range r.who {
		c, err := r.s.Caller(t.Context(), Request{ID: "x", From: netip.MustParseAddr("192.0.2.1"), Who: who, Rule: view, Place: "/page", Records: all})
		if err != nil {
			t.Fatalf("%s: %v", token, err)
		}
		for name, x := range map[string]struct {
			path string
			run  func() (any, error)
		}{
			"search":        {"/calls?last=1h&limit=2", func() (any, error) { return c.Search(SearchRequest{Range: query.RangeText{Last: "1h"}, Limit: 2}) }},
			"refused query": {"/calls?q=from:%28", func() (any, error) { return c.Search(SearchRequest{Query: "from:(", Limit: 50}) }},
			"call": {"/calls/" + id, func() (any, error) {
				o, err := c.OpenCall(id, true)
				if err != nil {
					return nil, err
				}
				m := slices.Collect(o.Messages)
				if len(m) != o.Count {
					t.Errorf("%d messages, %d said", len(m), o.Count)
				}
				return CallDetail{CallHead: o.CallHead, Messages: m}, nil
			}},
			"unknown call": {"/calls/" + uid(99).String(), func() (any, error) { return c.OpenCall(uid(99).String(), true) }},
			"not an id":    {"/calls/x", func() (any, error) { return c.OpenCall("x", true) }},
			"live":         {"/live/calls", func() (any, error) { return c.LiveCalls("") }},
			"nodes":        {"/nodes", func() (any, error) { return c.Nodes(), nil }},
			"saved":        {"/saved-searches", func() (any, error) { return c.SavedSearches(), nil }},
		} {
			r.recorded()
			w := r.do(asked{path: x.path, token: token})
			byAPI := r.recorded()
			r.s.opens = accesslog.Once{} // in the same hour it leaves no other
			v, err := x.run()
			byPage := r.recorded()
			if err != nil {
				status, body, _ := describe(err, "")
				var got Error
				if e := json.Unmarshal(w.Body.Bytes(), &got); e != nil || w.Code != status || got.Error.Code != body.Error.Code || got.Error.Message != body.Error.Message {
					t.Errorf("%s, %s: %d %s, want %d %v", token, name, status, body.Error.Message, w.Code, got)
				}
			} else {
				b, _ := json.Marshal(v)
				if !reflect.DeepEqual(plain(t, b), plain(t, w.Body.Bytes())) {
					t.Errorf("%s, %s:\n%s\n%s", token, name, b, w.Body)
				}
			}
			for _, l := range [][]accesslog.Record{byAPI, byPage} {
				for i := range l {
					l[i].ID, l[i].From = "", ""
				}
			}
			a, _ := json.Marshal(byAPI)
			b, _ := json.Marshal(byPage)
			if string(a) != string(b) {
				t.Errorf("%s, %s: records\n%s\n%s", token, name, a, b)
			}
		}
	}
	who := r.who["all"]
	for name, x := range map[string]Request{
		"no rule": {Who: who}, "nobody": {Rule: view}, "limited": {Who: &access.Identity{Permissions: access.Permissions, Scope: limitedTo(t, "edge-a")}, Rule: access.Rule{Permission: access.ManageNodes, Whole: true}},
	} {
		if c, err := r.s.Caller(t.Context(), x); err == nil || c != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A page that does not declare a record cannot do what needs it.
	c, err := r.s.Caller(t.Context(), Request{Who: who, Rule: view, Place: "/page"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Search(SearchRequest{Limit: 1}); err == nil {
		t.Error("a search without its record")
	}
	if _, err := c.OpenCall(id, true); err == nil {
		t.Error("raw SIP without its record")
	}
	r.s.opens = accesslog.Once{}
	if _, err := c.OpenCall(id, false); err == nil {
		t.Error("a call without its record")
	}
	if c, err = r.s.Caller(t.Context(), Request{Who: who, Rule: view, Place: "/page", Records: all}); err != nil {
		t.Fatal(err)
	}
	r.recorded()
	for range 3 {
		if o, err := c.OpenCall(id, false); err != nil || *o.RawWithheld != "request" {
			t.Error(err)
		}
	}
	if rec := r.recorded(); len(rec) != 1 || rec[0].Action != accesslog.CallOpen || rec[0].Object.Call != id {
		t.Errorf("%+v", rec)
	}
}

// plain reads JSON without what each answer measures anew.
func plain(t *testing.T, b []byte) (v map[string]any) {
	t.Helper()
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	delete(v, "took_ms")
	delete(v, "next") // a cursor is encrypted with a random number
	return v
}
