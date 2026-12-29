// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/search/deep"
	"github.com/peker-cloud/aztarn/internal/search/saved"
	"github.com/peker-cloud/aztarn/internal/storage"
)

var t0 = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// rig is a server with identities and a record in memory.
type rig struct {
	defs   *definitions.Store
	t      *testing.T
	tokens *access.Tokens // of withAccounts
	s      *Server
	clk    *clock.Fake
	reg    *metrics.Registry
	log    *bytes.Buffer
	ix     *live.Index
	hub    *live.Hub

	deep    *deep.Manager // runs only when a test runs it, with the real clock
	jobs    *jobCalls     // its storage
	deepCfg config.DeepSearch

	savedMost  int // saved searches of a token
	savedRange time.Duration

	over bool // no token is valid any more, with mu

	mu       sync.Mutex
	cfg      config.API
	who      map[string]*access.Identity
	records  []accesslog.Record
	denied   []accesslog.Record
	from     []netip.Addr
	events   []observe.Event
	unwriten error
}

func (r *rig) Write(x accesslog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unwriten == nil {
		r.records = append(r.records, x)
	}
	return r.unwriten
}

func (r *rig) Failure(from netip.Addr, x accesslog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.denied, r.from = append(r.denied, x), append(r.from, from)
	return nil
}

func (r *rig) set(change func(*config.API)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change(&r.cfg)
}

func (r *rig) taken() []observe.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.events
	r.events = nil
	return out
}

func limitedTo(t *testing.T, names ...string) access.Scope {
	t.Helper()
	s, err := access.Nodes(names...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newRig(t *testing.T, extra ...endpoint) *rig {
	t.Helper()
	// The clock of a server is seldom in UTC, and every answer is.
	r := &rig{t: t, clk: clock.NewFake(t0.In(time.FixedZone("", -3*3600))), reg: metrics.New(), log: &bytes.Buffer{}, cfg: config.Defaults().API, deepCfg: config.Defaults().DeepSearch, who: map[string]*access.Identity{
		"all":   {Kind: access.KindToken, ID: "all", Name: "everything", Permissions: access.Permissions, Scope: access.Everything()},
		"other": {Kind: access.KindToken, ID: "other", Permissions: access.Permissions, Scope: access.Everything()},
		"calls": {Kind: access.KindToken, ID: "calls", Permissions: []access.Permission{access.ViewCalls}, Scope: limitedTo(t, "edge-a")},
	}}
	r.cfg.Listen = "127.0.0.1:0"
	r.ix = live.NewIndex(1)
	r.hub = live.NewHub(256, 1024, r.ix, r.reg, r.clk.Now)
	o := Options{
		Config: func() config.API { r.mu.Lock(); defer r.mu.Unlock(); return r.cfg }, SourceURL: "https://git.example.com/aztarn",
		Authenticate: func(token string) (*access.Identity, bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			w, ok := r.who[token]
			return w, ok
		},
		Live: r.hub, Current: func(ref access.Ref) (*access.Identity, bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			for _, w := range r.who {
				if w.Ref() == ref && !r.over {
					return w, true
				}
			}
			return nil, false
		},
		AccessLog: r, Clock: r.clk, Metrics: r.reg, Log: slog.New(slog.NewTextHandler(&locked{w: r.log, mu: &r.mu}, nil)),
		Event: func(e observe.Event) { r.mu.Lock(); defer r.mu.Unlock(); r.events = append(r.events, e) },
	}
	r.jobs = &jobCalls{}
	var err error
	if o.Deep, err = deep.Open(deep.Options{
		StateDir: t.TempDir(), Storage: r.jobs, Config: func() config.DeepSearch { r.mu.Lock(); defer r.mu.Unlock(); return r.deepCfg },
		DefaultRange: func() time.Duration { return time.Hour }, Key: search.Key{1}, Pressure: func() deep.Pressure { return deep.Pressure{} },
		Clock: clock.Real(), Metrics: r.reg, Log: slog.New(slog.DiscardHandler),
	}); err != nil {
		t.Fatal(err)
	}
	r.deep = o.Deep
	r.savedMost, r.savedRange = 100, 7*24*time.Hour
	st := t.TempDir()
	if err := os.Chmod(st, 0o700); err != nil {
		t.Fatal(err)
	}
	files, err := state.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	if o.Saved, err = saved.Open(saved.Options{
		State: files, MaxPerOwner: func() int { return r.savedMost }, MaxRange: func() time.Duration { return r.savedRange }, Current: o.Current, Gone: func(access.Ref) bool { return false }, Clock: r.clk,
		Role: func(who *access.Identity, id string) bool { return slices.Contains(who.Roles, id) },
	}); err != nil {
		t.Fatal(err)
	}
	o.Definitions = definitions.Open(files, r.clk)
	r.defs = o.Definitions
	o.Suppressions = definitions.OpenSuppressions(files, r.clk)
	s, err := newServer(o, append(table(&o), extra...))
	if err != nil {
		t.Fatal(err)
	}
	r.s = s
	return r
}

type locked struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *locked) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(b)
}

