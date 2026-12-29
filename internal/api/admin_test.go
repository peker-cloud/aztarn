// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

type auditDouble struct {
	records []admin.Record
	fail    error
}

func (a *auditDouble) Write(r admin.Record) error {
	if a.fail == nil {
		a.records = append(a.records, r)
	}
	return a.fail
}

type collectorDouble struct {
	asked, room int
	pairs       []string
	review      func(context.Context, correlation.Link) error
}

func (c *collectorDouble) StatusView() statusview.Status {
	return statusview.Status{V: 1, Version: "test", HEP: []statusview.HEPSource{}, Events: []observe.Event{}, Alerts: statusview.AlertsStatus{Rules: map[string]int{}, Destinations: []statusview.DestinationStatus{}}, Storage: c.StorageView(), Correlation: c.CorrelationStatus()}
}

func (c *collectorDouble) StorageView() *statusview.StorageStatus {
	return &statusview.StorageStatus{Backend: "sqlite", State: "ready"}
}

func (c *collectorDouble) RecentEvents(n int) []observe.Event {
	c.asked = n
	if n == 1 {
		return nil
	}
	return []observe.Event{{Type: observe.EventClockOffset, Subject: "edge-a", At: t0}}
}

func (c *collectorDouble) Notices() statusview.Notices { return statusview.Notices{} }

func (c *collectorDouble) SetupView() statusview.Setup { return statusview.Setup{} }

func (c *collectorDouble) CorrelationStatus() statusview.CorrelationStatus {
	return statusview.CorrelationStatus{Enabled: true, Legs: 3, Links: map[string]uint64{"header": 2}, SetAside: 1, Sources: []statusview.PlatformStatus{}}
}

func (c *collectorDouble) PairsRoom() int { return c.room }

func (c *collectorDouble) SendPairs(source string, pairs [][2]string) {
	for _, p := range pairs {
		c.pairs = append(c.pairs, source+": "+p[0]+" "+p[1])
	}
}

func (c *collectorDouble) ReviewLink(ctx context.Context, l correlation.Link) error {
	if c.review == nil {
		return storage.ErrUnavailable
	}
	return c.review(ctx, l)
}

func (c *collectorDouble) ValuesSetAside() []correlation.Value {
	return []correlation.Value{{Name: "X-CID", Text: "constant", Trunk: "carrier-a", Reason: correlation.Returned, Since: t0}}
}

