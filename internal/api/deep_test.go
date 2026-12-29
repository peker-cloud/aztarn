// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// jobCalls is the storage of the deep searches: calls of one text each, the
// newest first.
type jobCalls struct {
	rows   []storage.CallRow
	blocks map[writeq.UUID]calldetail.Block
	hold   chan struct{} // when set, reading a block waits for it
}

func (s *jobCalls) Search(_ context.Context, q storage.SearchStep) (*storage.SearchResult, error) {
	r := &storage.SearchResult{}
	for _, c := range s.rows {
		if q.Before != nil {
			return r, nil // they fit in one step
		}
		if !c.FirstAt.Before(q.From) && c.FirstAt.Before(q.To) && q.Scope.Allows(c.Places()) {
			r.Rows = append(r.Rows, c)
		}
	}
	return r, nil
}

func (s *jobCalls) Days(context.Context) ([]storage.Day, error) { return nil, nil }
func (s *jobCalls) Release()                                    {}

func (s *jobCalls) Details(ctx context.Context, _ storage.Date, ids []writeq.UUID, fn func(*storage.DetailBlock) error) error {
	if s.hold != nil {
		select {
		case <-s.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	for _, id := range ids {
		if err := fn(&storage.DetailBlock{Call: id, Block: s.blocks[id]}); err != nil {
			return err
		}
	}
	return nil
}

func (s *jobCalls) add(t *testing.T, n byte, node, text string) {
	t.Helper()
	at := t0.Add(-time.Duration(n) * time.Minute)
	e, err := calldetail.NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.Detail(&callv1.CallDetail{Schema: callv1.Schema_SCHEMA_V1, Hops: []*callv1.Hop{{
		Key: &callv1.HopKey{Method: new("INVITE"), CseqMethod: "INVITE"},
		Observations: []*callv1.Observation{{
			NodeId: node, CorrectedNs: at.UnixNano(), Raw: []byte("INVITE sip:5550002@example.org SIP/2.0\r\nX-Campaign: " + text + "\r\n\r\n"),
		}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	id := writeq.UUID{15: n}
	if s.blocks == nil {
		s.blocks = map[writeq.UUID]calldetail.Block{}
	}
	s.blocks[id] = b
	s.rows = append(s.rows, storage.CallRow{UUID: id, Day: storage.DateOf(at), FirstAt: at, Nodes: []string{node}})
}

func (r *rig) runDeep() {
	ctx, cancel := context.WithCancel(r.t.Context())
	var done sync.WaitGroup
	done.Go(func() { r.deep.Run(ctx) })
	r.t.Cleanup(func() { cancel(); done.Wait() })
}

// got decodes an answer that has to be as documented.
func got[T any](r *rig, a asked, status int) (v T) {
	r.t.Helper()
	w := r.do(a)
	if w.Code != status {
		r.t.Fatalf("%s %s: %d %s", a.method, a.path, w.Code, w.Body)
	}
	d := json.NewDecoder(w.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		r.t.Fatal(err)
	}
	return v
}

const deepBody = `{"query":"node:edge-a OR node:edge-b","from":"2026-12-23T00:00:00Z","to":"2026-12-23T12:00:00Z","header":"X-Campaign","text":"7731"}`

func (r *rig) ended(token, id string) DeepSearch {
	r.t.Helper()
	for range 500 {
		if j := got[DeepSearch](r, asked{path: "/deep-searches/" + id, token: token}, 200); j.EndedAt != nil {
			return j
		}
		time.Sleep(10 * time.Millisecond) //aztarn:allow-sleep the worker has the real clock
	}
	r.t.Fatal("the deep search does not end")
	return DeepSearch{}
}

// Requirements: 004/FR-006, 004/FR-007, 004/FR-030
func TestDeepSearch(t *testing.T) {
	r := newRig(t)
	for n := range byte(6) {
		r.jobs.add(t, n+1, []string{"edge-a", "edge-b"}[n%2], []string{"7731", "7731", "other"}[n%3])
	}
	r.jobs.hold = make(chan struct{})
	r.runDeep()
	j := got[DeepSearch](r, asked{method: "POST", path: "/deep-searches", token: "all", body: deepBody}, 202)
	if j.State != "running" || j.Owner.ID != "all" || j.Slow || *j.Text != "7731" || j.Reason != nil || j.EndedAt != nil {
		t.Errorf("%+v", j)
	}
	// Until it finds something there is a page to ask again.
	path := "/deep-searches/" + j.ID + "/matches"
	p := got[DeepSearchMatches](r, asked{path: path, token: "all"}, 200)
	if len(p.Matches) != 0 || p.Next == nil {
		t.Errorf("%+v", p)
	}
	close(r.jobs.hold)
	if e := r.ended("all", j.ID); e.State != "finished" || e.Matches != 4 || e.Progress.Calls != 6 || e.Progress.Covered != 1 || e.ExpiresAt == nil {
		t.Errorf("%+v", e)
	}
	p = got[DeepSearchMatches](r, asked{path: path + "?limit=3&cursor=" + *p.Next, token: "all"}, 200)
	if len(p.Matches) != 3 || p.Next == nil {
		t.Fatalf("%+v", p)
	}
	if m := p.Matches[0]; m.Seq != 1 || m.Node != "edge-a" || m.Message != "INVITE" || m.Context[m.Offset:m.Offset+4] != "7731" || !m.CapturedAt.Equal(t0.Add(-time.Minute)) || m.ContextEncoding != "utf8" {
		t.Errorf("%+v", m)
	}
	if p = got[DeepSearchMatches](r, asked{path: path + "?cursor=" + *p.Next, token: "all"}, 200); len(p.Matches) != 1 || p.Next != nil || p.State != "finished" {
		t.Errorf("%+v", p)
	}
	// A record for the job and one for the first page.
	var actions []accesslog.Action
	for _, x := range r.records {
		actions = append(actions, x.Action)
	}
	if !slices.Equal(actions, []accesslog.Action{accesslog.DeepSearchCreate, accesslog.DeepSearchMatches}) {
		t.Fatalf("%v", actions)
	}
	if o := r.records[0].Object; o.Job != j.ID || o.Text != "7731" || o.Header != "X-Campaign" || o.From == nil || *o.Query == "" || r.records[1].Object.Job != j.ID {
		t.Errorf("%+v", o)
	}
	// What the owner may see now decides, not what it could see then.
	r.who["all"] = &access.Identity{Kind: access.KindToken, ID: "all", Permissions: access.Permissions, Scope: limitedTo(t, "edge-b")}
	if p := got[DeepSearchMatches](r, asked{path: path, token: "all"}, 200); len(p.Matches) != 2 {
		t.Errorf("%d matches of edge-b", len(p.Matches))
	}
}

// Requirements: 004/FR-024, 004/FR-008
func TestDeepSearchOwners(t *testing.T) {
	r := newRig(t)
	deepOnly := []access.Permission{access.ViewCalls, access.ViewRaw, access.DeepSearch}
	r.who["a"] = &access.Identity{Kind: access.KindToken, ID: "a", Permissions: deepOnly, Scope: access.Everything()}
	r.who["b"] = &access.Identity{Kind: access.KindToken, ID: "b", Permissions: deepOnly, Scope: access.Everything()}
	r.who["settings"] = &access.Identity{Kind: access.KindToken, ID: "settings", Permissions: []access.Permission{access.ViewCalls, access.ManageSettings}, Scope: access.Everything()}
	first := got[DeepSearch](r, asked{method: "POST", path: "/deep-searches", token: "a", body: deepBody}, 202)
	second := got[DeepSearch](r, asked{method: "POST", path: "/deep-searches", token: "a", body: deepBody}, 202)
	if first.State != "running" || second.State != "queued" || second.Position == nil || *second.Position != 1 {
		t.Errorf("%s, %s at %v", first.State, second.State, second.Position)
	}
	for token, n := range map[string]int{"a": 2, "b": 0, "all": 2} {
		if l := got[DeepSearches](r, asked{path: "/deep-searches", token: token}, 200); len(l.DeepSearches) != n || n > 0 && l.DeepSearches[0].ID != second.ID {
			t.Errorf("%s sees %d", token, len(l.DeepSearches))
		}
	}
	r.failed(r.do(asked{path: "/deep-searches", token: "settings"}), 403, errcode.APIPermissionMissing)
	for _, p := range []asked{{path: "/deep-searches/" + first.ID}, {path: "/deep-searches/" + first.ID + "/matches"}, {method: "POST", path: "/deep-searches/" + first.ID + "/cancel"}} {
		p.token = "b"
		r.failed(r.do(p), 404, errcode.APINotFound)
	}
	cancel := asked{method: "POST", path: "/deep-searches/" + first.ID + "/cancel", token: "a"}
	for range 2 { // the second time changes nothing
		if j := got[DeepSearch](r, cancel, 200); j.State != "cancelled" || *j.Reason != "request" {
			t.Errorf("%+v", j)
		}
	}
	if j := got[DeepSearch](r, asked{path: "/deep-searches/" + second.ID, token: "a"}, 200); j.State != "running" {
		t.Errorf("the next one is %s", j.State)
	}
	// Somebody who manages cancels that of another.
	if j := got[DeepSearch](r, asked{method: "POST", path: "/deep-searches/" + second.ID + "/cancel", token: "all"}, 200); j.State != "cancelled" {
		t.Errorf("%+v", j)
	}
}

// Requirements: 004/FR-006, 004/FR-013, 004/FR-036
func TestDeepSearchRefused(t *testing.T) {
	r := newRig(t)
	post := func(body string) asked {
		return asked{method: "POST", path: "/deep-searches", token: "all", body: body}
	}
	e := r.failed(r.do(post(`{"text":"ab[z-a]","regex":true}`)), 400, errcode.DeepSearchExpression)
	if e.Details == nil || e.Details.Position != 3 || e.Details.Length != 3 {
		t.Errorf("%+v", e.Details)
	}
	r.failed(r.do(post(`{"query":"to:5550002"}`)), 400, errcode.APIRequestInvalid)
	r.failed(r.do(post(`{"text":"a","colour":"red"}`)), 400, errcode.APIRequestInvalid)
	r.failed(r.do(post(`{"text":"a","last":"30d"}`)), 400, errcode.SearchRangeTooLong)
	r.failed(r.do(asked{path: "/calls?q=header:X-Campaign", token: "all"}), 503, errcode.APIStorageNotAvailable)
	r.failed(r.do(asked{path: "/live/calls?q=header:X-Campaign", token: "all"}), 400, errcode.QueryFieldNotHere)
	if n := len(r.records); n == 0 || r.records[0].Result != accesslog.Refused || r.records[0].Code != errcode.DeepSearchExpression.ID() {
		t.Errorf("%+v", r.records)
	}
	// A header: condition is enough.
	j := got[DeepSearch](r, post(`{"query":"header:\"X-Campaign=7731\""}`), 202)
	if j.Text != nil {
		t.Errorf("%+v", j)
	}
	r.deepCfg.MaxQueued = 0
	r.failed(r.do(post(`{"text":"a"}`)), 429, errcode.DeepSearchQueueFull)
	r.deepCfg.Enabled = false
	r.failed(r.do(post(`{"text":"a"}`)), 409, errcode.DeepSearchDisabled)
	r.deepCfg.Enabled, r.deepCfg.MaxQueued = true, 20
	// Without its record, or without its token, there is no search.
	r.unwriten = errcode.New(errcode.AccessLogUnwritable, "full")
	r.failed(r.do(post(`{"text":"a"}`)), 503, errcode.AccessLogUnwritable)
	r.unwriten = nil
	if n := len(r.deep.List(r.who["all"])); n != 1 {
		t.Errorf("%d deep searches", n)
	}
	r.over = true
	r.failed(r.do(post(`{"text":"a"}`)), 401, errcode.APIUnauthenticated)
	for _, j := range r.deep.List(r.who["all"]) {
		if !j.State.Final() {
			t.Errorf("%s of a token that ended", j.State)
		}
	}
}

// Requirements: 004/FR-013
func TestDeepSearchWithoutDatabase(t *testing.T) {
	r := newRig(t)
	o := r.s.o
	o.Deep = nil
	s, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	r.s = s
	r.failed(r.do(asked{path: "/deep-searches", token: "all"}), http.StatusServiceUnavailable, errcode.APIStorageNotAvailable)
}