func (r *rig) logged() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.log.String()
}

// listen opens the server on a real port.
func (r *rig) listen() string {
	r.t.Helper()
	if err := r.s.Listen(); err != nil {
		r.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- r.s.Serve() }()
	r.t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = r.s.Shutdown(ctx)
		if err := <-done; err != nil {
			r.t.Error(err)
		}
	})
	return r.s.Addr().String()
}

type asked struct {
	method, path, token, from, body string
	header                          map[string]string
}

func (r *rig) do(a asked) *httptest.ResponseRecorder {
	r.t.Helper()
	if a.method == "" {
		a.method = http.MethodGet
	}
	req := httptest.NewRequest(a.method, Base+a.path, strings.NewReader(a.body))
	req.RemoteAddr = "192.0.2.1:40000"
	if a.from != "" {
		req.RemoteAddr = a.from
	}
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	if a.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range a.header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.s.ServeHTTP(w, req)
	return w
}

// failed checks the structure of an error and returns its body.
func (r *rig) failed(w *httptest.ResponseRecorder, status int, code errcode.Code) ErrorBody {
	r.t.Helper()
	var e Error
	if err := parsed(r.t).Check(http.MethodGet, "/not/documented", w.Code, w.Body.Bytes()); err != nil {
		r.t.Error(err)
	}
	d := json.NewDecoder(w.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&e); err != nil || w.Code != status || e.Error.Code != code.ID() || e.Error.Message == "" || len(e.Error.RequestID) != 26 || e.Error.RequestID != w.Header().Get("X-Request-Id") {
		r.t.Errorf("status %d, %+v, %v; want %d %s", w.Code, e.Error, err, status, code.ID())
	}
	return e.Error
}

func ok(c *call) error { return c.answer(http.StatusOK, struct{}{}) }

func get(path string, serve func(*call) error) endpoint {
	return endpoint{method: http.MethodGet, path: path, doc: "Test.", rule: access.Rule{Permission: access.ViewCalls}, answer: struct{}{}, serve: serve}
}