func openState(t *testing.T) state.State {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// Requirements: 004/FR-010, 004/FR-035
func TestNodeEndpoints(t *testing.T) {
	r := newRig(t)
	st, a := openState(t), &auditDouble{}
	store, err := state.OpenNodes(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Enroll("edge-b", state.Cert{}, t0); err != nil {
		t.Fatal(err)
	}
	reg := nodes.New()
	reg.Update("edge-b", nodes.KindAgent, nodes.AuthCertificate, func(s *nodes.Status) { s.Connection = nodes.Disconnected })
	reg.Update("edge-a", nodes.KindAgent, nodes.AuthCertificate, func(s *nodes.Status) {
		s.Connection, s.LastDataAt, s.ProtocolVersion = nodes.Connected, t0, 1
		s.Clock = &nodes.Clock{OffsetNS: 5, Source: "measured", Confidence: 1}
	})
	ended := ""
	server := admin.New(admin.Deps{
		Tokens: state.NewTokens(st, r.clk.Now), Store: store, Nodes: reg, Disconnect: func(n string) { ended = n }, Pin: func() (p [32]byte) { return p },
		TokenDefaults: func() (time.Duration, string) { return 24 * time.Hour, "collector.example.com:9060" }, Audit: a, Clock: r.clk, Log: r.s.o.Log,
	})
	r.rebuild(func(o *Options) { o.Nodes, o.Admin = reg, server })
	r.who["all"].Name = "deploy"

	if n := answer[Nodes](r, asked{path: "/nodes", token: "all"}).Nodes; len(n) != 2 || n[0].ID != "edge-a" || n[0].Clock.OffsetNS != 5 || n[1].LastDataAt != nil || n[1].ProtocolVersion != nil {
		t.Errorf("%+v", n)
	}
	if n := answer[Nodes](r, asked{path: "/nodes", token: "calls"}).Nodes; len(n) != 1 || n[0].ID != "edge-a" {
		t.Errorf("limited to edge-a: %+v", n)
	}
	post := func(path, body string) asked {
		return asked{method: http.MethodPost, path: path, token: "all", body: body}
	}
	k := answer[EnrollmentToken](r, post("/enrollment-tokens", `{"node":"edge-c","ttl":"1h"}`))
	if k.Token == "" || *k.Node != "edge-c" || k.Address != "collector.example.com:9060" || !k.ExpiresAt.Equal(r.clk.Now().Add(time.Hour)) {
		t.Errorf("%+v", k)
	}
	if k := answer[EnrollmentToken](r, post("/enrollment-tokens", `{}`)); k.Node != nil || !k.ExpiresAt.Equal(r.clk.Now().Add(24*time.Hour)) {
		t.Errorf("by default: %+v", k)
	}
	if len(a.records) != 2 || a.records[0].Action != admin.ActionTokenCreate || a.records[0].Target != k.TokenID || a.records[0].Actor != (state.Actor{Kind: state.ActorToken, ID: "all", User: "deploy", From: "192.0.2.1"}) {
		t.Errorf("audit %+v", a.records)
	}
	for _, body := range []string{`{"ttl":"1s"}`, `{"ttl":"soon"}`, `{"node":"Edge C"}`, `{"address":"collector"}`, `{"name":"x"}`} {
		r.failed(r.do(post("/enrollment-tokens", body)), 400, errcode.APIRequestInvalid)
	}
	a.fail = errcode.New(errcode.CollectorAuditUnwritable, "disk full")
	if e := r.failed(r.do(post("/enrollment-tokens", `{}`)), 503, errcode.CollectorAuditUnwritable); strings.Contains(e.Message, "disk full") {
		t.Errorf("the cause is in the answer: %s", e.Message)
	}
	r.failed(r.do(post("/nodes/edge-b/revoke", "")), 503, errcode.CollectorAuditUnwritable)
	if store.Revoked("edge-b") || ended != "" {
		t.Error("revoked without its record")
	}
	a.fail = nil
	if v := answer[RevokedNode](r, post("/nodes/edge-b/revoke", "")); v.Node != "edge-b" || v.AlertRules == nil || !store.Revoked("edge-b") || ended != "edge-b" {
		t.Errorf("%+v", v)
	}
	// Also without a session that ends.
	for _, n := range answer[Nodes](r, asked{path: "/nodes", token: "all"}).Nodes {
		if (n.ID == "edge-b") != (n.Connection == nodes.Revoked && n.RevokedAt != nil) {
			t.Errorf("after revoking: %+v", n)
		}
	}
	r.failed(r.do(post("/nodes/edge-z/revoke", "")), 404, errcode.APINotFound)
	a.fail = errors.New("secret")
	if w := r.do(post("/enrollment-tokens", `{}`)); strings.Contains(w.Body.String(), "secret") {
		t.Errorf("the cause is in the answer: %s", w.Body)
	}
}

// Requirements: 004/FR-010, 004/FR-016, 004/FR-035
func TestCollectorAndFieldEndpoints(t *testing.T) {
	r, c := newRig(t), &collectorDouble{}
	r.rebuild(func(o *Options) { o.Collector = c })
	if s := answer[statusview.Status](r, asked{path: "/collector/status", token: "all"}); s.Version != "test" {
		t.Errorf("%+v", s)
	}
	if s := answer[statusview.StorageStatus](r, asked{path: "/collector/storage", token: "all"}); s.Backend != "sqlite" {
		t.Errorf("%+v", s)
	}
	if e := answer[Events](r, asked{path: "/collector/events", token: "all"}).Events; len(e) != 1 || c.asked != 100 {
		t.Errorf("%+v of %d", e, c.asked)
	}
	if w := r.do(asked{path: "/collector/events?limit=1", token: "all"}); w.Body.String() != "{\"events\":[]}\n" {
		t.Errorf("without events: %s", w.Body)
	}
	for _, q := range []string{"0", "1001", "x", ""} {
		r.failed(r.do(asked{path: "/collector/events?limit=" + q, token: "all"}), 400, errcode.APIRequestInvalid)
	}
	f := answer[Fields](r, asked{path: "/fields", token: "calls"}).Fields
	if len(f) != len(query.Fields()) {
		t.Errorf("%d fields", len(f))
	}
	for _, x := range f {
		if x.Name == "" || x.Description == "" || strings.HasPrefix(x.Description, "query.") || x.Values == nil || x.Aliases == nil || len(x.Operators) == 0 || len(x.Where) == 0 {
			t.Errorf("%+v", x)
		}
	}
}

// Tokens of the real store, for every endpoint of the API.
//
// Requirements: 004/FR-012, 004/FR-026, 004/FR-036
func TestExpiredAndRevokedTokens(t *testing.T) {
	r := newRig(t)
	tokens, err := access.OpenTokens(openState(t), func() int { return 10 }, r.clk, r.reg)
	if err != nil {
		t.Fatal(err)
	}
	r.rebuild(func(o *Options) { o.Authenticate = tokens.Authenticate })
	for _, e := range r.s.routes.table {
		e.serve = ok
	}
	create := func(name string, ttl time.Duration) (string, string) {
		tok, text, err := tokens.Create(access.NewToken{Name: name, Permissions: access.Permissions, TTL: ttl}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return tok.ID, text
	}
	_, short := create("short", time.Hour)
	id, long := create("long", 48*time.Hour)
	every := func(token string, status int) {
		t.Helper()
		for _, e := range r.s.routes.table {
			if e.rule.Public || e.rule.Person {
				continue
			}
			r.s.perIdentity, r.s.perAddress, r.s.failures = unlimited(), unlimited(), unlimited()
			w := r.do(asked{method: e.method, path: strings.NewReplacer("{uuid}", "x", "{id}", "x").Replace(e.path), token: token})
			if w.Code != status {
				t.Errorf("%s %s: %d, want %d", e.method, e.path, w.Code, status)
			}
		}
	}
	every(short, 200)
	every(long, 200)
	every(short[:len(short)-1]+"x", 401)
	r.clk.Advance(2 * time.Hour)
	every(short, 401)
	every(long, 200)
	if _, _, err := tokens.Revoke(id, state.Actor{User: "root"}, nil); err != nil {
		t.Fatal(err)
	}
	every(long, 401)
}
