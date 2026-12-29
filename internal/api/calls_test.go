// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"path/filepath"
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
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

// backend is a database of either kind.
type backend interface {
	storage.Writer
	storage.Reader
}

// opener opens an empty database with the given days.
type opener func(t *testing.T, days ...storage.Date) (backend, storage.Maintainer)

func openSQLite(t *testing.T, days ...storage.Date) (backend, storage.Maintainer) {
	t.Helper()
	s, err := sqlite.Open(t.Context(), sqlite.Options{Dir: filepath.Join(t.TempDir(), "data"), Metrics: metrics.New()}, sqlite.StartOptions{Days: days})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, s.Maintenance()
}

const (
	inviteRaw = "INVITE sip:5550002@example.org SIP/2.0\r\nCall-ID: a@example.com\r\n\r\n"
	okRaw     = "SIP/2.0 200 OK\r\nX-Bytes: \x00\xff\xfe\r\n\r\n"
)

func hop(node string, at time.Time, method string, status uint32, raw string) *callv1.Hop {
	k := &callv1.HopKey{CseqNum: 1, CseqMethod: "INVITE"}
	if method != "" {
		k.Method = &method
	} else {
		k.Status = &status
	}
	return &callv1.Hop{Seq: 1, Key: k, Observations: []*callv1.Observation{{
		NodeId: node, CaptureNs: at.UnixNano() + 5e6, CorrectedNs: at.UnixNano(), Transport: agentv1.Transport_TRANSPORT_UDP, Raw: []byte(raw),
		Src: &agentv1.Endpoint{Ip: []byte{192, 0, 2, 10}, Port: 5060}, Dst: &agentv1.Endpoint{Ip: []byte{198, 51, 100, 20}, Port: 5060},
	}}}
}

func uid(n byte) writeq.UUID { return writeq.UUID{n, 1, 2, 3} }