// Requirements: 004/FR-013
func TestErrors(t *testing.T) {
	var fail error
	r := newRig(t, get("/fail", func(*call) error { return fail }))
	_, unknown := query.Parse("code:200 colour:red", query.Calls)
	for _, tc := range []struct {
		err    error
		status int
		code   errcode.Code
	}{
		{unknown, 400, errcode.QueryUnknownField},
		{errcode.New(errcode.APINotFound), 404, errcode.APINotFound},
		{fmt.Errorf("reading: %w", storage.ErrUnavailable), 503, errcode.APIStorageNotAvailable},
		{storage.ErrTimeout, 503, errcode.APIStorageNotAvailable},
		{errcode.Wrap(errcode.SearchNoProgress, storage.ErrTimeout), 503, errcode.SearchNoProgress},
		{errcode.New(errcode.AccessLogUnwritable), 503, errcode.AccessLogUnwritable},
		{errcode.New(errcode.StorageUnreachable, "secret-host"), 500, errcode.APIInternal},
		{errors.New("secret cause"), 500, errcode.APIInternal},
	} {
		fail = tc.err
		w := r.do(asked{path: "/fail", token: "all"})
		e := r.failed(w, tc.status, tc.code)
		if strings.Contains(e.Message, "secret") {
			t.Errorf("the cause is in the answer: %s", e.Message)
		}
		if tc.status == 503 && w.Header().Get("Retry-After") == "" {
			t.Errorf("%v: no Retry-After", tc.err)
		}
		if tc.status == 500 && !strings.Contains(r.logged(), e.RequestID) {
			t.Error("the log does not have the request ID")
		}
		if tc.err == unknown && (e.Details == nil || e.Details.Position != 9 || e.Details.Length != 6 || len(e.Details.Accepted) == 0) {
			t.Errorf("details %+v", e.Details)
		}
		r.clk.Advance(time.Second)
	}
	r2 := newRig(t, get("/panic", func(*call) error { panic("0555 0001") }))
	r2.failed(r2.do(asked{path: "/panic", token: "all"}), 500, errcode.APIInternal)
	if strings.Contains(r2.logged(), "0555") || !strings.Contains(r2.logged(), "panic") {
		t.Error("the log has the value of a panic, or nothing")
	}
}

// Requirements: 004/FR-028, 004/FR-010
func TestHeadersOfEveryAnswer(t *testing.T) {
	r := newRig(t)
	for _, a := range []asked{
		{path: "/version"},
		{path: "/version", header: map[string]string{"Origin": "https://example.com"}},
		{path: "/version", method: http.MethodOptions, header: map[string]string{"Origin": "https://example.com", "Access-Control-Request-Method": "GET"}},
		{path: "/unknown"},
		{path: "/unknown", token: "all"},
	} {
		h := r.do(a).Header()
		if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "default-src 'none'" ||
			!strings.HasPrefix(h.Get("Content-Type"), "application/json") {
			t.Errorf("%s: %v", a.path, h)
		}
		for k := range h {
			if strings.HasPrefix(k, "Access-Control-") {
				t.Errorf("%s: %s", a.path, k)
			}
		}
	}
	var v Version
	if err := json.Unmarshal(r.do(asked{path: "/version"}).Body.Bytes(), &v); err != nil || v.SourceURL != "https://git.example.com/aztarn" || v.License != "AGPL-3.0-or-later" || v.Version == "" {
		t.Errorf("%+v %v", v, err)
	}
}

// Requirements: 004/FR-010, 004/FR-013
func TestRouting(t *testing.T) {
	var got string
	say := func(name string) func(*call) error {
		return func(c *call) error { got = name + c.vars["id"]; return ok(c) }
	}
	del := get("/things/{id}", say("deleted "))
	del.method = http.MethodDelete
	r := newRig(t, get("/things/{id}", say("one ")), get("/things/all", say("all")), del)
	for path, want := range map[string]string{"/things/x": "one x", "/things/a%2Fb": "one a/b", "/things/all": "all"} {
		if w := r.do(asked{path: path, token: "all"}); w.Code != 200 || got != want {
			t.Errorf("%s: %d %q", path, w.Code, got)
		}
	}
	for _, path := range []string{"/things", "/things/", "/things/x/", "/things//x", "/Things/x", "/things/../things/x", "/things/x/y"} {
		r.failed(r.do(asked{path: path, token: "all"}), 404, errcode.APINotFound)
	}
	w := r.do(asked{path: "/things/x", method: http.MethodPost, token: "all"})
	r.failed(w, 405, errcode.APIRequestInvalid)
	if w.Header().Get("Allow") != "DELETE, GET" {
		t.Errorf("Allow: %s", w.Header().Get("Allow"))
	}
	r.failed(r.do(asked{path: "/things/x", method: http.MethodPost}), 401, errcode.APIUnauthenticated)
}

