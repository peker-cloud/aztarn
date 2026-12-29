// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// legsRig has calls that start a second one after the other, each on the node
// of its number.
type legsRig struct {
	*rig
	db   backend
	base time.Time
	ids  storage.Sequence
}

func (r *legsRig) ref(n byte) correlation.Ref {
	return correlation.Ref{ID: correlation.ID(uid(n)), Day: int32(storage.DateOf(r.base)), Start: r.base.Add(time.Duration(n) * time.Second).UnixNano(), CallID: fmt.Sprintf("%d@example.com", n)}
}

// record makes a call with a message every 1500 ms.
func (r *legsRig) record(n byte, messages int) *writeq.CallRecord {
	r.t.Helper()
	at := r.base.Add(time.Duration(n) * time.Second)
	node := fmt.Sprintf("edge-%d", n)
	id := uid(n)
	d := &callv1.CallDetail{Schema: callv1.Schema_SCHEMA_V1, CallUuid: id[:], Correlation: []*callv1.CorrelationOutcome{
		{Method: "header", Result: callv1.CorrelationResult_CORRELATION_RESULT_NONE},
		{Method: "similarity", Result: callv1.CorrelationResult_CORRELATION_RESULT_NOT_EVALUATED, Reason: "disabled"},
	}}
	for i := range messages {
		d.Hops = append(d.Hops, hop(node, at.Add(time.Duration(i)*1500*time.Millisecond), "INVITE", 0, inviteRaw))
	}
	enc, err := calldetail.NewEncoder()
	if err != nil {
		r.t.Fatal(err)
	}
	b, err := enc.Detail(d)
	if err != nil {
		r.t.Fatal(err)
	}
	return &writeq.CallRecord{
		UUID: id, Day: storage.DateOf(r.base), CallID: r.ref(n).CallID, CloseReason: "bye", FirstAt: at, LastAt: at.Add(time.Minute), Nodes: []string{node}, Hops: messages,
		Caller: new("5550001"), Callee: new("5550002"), Outcome: new("answered"), Detail: b.Data, DetailDictID: b.DictID,
	}
}

func (r *legsRig) link(a, b byte, state correlation.State, by string) {
	r.t.Helper()
	l := correlation.Link{A: r.ref(a), B: r.ref(b), State: state, Evidence: []correlation.Evidence{{Method: correlation.ByHeader, Name: "X-CID", Value: fmt.Sprintf("value-%d-%d", a, b), Messages: []uint32{1, 1}}}}
	var rows []storage.Link
	for i, x := range [][2]byte{{a, b}, {b, a}} {
		rows = append(rows, storage.Link{
			ID: r.ids.Next(r.base), Call: storage.CallRef{UUID: uid(x[0]), Day: storage.DateOf(r.base)}, Other: storage.CallRef{UUID: uid(x[1]), Day: storage.DateOf(r.base)}, First: i == 0,
			Method: "header", Kind: "deterministic", State: string(state), Evidence: l.EvidenceJSON(), FoundAt: r.base, At: r.base, ByID: by, ByName: by, Note: by,
		})
	}
	if _, err := r.db.(storage.LinkWriter).AddLinks(r.t.Context(), rows); err != nil {
		r.t.Fatal(err)
	}
}

func newLegs(t *testing.T, calls byte, messages int) *legsRig {
	t.Helper()
	r := &legsRig{rig: newRig(t), base: t0.Add(-time.Hour)}
	day := storage.DateOf(r.base)
	r.db, _ = openSQLite(t, day.Add(-1), day)
	var recs []writeq.Record
	for n := byte(1); n <= calls; n++ {
		recs = append(recs, r.record(n, messages))
	}
	if err := r.db.Write(t.Context(), recs); err != nil {
		t.Fatal(err)
	}
	q := writeq.New(r.db, writeq.Options{MaxBytes: 1 << 20, Batch: 10, Clock: clock.Real(), Metrics: metrics.New()})
	r.rebuild(func(o *Options) {
		o.Opener = &search.Opener{Index: live.NewIndex(1), Queue: q, Storage: r.db, Clock: clock.Real()}
		o.Groups = &search.Groups{Index: o.Opener.Index, Queue: q, Storage: r.db.(search.LegStore)}
	})
	return r
}