// newEndpoints stores calls, a transaction and counts, and serves them.
func newEndpoints(t *testing.T, open opener) (*rig, backend) {
	t.Helper()
	today, old := storage.DateOf(t0), storage.DateOf(t0).Add(-1)
	db, m := open(t, old, today)
	enc, err := calldetail.NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	call := func(n byte, day storage.Date, at time.Time, nodes ...string) *writeq.CallRecord {
		u := uid(n)
		d := &callv1.CallDetail{
			Schema: callv1.Schema_SCHEMA_V1, CallUuid: u[:], Hops: []*callv1.Hop{hop(nodes[0], at, "INVITE", 0, inviteRaw), hop(nodes[0], at.Add(time.Second), "", 200, okRaw)},
			Corrections: []*callv1.ClockCorrection{{NodeId: nodes[0], OffsetNs: 5e6, Source: callv1.CorrectionSource_CORRECTION_SOURCE_MEASURED, Confidence: 1}},
			Flows:       []*callv1.Flow{{NodeId: nodes[0], Snapshot: &agentv1.FlowSnapshot{Direction: agentv1.Direction_DIRECTION_OFFERER_TO_ANSWERER, Stats: &agentv1.RtpStats{Packets: 10, Expected: 12, Lost: 2, FirstAtNs: at.UnixNano()}}}},
			Rtcp:        []*callv1.RtcpReport{{NodeId: nodes[0], Report: &agentv1.RtcpReport{TsNs: at.UnixNano(), Packets: []*agentv1.RtcpPacket{{Type: 201, Ssrc: 7, Reports: []*agentv1.RtcpReportBlock{{Ssrc: 9, CumulativeLost: -1}}}}}}},
		}
		b, err := enc.Detail(d)
		if err != nil {
			t.Fatal(err)
		}
		src := netip.MustParseAddrPort("192.0.2.10:5060")
		return &writeq.CallRecord{
			UUID: u, Day: day, CallID: fmt.Sprintf("%d@example.com", n), CloseReason: "bye", FirstAt: at, LastAt: at.Add(time.Minute), Nodes: nodes, Hops: 2,
			Caller: new("5550001"), CallerDigits: new("5550001"), CallerRev: new("1000555"), Callee: new("5550002"), CalleeDigits: new("5550002"), CalleeRev: new("2000555"),
			FinalStatus: new(200), Outcome: new("answered"), SetupMS: new(int64(0)), Src: &src, Detail: b.Data, DetailDictID: b.DictID,
		}
	}
	first := call(1, today, t0.Add(-10*time.Minute), "edge-a", "edge-b")
	second := call(2, today, t0.Add(-20*time.Minute), "edge-b")
	expired := call(3, old, t0.Add(-24*time.Hour), "edge-a")
	late, err := enc.Late(&callv1.LateAddition{Schema: callv1.Schema_SCHEMA_V1, Uuid: []byte("0123456789abcdef"), CallUuid: first.UUID[:], Hops: []*callv1.Hop{hop("edge-b", first.FirstAt.Add(500*time.Millisecond), "", 100, "SIP/2.0 100 Trying\r\n\r\n")}})
	if err != nil {
		t.Fatal(err)
	}
	tx := &writeq.NonInviteTx{
		UUID: uid(9), Day: today, StartAt: t0.Add(-5 * time.Minute), Node: "edge-b", Method: "OPTIONS", FinalStatus: new(200), Messages: 2,
		Src: netip.MustParseAddrPort("192.0.2.10:5060"), Dst: netip.MustParseAddrPort("198.51.100.20:5060"), Detail: second.Detail, DetailDictID: second.DetailDictID,
	}
	counts := &writeq.AggregateRows{}
	for i, c := range []struct {
		kind, name, node string
		n                uint64
	}{{writeq.KindOutcome, "answered", "edge-a", 3}, {writeq.KindOutcome, "486", "edge-b", 2}, {writeq.KindMethod, "OPTIONS", "edge-a", 7}, {writeq.KindMethod, "2xx", "edge-b", 5}} {
		counts.Rows = append(counts.Rows, writeq.AggregateRow{RowID: fmt.Sprintf("%032x", i+1), Minute: t0.Add(-30 * time.Minute), Node: c.node, SourceAddr: "192.0.2.10", Kind: c.kind, Name: c.name, Count: c.n})
	}
	if err := db.Write(t.Context(), []writeq.Record{first, second, expired, &writeq.LateAddition{UUID: uid(20), CallUUID: first.UUID, Day: today, Detail: late.Data, DetailDictID: late.DictID}, tx, counts}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Drop(t.Context(), storage.TypeDetail, old, storage.DropRetention); err != nil {
		t.Fatal(err)
	}
	r := newRig(t)
	q := writeq.New(db, writeq.Options{MaxBytes: 1 << 20, Batch: 10, Clock: clock.Real(), Metrics: r.reg})
	cfg := config.Defaults().Search
	r.s.o.Searcher = search.New(search.Options{Storage: db, Key: search.Key{1}, Config: func() config.Search { return cfg }, Clock: r.clk, Metrics: r.reg})
	r.rebuild(func(o *Options) {
		o.Searcher, o.Transactions, o.Acknowledged = r.s.o.Searcher, db, db
		o.Opener = &search.Opener{Index: live.NewIndex(1), Queue: q, Storage: db, Clock: clock.Real()}
	})
	r.who["raw"] = &access.Identity{Kind: access.KindToken, ID: "raw", Permissions: []access.Permission{access.ViewCalls, access.ViewRaw}, Scope: access.Everything()}
	r.who["view"] = &access.Identity{Kind: access.KindToken, ID: "view", Permissions: []access.Permission{access.ViewCalls}, Scope: access.Everything()}
	return r, db
}

// rebuild makes the server again with other options.
func (r *rig) rebuild(change func(*Options)) {
	r.t.Helper()
	o := r.s.o
	change(&o)
	s, err := New(o)
	if err != nil {
		r.t.Fatal(err)
	}
	r.s = s
}

// answer asks and reads the answer into its type, which must have every
// field of it.
func answer[T any](r *rig, a asked) (out T) {
	r.t.Helper()
	r.clk.Advance(time.Microsecond)
	r.s.perIdentity, r.s.perAddress = unlimited(), unlimited()
	w := r.do(a)
	if w.Code/100 != 2 {
		r.t.Fatalf("%s: %d %s", a.path, w.Code, w.Body)
	}
	method := a.method
	if method == "" {
		method = http.MethodGet
	}
	if err := parsed(r.t).Check(method, a.path, w.Code, w.Body.Bytes()); err != nil {
		r.t.Error(err)
	}
	d := json.NewDecoder(strings.NewReader(w.Body.String()))
	d.DisallowUnknownFields()
	if err := d.Decode(&out); err != nil {
		r.t.Fatalf("%s: %v\n%s", a.path, err, w.Body)
	}
	return out
}

// recorded returns the access records and forgets them.
func (r *rig) recorded() []accesslog.Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.records
	r.records = nil
	return out
}