// Requirements: 004/FR-012, 004/FR-028
func TestParametersAndBodies(t *testing.T) {
	ep := get("/list", ok)
	ep.params = []param{{name: "limit", doc: "Test."}, {name: "node", doc: "Test.", many: true}}
	post := get("/things", func(c *call) error {
		var b struct {
			Name string `json:"name"`
		}
		if err := c.body(&b); err != nil {
			return err
		}
		return c.answer(http.StatusCreated, b)
	})
	post.method, post.body = http.MethodPost, struct{}{}
	r := newRig(t, ep, post)
	for q, status := range map[string]int{
		"": 200, "?limit=1&node=a&node=b": 200, "?limt=1": 400, "?limit=1&limit=2": 400, "?limit=%zz": 400, "?a;b": 400, "?token=aztapi_x": 400,
	} {
		if w := r.do(asked{path: "/list" + q, token: "all"}); w.Code != status {
			t.Errorf("%q: %d %s", q, w.Code, w.Body)
		}
	}
	r.failed(r.do(asked{path: "/list", token: "all", body: "{}"}), 400, errcode.APIRequestInvalid)
	r.clk.Advance(time.Minute)
	for body, status := range map[string]int{
		`{"name":"x"}`: 201, `{"name":"x"} `: 201, `{"name":"x"}{}`: 400, `{"nam":"x"}`: 400, `{"name":1}`: 400, `{`: 400, `[]`: 400, " ": 400,
		`{"name":"` + strings.Repeat("x", maxBody) + `"}`: 413,
	} {
		if w := r.do(asked{path: "/things", method: http.MethodPost, token: "all", body: body}); w.Code != status {
			t.Errorf("%.20q: %d %s", body, w.Code, w.Body)
		}
	}
	r.failed(r.do(asked{path: "/things", method: http.MethodPost, token: "all", body: "{}", header: map[string]string{"Content-Type": "text/plain"}}), 400, errcode.APIRequestInvalid)
	if n := r.reg.Counter("collector_api_refused_total", "size").Value(); n != 1 {
		t.Errorf("%v refused for the size", n)
	}
}

// Requirements: 004/FR-012
func TestRates(t *testing.T) {
	r := newRig(t, get("/ok", ok))
	r.set(func(c *config.API) { c.Rate.PerIdentity, c.Rate.PerAddress, c.Rate.FailuresPerMinute = 2, 10, 3 })
	pass := func(a asked, n int) {
		t.Helper()
		for i := range n {
			if w := r.do(a); w.Code != 200 {
				t.Fatalf("request %d: %d", i, w.Code)
			}
		}
	}
	mine, other, wrong := asked{path: "/ok", token: "all"}, asked{path: "/ok", token: "other"}, asked{path: "/ok", token: "wrong"}
	pass(mine, 6)
	for range 40 { // refused requests of a token take nothing from the address
		w := r.do(mine)
		r.failed(w, 429, errcode.APIRateLimit)
		if w.Header().Get("Retry-After") != "1" {
			t.Fatalf("Retry-After %q", w.Header().Get("Retry-After"))
		}
	}
	for range 3 {
		r.failed(r.do(wrong), 401, errcode.APIUnauthenticated)
	}
	for range 40 { // and neither do failures
		w := r.do(wrong)
		r.failed(w, 429, errcode.APIRateLimit)
		if w.Header().Get("Retry-After") != "20" {
			t.Fatalf("Retry-After %q", w.Header().Get("Retry-After"))
		}
	}
	pass(other, 6)
	r.clk.Advance(time.Second)
	pass(mine, 2)
	if w := r.do(mine); w.Code != 429 {
		t.Errorf("after a second: %d", w.Code)
	}
	r.clk.Advance(19 * time.Second)
	r.failed(r.do(wrong), 401, errcode.APIUnauthenticated)
	r.clk.Advance(time.Minute)
	pass(asked{path: "/version"}, 30) // the address
	r.failed(r.do(mine), 429, errcode.APIRateLimit)
	pass(asked{path: "/ok", token: "other", from: "192.0.2.2:1"}, 1)
	pass(asked{path: "/version", from: "[2001:db8::1]:1"}, 30)
	r.failed(r.do(asked{path: "/version", from: "[2001:db8::2]:1"}), 429, errcode.APIRateLimit)
	pass(asked{path: "/version", from: "[2001:db8:0:1::1]:1"}, 1)
}