func (r *legsRig) at(n byte, rest string) string {
	return "/calls/" + uid(n).String() + "/group" + rest
}

func legNumbers(ids []string) (out []byte) {
	for _, s := range ids {
		id, _ := writeq.ParseUUID(s)
		out = append(out, id[0])
	}
	return out
}

// Requirements: 007/FR-004, 007/FR-016, 007/FR-027
func TestGroup(t *testing.T) {
	r := newLegs(t, 5, 2)
	if g := answer[CallGroup](r.rig, asked{path: r.at(5, ""), token: "all"}); g.Group != nil || len(g.Methods) != 2 || g.Methods[0].Result != "none" || g.Methods[0].Reason != nil || *g.Methods[1].Reason != "disabled" {
		t.Errorf("without links: %+v", g)
	}
	r.link(1, 2, correlation.Automatic, "")
	r.link(2, 3, correlation.Automatic, "")
	r.link(2, 4, correlation.Rejected, "ana")
	r.link(3, 9, correlation.Automatic, "") // it is not stored any more
	for n := byte(1); n <= 3; n++ {
		g := answer[CallGroup](r.rig, asked{path: r.at(n, ""), token: "all"})
		var legs []string
		for _, l := range g.Group.Legs {
			legs = append(legs, l.CallUUID)
			if l.Open != (l.CallUUID == uid(n).String()) || l.Open != (l.Kind == nil) || l.State != "stored" || *l.Caller != "5550001" || l.Confidence != nil {
				t.Errorf("from %d: %+v", n, l)
			}
		}
		if *g.Group.ID != uid(1).String() || !slices.Equal(legNumbers(legs), []byte{1, 2, 3}) || g.Group.LegsExpired != 1 || g.Group.LegsHidden != 0 || g.Group.More {
			t.Errorf("from %d: %+v", n, g.Group)
		}
		if g.Methods[0].Result != "linked" { // it closed before the link was found
			t.Errorf("from %d: %+v", n, g.Methods)
		}
		if l := g.Group.Links; len(l) != 2 || !slices.Equal(legNumbers(l[0].Legs), []byte{1, 2}) || l[0].Method != "header" || l[0].Kind != "deterministic" || l[0].Review != nil || *l[0].Evidence[0].Value != "value-1-2" || l[0].Evidence[0].Equal != nil {
			t.Errorf("from %d: %+v", n, l)
		}
	}
	g := answer[CallGroup](r.rig, asked{path: r.at(4, "?rejected=true"), token: "all"})
	if g.Group == nil || g.Group.ID != nil || len(g.Group.Legs) != 0 || len(g.Group.Links) != 1 || g.Group.Links[0].State != "rejected" || g.Group.Links[0].Review.By != "ana" {
		t.Errorf("a rejected link: %+v", g.Group)
	}
	if g := answer[CallGroup](r.rig, asked{path: r.at(4, ""), token: "all"}); g.Group != nil {
		t.Errorf("a rejected link joins: %+v", g.Group)
	}
	r.failed(r.do(asked{path: r.at(1, "?rejected=x"), token: "all"}), 400, errcode.APIRequestInvalid)
}