func testCalls(t *testing.T, open opener) {
	r, _ := newEndpoints(t, open)
	p := answer[Calls](r, asked{path: "/calls?q=to:*0002&last=2d&limit=2", token: "all"})
	if len(p.Calls) != 2 || p.Calls[0].CallUUID != uid(1).String() || p.Calls[1].CallUUID != uid(2).String() || p.Next == nil || p.Range.Default || p.Partial {
		t.Fatalf("%+v", p)
	}
	if c := p.Calls[0]; c.Detail != "stored" || c.Rehydrated || c.SRDMS == nil || *c.SRDMS != 0 || c.DurationMS != nil || c.Dst != nil || *c.Src != "192.0.2.10:5060" || !slices.Equal(c.NodeIDs, []string{"edge-a", "edge-b"}) {
		t.Errorf("%+v", c)
	}
	rec := r.recorded()
	if len(rec) != 1 || rec[0].Action != accesslog.Search || *rec[0].Object.Query != "to:*0002" || !rec[0].Object.To.Equal(p.Range.To) || !rec[0].Object.From.Equal(p.Range.From) || *rec[0].Calls != 2 || rec[0].Result != accesslog.OK {
		t.Errorf("records %+v", rec)
	}
	p = answer[Calls](r, asked{path: "/calls?q=to:*0002&last=2d&limit=2&cursor=" + *p.Next, token: "all"})
	if len(p.Calls) != 1 || p.Calls[0].CallUUID != uid(3).String() || p.Calls[0].Detail != "expired" {
		t.Errorf("the second page: %+v", p)
	}
	if rec := r.recorded(); len(rec) != 0 {
		t.Errorf("a record of the second page: %+v", rec)
	}
	if p := answer[Calls](r, asked{path: "/calls", token: "calls"}); len(p.Calls) != 1 || !p.Range.Default || p.OldestStored != nil {
		t.Errorf("limited to edge-a: %+v", p)
	}
	r.recorded()
	for path, code := range map[string]errcode.Code{
		"/calls?q=to:": errcode.QueryInvalid, "/calls?last=1y": errcode.SearchRangeInvalid, "/calls?last=30d": errcode.SearchRangeTooLong, "/calls?limit=501": errcode.APIRequestInvalid,
		"/calls?cursor=x": errcode.SearchCursorInvalid, "/calls?querry=to:1": errcode.APIRequestInvalid, "/calls?tz=Mars": errcode.SearchRangeInvalid,
	} {
		r.failed(r.do(asked{path: path, token: "all"}), 400, code)
	}
	if rec := r.recorded(); len(rec) != 4 || slices.ContainsFunc(rec, func(x accesslog.Record) bool { return x.Result != accesslog.Refused || x.Code == "" }) {
		t.Errorf("refused searches: %+v", rec)
	}
	r.unwriten = errcode.New(errcode.AccessLogUnwritable)
	r.failed(r.do(asked{path: "/calls", token: "all"}), 503, errcode.AccessLogUnwritable)
}

func testOpen(t *testing.T, open opener) {
	r, _ := newEndpoints(t, open)
	c := answer[CallDetail](r, asked{path: "/calls/" + uid(1).String(), token: "raw"})
	if c.State != "stored" || c.DetailState != "found" || c.RawWithheld != nil || len(c.Messages) != 3 || c.Call.EndedAt == nil || *c.Call.CloseReason != "bye" {
		t.Fatalf("%+v", c)
	}
	m := c.Messages
	if *m[0].Method != "INVITE" || m[0].Status != nil || m[0].Late || !m[1].Late || *m[1].Status != 100 || *m[2].Status != 200 || m[2].Seq != 3 {
		t.Errorf("%+v", m)
	}
	o := m[0].Observations[0]
	if *o.Raw != inviteRaw || *o.RawEncoding != "utf8" || *o.Transport != "udp" || o.CapturedAt.Sub(o.CorrectedAt) != 5*time.Millisecond || *o.Dst != "198.51.100.20:5060" {
		t.Errorf("%+v", o)
	}
	o = m[2].Observations[0]
	if b, err := base64.StdEncoding.DecodeString(*o.Raw); err != nil || string(b) != okRaw || *o.RawEncoding != "base64" {
		t.Errorf("bytes that are not text: %q", *o.Raw)
	}
	if *c.Corrections[0].Source != "measured" || c.Corrections[0].OffsetNS != 5e6 || *c.Flows[0].Direction != "offerer_to_answerer" || c.Flows[0].JitterMS != nil || c.Flows[0].Lost != 2 || c.RTCP[0].Packets[0].Reports[0].CumulativeLost != -1 {
		t.Errorf("%+v %+v %+v", c.Corrections, c.Flows, c.RTCP)
	}
	if rec := r.recorded(); len(rec) != 1 || rec[0].Action != accesslog.CallReadRaw || rec[0].Object.Call != uid(1).String() {
		t.Errorf("records %+v", rec)
	}

	for _, tc := range []struct{ query, token, why string }{{"", "view", "permission"}, {"?raw=false", "raw", "request"}, {"?raw=true", "view", "permission"}} {
		w := r.do(asked{path: "/calls/" + uid(1).String() + tc.query, token: tc.token})
		if body := w.Body.String(); w.Code != 200 || strings.Contains(body, "Call-ID") || !strings.Contains(body, `"raw_withheld":"`+tc.why+`"`) || !strings.Contains(body, `"raw":null`) {
			t.Errorf("%+v: %d %s", tc, w.Code, body)
		}
	}
	if c := answer[CallDetail](r, asked{path: "/calls/" + uid(3).String(), token: "raw"}); c.DetailState != "detail_expired" || len(c.Messages) != 0 {
		t.Errorf("without its details: %+v", c)
	}
	if rec := r.recorded(); len(rec) != 3 || slices.ContainsFunc(rec, func(x accesslog.Record) bool { return x.Action != accesslog.CallOpen }) {
		t.Errorf("records without raw SIP: %+v", rec)
	}
	unknown := ""
	for _, id := range []string{uid(77).String(), uid(2).String(), "x"} { // the second is not of edge-a
		e := r.failed(r.do(asked{path: "/calls/" + id, token: "calls"}), 404, errcode.APINotFound)
		if unknown == "" {
			unknown = e.Message
		}
		if e.Message != unknown || e.Details != nil {
			t.Errorf("%s is told apart: %+v", id, e)
		}
	}
	r.unwriten = errcode.New(errcode.AccessLogUnwritable)
	r.failed(r.do(asked{path: "/calls/" + uid(1).String(), token: "raw"}), 503, errcode.AccessLogUnwritable)
}