// Requirements: 004/FR-012, 004/FR-028
func TestRateMemoryIsBounded(t *testing.T) {
	clk := clock.NewFake(t0)
	r := newRate(clk, func() (float64, float64) { return 1, 1 })
	r.take("first")
	for i := range 2 * maxKeys {
		r.take(fmt.Sprint(i))
		if i%100 == 0 && r.take("first") == 0 {
			t.Fatal("the one in use was forgotten")
		}
	}
	if len(r.keys) != maxKeys || r.used.Len() != maxKeys {
		t.Errorf("%d keys, %d in order", len(r.keys), r.used.Len())
	}
	clk.Advance(-time.Hour)
	if r.take("first") == 0 {
		t.Error("a clock that goes back gave a request")
	}
}

// Requirements: 004/FR-030
func TestRecordBeforeTheAnswer(t *testing.T) {
	ep := get("/search", func(c *call) error {
		if err := c.record(accesslog.Record{Action: accesslog.Search}); err != nil {
			return err
		}
		return ok(c)
	})
	undeclared := ep
	undeclared.path = "/undeclared"
	ep.records = []accesslog.Action{accesslog.Search}
	r := newRig(t, ep, undeclared)
	w := r.do(asked{path: "/search", token: "all"})
	if w.Code != 200 || len(r.records) != 1 {
		t.Fatalf("%d, %d records", w.Code, len(r.records))
	}
	if x := r.records[0]; x.ID != w.Header().Get("X-Request-Id") || x.Who == nil || x.Who.ID != "all" || x.From != "192.0.2.1" || x.Result != accesslog.OK {
		t.Errorf("%+v", x)
	}
	r.failed(r.do(asked{path: "/undeclared", token: "all"}), 500, errcode.APIInternal)
	r.unwriten = errcode.New(errcode.AccessLogUnwritable)
	r.failed(r.do(asked{path: "/search", token: "all"}), 503, errcode.AccessLogUnwritable)

	r.failed(r.do(asked{path: "/search", token: "wrong"}), 401, errcode.APIUnauthenticated)
	if len(r.denied) != 1 || r.denied[0].Who != nil || r.denied[0].Code != "AZ-1320" || r.from[0].String() != "192.0.2.1" {
		t.Errorf("%+v of %v", r.denied, r.from)
	}
	if strings.Contains(fmt.Sprintf("%+v", r.denied), "wrong") {
		t.Error("the record has what was presented")
	}
}

// Requirements: 004/FR-028
func TestCompression(t *testing.T) {
	long := strings.Repeat("INVITE ", 1000)
	r := newRig(t, get("/long", func(c *call) error { return c.answer(200, long) }), get("/parts", func(c *call) error {
		w, err := c.begin(200)
		if err != nil {
			return err
		}
		for range 10 {
			_, _ = io.WriteString(w, "[1]\n")
		}
		return nil
	}), get("/short", ok))
	for _, tc := range []struct {
		path, accept string
		compressed   bool
		want         string
	}{
		{"/long", "gzip, br", true, `"` + long + "\"\n"},
		{"/long", "", false, `"` + long + "\"\n"},
		{"/long", "gzip;q=0", false, `"` + long + "\"\n"},
		{"/parts", "br;q=1, GZIP;q=0.5", true, strings.Repeat("[1]\n", 10)},
		{"/short", "gzip", false, "{}\n"},
	} {
		w := r.do(asked{path: tc.path, token: "all", header: map[string]string{"Accept-Encoding": tc.accept}})
		var body io.Reader = w.Body
		if got := w.Header().Get("Content-Encoding") == "gzip"; got != tc.compressed {
			t.Errorf("%s %q: compressed %t", tc.path, tc.accept, got)
			continue
		}
		if tc.compressed {
			z, err := gzip.NewReader(body)
			if err != nil {
				t.Fatal(err)
			}
			body = z
		}
		if b, err := io.ReadAll(body); err != nil || string(b) != tc.want {
			t.Errorf("%s %q: %d bytes, %v", tc.path, tc.accept, len(b), err)
		}
	}
}