// Of a leg out of reach there is a number and nothing else, also when it is
// the first one.
//
// Requirements: 007/FR-027
func TestGroupScope(t *testing.T) {
	r := newLegs(t, 3, 2)
	r.link(1, 2, correlation.Automatic, "")
	r.link(2, 3, correlation.Automatic, "")
	s, err := access.Nodes("edge-2", "edge-3")
	if err != nil {
		t.Fatal(err)
	}
	r.who["some"] = &access.Identity{Kind: access.KindToken, ID: "some", Permissions: []access.Permission{access.ViewCalls}, Scope: s}
	for _, path := range []string{r.at(2, ""), r.at(3, "?rejected=true"), r.at(2, "/flow")} {
		w := r.do(asked{path: path, token: "some"})
		if body := w.Body.String(); w.Code != 200 || strings.Contains(body, uid(1).String()) || strings.Contains(body, "edge-1") || strings.Contains(body, "value-1-2") || strings.Contains(body, "1@example.com") {
			t.Errorf("%s: %d %s", path, w.Code, body)
		}
	}
	g := answer[CallGroup](r.rig, asked{path: r.at(2, ""), token: "some"}).Group
	if *g.ID != uid(2).String() || g.LegsHidden != 1 || len(g.Legs) != 2 || len(g.Links) != 1 {
		t.Errorf("%+v", g)
	}
	r.failed(r.do(asked{path: r.at(1, ""), token: "some"}), 404, errcode.APINotFound)
	hidden := r.failed(r.do(asked{path: r.at(2, "/flow?legs="+uid(1).String()), token: "some"}), 404, errcode.APINotFound)
	other := r.failed(r.do(asked{path: r.at(2, "/flow?legs="+uid(77).String()), token: "some"}), 404, errcode.APINotFound)
	if hidden.Message != other.Message || hidden.Details != nil {
		t.Errorf("a leg out of reach is told apart: %+v", hidden)
	}
}

// Requirements: 007/FR-024
func TestGroupFlow(t *testing.T) {
	r := newLegs(t, 4, 5)
	r.link(1, 2, correlation.Automatic, "")
	r.link(2, 3, correlation.Automatic, "")
	all := answer[GroupFlow](r.rig, asked{path: r.at(2, "/flow"), token: "all"})
	if !slices.Equal(legNumbers(all.Legs), []byte{1, 2, 3}) || all.Total != 15 || len(all.Messages) != 15 || all.Next != nil || all.OrderBetweenLegs != "corrected_time" || all.LargestCorrectionUS != 0 || len(all.WithoutDetail) != 0 {
		t.Fatalf("%+v", all)
	}
	if !slices.IsSortedFunc(all.Messages, func(a, b FlowMessage) int { return a.At.Compare(b.At) }) || all.Messages[0].Leg != uid(1).String() || all.Messages[0].Observations[0].Raw != nil {
		t.Errorf("%+v", all.Messages)
	}
	// Pages neither repeat nor lose a message.
	var paged []FlowMessage
	path := r.at(2, "/flow?limit=4")
	for next := ""; ; {
		p := answer[GroupFlow](r.rig, asked{path: path + next, token: "all"})
		paged = append(paged, p.Messages...)
		if p.Next == nil {
			break
		}
		next = "&cursor=" + *p.Next
	}
	a, _ := json.Marshal(all.Messages)
	b, _ := json.Marshal(paged)
	if string(a) != string(b) {
		t.Errorf("the pages:\n%s\nwant\n%s", b, a)
	}
	two := answer[GroupFlow](r.rig, asked{path: r.at(1, "/flow?legs="+uid(3).String()+"&legs="+uid(1).String()), token: "all"})
	if !slices.Equal(legNumbers(two.Legs), []byte{1, 3}) || two.Total != 10 {
		t.Errorf("chosen legs: %+v", two)
	}
	if one := answer[GroupFlow](r.rig, asked{path: r.at(4, "/flow"), token: "all"}); !slices.Equal(legNumbers(one.Legs), []byte{4}) || one.Total != 5 {
		t.Errorf("a call without links: %+v", one)
	}
	for _, query := range []string{"?cursor=x", "?cursor=1.2", "?cursor=1.2.3.4", "?cursor=-1.0.0"} {
		r.failed(r.do(asked{path: r.at(1, "/flow"+query), token: "all"}), 400, errcode.SearchCursorInvalid)
	}
	r.failed(r.do(asked{path: r.at(1, "/flow?limit=201"), token: "all"}), 400, errcode.APIRequestInvalid)
	if rec := r.recorded(); len(rec) != 4 || slices.ContainsFunc(rec, func(x accesslog.Record) bool { return x.Action != accesslog.CallOpen }) {
		t.Errorf("records without captured text: %+v", rec)
	}
}