func testTransactions(t *testing.T, open opener) {
	r, _ := newEndpoints(t, open)
	p := answer[Transactions](r, asked{path: "/transactions?q=method:OPTIONS", token: "all"})
	if len(p.Transactions) != 1 || p.Transactions[0].TransactionUUID != uid(9).String() || p.Transactions[0].EndAt != nil || *p.Transactions[0].FinalStatus != 200 {
		t.Fatalf("%+v", p)
	}
	if rec := r.recorded(); len(rec) != 1 || rec[0].Action != accesslog.TransactionsSearch {
		t.Errorf("records %+v", rec)
	}
	if p := answer[Transactions](r, asked{path: "/transactions", token: "calls"}); len(p.Transactions) != 0 {
		t.Errorf("of another node: %+v", p)
	}
	r.recorded()
	d := answer[TransactionDetail](r, asked{path: "/transactions/" + uid(9).String(), token: "raw"})
	if d.DetailState != "found" || len(d.Messages) != 2 || *d.Messages[0].Observations[0].Raw != inviteRaw {
		t.Errorf("%+v", d)
	}
	if rec := r.recorded(); len(rec) != 1 || rec[0].Action != accesslog.CallReadRaw || rec[0].Object.Transaction != uid(9).String() {
		t.Errorf("records %+v", rec)
	}
	r.failed(r.do(asked{path: "/transactions/" + uid(9).String(), token: "calls"}), 404, errcode.APINotFound)
}

// Requirements: 004/FR-010, 004/FR-014, 004/FR-020, 004/FR-030, 004/FR-035
func TestCallEndpoints(t *testing.T) {
	t.Run("Search", func(t *testing.T) { testCalls(t, openSQLite) })
	t.Run("Open", func(t *testing.T) { testOpen(t, openSQLite) })
	t.Run("Transactions", func(t *testing.T) { testTransactions(t, openSQLite) })
}

// unavailable is a database that does not answer.
type unavailable struct{ Searcher }

func (unavailable) Calls(context.Context, search.Request) (*search.Page, error) {
	return nil, storage.ErrUnavailable
}

func (unavailable) Findings(context.Context, search.Request, search.FindingFilter) (*search.Page, error) {
	return nil, storage.ErrUnavailable
}

func (unavailable) Counts(context.Context, search.CountRequest) (*search.Counts, error) {
	return nil, storage.ErrUnavailable
}

// Requirements: 004/FR-010, 004/FR-013, 004/FR-030
func TestStorageUnavailable(t *testing.T) {
	r := newRig(t)
	paths := []string{"/calls", "/aggregates/calls"}
	r.rebuild(func(o *Options) { o.Searcher = unavailable{} })
	for _, path := range paths {
		if w := r.do(asked{path: path, token: "all"}); w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: no Retry-After", path)
		} else {
			r.failed(w, http.StatusServiceUnavailable, errcode.APIStorageNotAvailable)
		}
	}
	if rec := r.recorded(); len(rec) != 1 || rec[0].Result != accesslog.Failed || rec[0].Code != "AZ-1325" {
		t.Errorf("records %+v", rec)
	}
	r = newRig(t) // storage.backend memory
	for _, path := range append(paths, "/transactions", "/transactions/"+uid(1).String()) {
		r.failed(r.do(asked{path: path, token: "all"}), http.StatusServiceUnavailable, errcode.APIStorageNotAvailable)
	}
}