// Requirements: 004/FR-028
func TestTimesAndCutAnswers(t *testing.T) {
	left := make(chan error, 1)
	r := newRig(
		t, get("/slow", func(c *call) error { <-c.ctx.Done(); return c.ctx.Err() }),
		get("/leave", func(c *call) error { left <- nil; <-c.ctx.Done(); left <- c.ctx.Err(); return c.ctx.Err() }),
		get("/cut", func(c *call) error {
			w, err := c.begin(200)
			if err == nil {
				_, _ = io.WriteString(w, "[")
				err = errors.New("the rest cannot be read")
			}
			return err
		}),
	)
	r.s.answerWithin = 50 * time.Millisecond
	addr := r.listen()
	ask := func(ctx context.Context, path string) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+Base+path, nil)
		req.Header.Set("Authorization", "Bearer all")
		return http.DefaultClient.Do(req)
	}
	resp, err := ask(t.Context(), "/slow")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") == "" {
		t.Errorf("an answer that does not begin: %d", resp.StatusCode)
	}
	for _, encoding := range []string{"gzip", "identity"} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+Base+"/cut", nil)
		req.Header.Set("Authorization", "Bearer all")
		req.Header.Set("Accept-Encoding", encoding)
		if resp, err = http.DefaultClient.Do(req); err == nil {
			_, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
		if err == nil {
			t.Errorf("%s: a cut answer looks complete", encoding)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	r.s.answerWithin = time.Minute
	go func() { <-left; cancel() }()
	if resp, err := ask(ctx, "/leave"); err == nil {
		_ = resp.Body.Close()
		t.Error("answered")
	}
	if err := <-left; !errors.Is(err, context.Canceled) {
		t.Errorf("the request goes on without its requester: %v", err)
	}
}

// Requirements: 004/FR-028
func TestConnectionsAndHeaderSize(t *testing.T) {
	r := newRig(t)
	r.set(func(c *config.API) { c.MaxConnections = 2 })
	addr := r.listen()
	dial := func() (net.Conn, *bufio.Reader) {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		return c, bufio.NewReader(c)
	}
	version := func(c net.Conn, b *bufio.Reader, header string) (int, error) {
		_, _ = io.WriteString(c, "GET "+Base+"/version HTTP/1.1\r\nHost: example.com\r\n"+header+"\r\n")
		resp, err := http.ReadResponse(b, nil)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, resp.Body.Close()
	}
	a, ab := dial()
	b, bb := dial()
	for _, x := range []struct {
		c net.Conn
		b *bufio.Reader
	}{{a, ab}, {b, bb}} {
		if code, err := version(x.c, x.b, ""); code != 200 {
			t.Fatalf("%d %v", code, err)
		}
	}
	if n := r.reg.Gauge("collector_api_connections").Value(); n != 2 {
		t.Errorf("%v connections", n)
	}
	c, cb := dial()
	if code, err := version(c, cb, ""); err == nil {
		t.Errorf("the third connection: %d", code)
	}
	if code, _ := version(a, ab, "X-Long: "+strings.Repeat("x", 2*maxHeader)+"\r\n"); code != 431 {
		t.Errorf("a long header: %d", code)
	}
	_ = a.Close()
	for deadline := time.Now().Add(5 * time.Second); ; {
		c, cb := dial()
		if code, _ := version(c, cb, ""); code == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a closed connection still counts")
		}
	}
}