// Requirements: 007/FR-024
func TestGroupFlowOfManyLegs(t *testing.T) {
	r := newLegs(t, 18, 1)
	for n := byte(2); n <= 18; n++ {
		r.link(n-1, n, correlation.Automatic, "")
	}
	query := "/flow?"
	for n := byte(1); n <= 17; n++ {
		query += "legs=" + uid(n).String() + "&"
	}
	r.failed(r.do(asked{path: r.at(1, strings.TrimSuffix(query, "&")), token: "all"}), 400, errcode.TooManyLegs)
	// Without a choice: this one and those linked to it.
	if f := answer[GroupFlow](r.rig, asked{path: r.at(5, "/flow"), token: "all"}); !slices.Equal(legNumbers(f.Legs), []byte{4, 5, 6}) {
		t.Errorf("%v", legNumbers(f.Legs))
	}
	if g := answer[CallGroup](r.rig, asked{path: r.at(5, ""), token: "all"}).Group; len(g.Legs) != 18 {
		t.Errorf("%d legs", len(g.Legs))
	}
}

// The rows of a page say how many legs their calls have, with one read of
// links for all of them.
//
// Requirements: 007/FR-025, 007/FR-027
func TestLegsInTheRows(t *testing.T) {
	r := newLegs(t, 9, 1)
	r.link(1, 2, correlation.Automatic, "")
	r.link(2, 3, correlation.Automatic, "")
	r.link(4, 5, correlation.Rejected, "ana")
	links := &countedLinks{LegStore: r.db.(search.LegStore)}
	r.rebuild(func(o *Options) {
		o.Groups.Storage = links
		o.Searcher = search.New(search.Options{Storage: r.db, Key: search.Key{1}, Config: func() config.Search { return config.Defaults().Search }, Clock: r.clk, Metrics: r.reg, Legs: o.Groups.Legs})
	})
	some := &access.Identity{Kind: access.KindToken, ID: "some", Permissions: []access.Permission{access.ViewCalls}, Scope: limitedTo(t, "edge-1", "edge-2")}
	r.who["some"] = some
	page := func(token, q string) string {
		t.Helper()
		links.reads = 0
		var out []string
		for _, c := range answer[Calls](r.rig, asked{path: "/calls?last=3h&q=" + url.QueryEscape(q), token: token}).Calls {
			id, _ := writeq.ParseUUID(c.CallUUID)
			text := fmt.Sprint(id[0])
			if c.Legs != nil {
				text += fmt.Sprintf(":%d", *c.Legs)
			}
			if c.LegsMore {
				text += "+"
			}
			out = append(out, text)
		}
		return strings.Join(out, " ")
	}
	if got := page("all", ""); got != "9 8 7 6 5 4 3:3 2:3 1:3" || links.reads > 4 {
		t.Errorf("%s, %d reads", got, links.reads)
	}
	if got := page("some", ""); got != "2:2 1:2" {
		t.Errorf("two nodes: %s", got)
	}
	group := func(n byte) string { return "group:" + uid(n).String() }
	for _, c := range []struct{ token, q, want string }{
		{"all", group(1), "3:3 2:3 1:3"},
		{"all", group(3) + " -node:edge-2", "3:3 1:3"},
		{"all", group(6), "6"},
		{"all", group(4), "4"},
		{"all", group(8) + " OR " + group(2), "8 3:3 2:3 1:3"},
		{"all", "group:00000000-0000-4000-8000-000000000001", ""},
		{"some", group(2), "2:2 1:2"},
		{"some", group(3), ""}, // out of reach: nothing, although others of its legs are not
	} {
		if got := page(c.token, c.q); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.token, c.q, got, c.want)
		}
	}
	if e := r.failed(r.do(asked{path: "/calls?q=group:none", token: "all"}), 400, errcode.QueryInvalid); !strings.Contains(e.Message, "every call of the range") {
		t.Errorf("%+v", e)
	}
	if d := answer[CallDetail](r.rig, asked{path: "/calls/" + uid(1).String() + "?raw=false", token: "all"}); d.Call.Legs == nil || *d.Call.Legs != 3 {
		t.Errorf("an open call: %+v", d.Call.Legs)
	}
}

type countedLinks struct {
	search.LegStore
	reads int
}

func (c *countedLinks) Links(ctx context.Context, calls []storage.CallRef, timeout time.Duration) (map[writeq.UUID][]storage.Link, error) {
	c.reads++
	return c.LegStore.Links(ctx, calls, timeout)
}
