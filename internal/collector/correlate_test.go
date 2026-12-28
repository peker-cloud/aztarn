// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/definitions"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// leg sends messages of a call as something captured them.
type leg struct {
	rt     *Runtime
	source ingest.Source
	node   string
	id     string
	header string // further header lines, each ending in CRLF
	age    time.Duration
}

func (l leg) send(t *testing.T, first, cseq string, back bool) {
	t.Helper()
	l.sendAt(t, time.Now().Add(-l.age), first, cseq, back)
}

func (l leg) sendAt(t *testing.T, at time.Time, first, cseq string, back bool) {
	t.Helper()
	src, dst := netip.MustParseAddrPort("192.0.2.10:5060"), netip.MustParseAddrPort("198.51.100.20:5060")
	tag := ""
	if back {
		src, dst = dst, src
	}
	if !strings.HasPrefix(first, "INVITE") {
		tag = ";tag=t"
	}
	raw := first + "\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK-" + l.id + "\r\nFrom: <sip:5550001@example.com>;tag=f-" + l.id + "\r\nTo: <sip:5550002@example.org>" + tag +
		"\r\nCall-ID: " + l.id + "\r\nCSeq: " + cseq + "\r\n" + l.header + "Content-Length: 0\r\n\r\n"
	it, err := ingest.NewSIP(l.source, l.node, at.UnixNano(), src, dst, agentv1.Transport_TRANSPORT_UDP, []byte(raw))
	if err == nil {
		err = l.rt.Router.Route(t.Context(), it)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func (l leg) start(t *testing.T) {
	t.Helper()
	l.send(t, "INVITE sip:5550002@example.org SIP/2.0", "1 INVITE", false)
}

func (l leg) refuse(t *testing.T) {
	t.Helper()
	l.send(t, "SIP/2.0 486 Busy Here", "1 INVITE", true)
	l.send(t, "ACK sip:5550002@example.org SIP/2.0", "1 ACK", false)
}

// checkCorrelation: two calls with the same identifier, one from an agent and
// the other from HEP, are linked on a new installation while they go on, and
// the link stays with them.
func checkCorrelation(t *testing.T, db *testDB) {
	cfg, path := db.config(t)
	rt, logs, stop := serve(t, cfg, path)
	a := leg{rt, ingest.SourceAgent, "edge-a", "first@example.com", "X-CID: 4711\r\n", 0}
	b := leg{rt, ingest.SourceHEP, "edge-proxy/2001", "second@example.com", "X-CID: 4711\r\n", 0}
	alone := leg{rt, ingest.SourceAgent, "edge-a", "alone@example.com", "", 0}
	a.start(t)
	alone.start(t)
	time.Sleep(20 * time.Millisecond) //aztarn:allow-sleep the first leg is the one that started first, and the clock of Windows has steps
	b.start(t)
	linked := time.Now()
	total := rt.Metrics.Counter("collector_links_total", "header")
	eventually(t, "two calls in progress linked", func() bool { return total.Value() == 1 })
	if d := time.Since(linked); d > 5*time.Second {
		t.Errorf("linked after %s", d)
	}
	if n := db.sum(t, "1", "leg_link", "true"); n != 0 {
		t.Errorf("%d links stored before their calls", n)
	}
	a.refuse(t)
	eventually(t, "the side of the first call", func() bool { return db.sum(t, "1", "leg_link", "true") == 1 })
	b.refuse(t)
	alone.refuse(t)
	eventually(t, "both sides", func() bool { return db.sum(t, "1", "leg_link", "true") == 2 })
	eventually(t, "the calls", func() bool { return db.sum(t, "1", "call", "true") == 3 })
	stop()

	// A restart forgets nothing that was stored.
	rt, _, stop = serve(t, cfg, path)
	defer stop()
	now := time.Now()
	p, err := rt.store.ListCalls(t.Context(), storage.CallRange{From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 10})
	if err != nil || len(p.Rows) != 3 {
		t.Fatalf("%d calls: %v", len(p.Rows), err)
	}
	groups := &search.Groups{Memory: rt.correlator.engine, Index: rt.Index, Queue: rt.Queue, Storage: rt.store}
	for i := range p.Rows {
		r := &p.Rows[i]
		g, err := groups.Of(t.Context(), search.RefOf(r), access.Everything())
		if err != nil {
			t.Fatal(err)
		}
		c, err := rt.store.ReadCall(t.Context(), storage.CallRef{UUID: r.UUID, Day: r.Day}, access.Everything())
		if err != nil {
			t.Fatal(err)
		}
		said := map[string]*callv1.CorrelationOutcome{}
		for _, o := range c.Detail.GetCorrelation() {
			said[o.GetMethod()] = o
		}
		if len(said) != len(correlation.Methods) || said["similarity"].GetReason() != string(correlation.Disabled) {
			t.Errorf("%s: outcomes %v", r.CallID, said)
		}
		if r.CallID == alone.id {
			if g != nil || said["header"].GetResult() != callv1.CorrelationResult_CORRELATION_RESULT_NONE {
				t.Errorf("without an identifier: %+v, %v", g, said["header"])
			}
			continue
		}
		if g == nil || len(g.Legs) != 2 || len(g.Links) != 1 || g.Legs[0].Row.CallID != a.id || said["header"].GetResult() != callv1.CorrelationResult_CORRELATION_RESULT_LINKED {
			t.Fatalf("%s: %+v, %v", r.CallID, g, said["header"])
		}
		if l := g.Links[0]; l.Method() != correlation.ByHeader || l.Evidence[0].Name != "X-CID" || l.Evidence[0].Value != "4711" || l.State != correlation.Automatic || l.Confidence != 0 {
			t.Errorf("link %+v", l)
		}
	}
	for _, secret := range []string{"4711", "first@example.com", "5550001"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("%s in the log", secret)
		}
	}
}

// checkLinksChangeNothing: the calls, their findings and the statistics are the
// same with links and without, nothing starts because of one, and nothing
// private of a call is in the log or the metrics.
func checkLinksChangeNothing(t *testing.T, open func(*testing.T) *testDB) {
	at := time.Now().Add(-10 * time.Minute)
	identity := regexp.MustCompile(`"(call_uuid|id|next)": "[^"]*"|"took_ms": \d+|"legs(_more)?": \w+`)
	run := func(enabled bool) (answers map[string]string) {
		db := open(t)
		cfg, path := db.config(t)
		cfg.Correlation.Enabled = enabled
		rt, logs, stop := serve(t, cfg, path)
		defer stop()
		for i := range 6 {
			l := leg{rt, ingest.SourceAgent, "edge-a", "same-" + strconv.Itoa(i) + "@example.com", "X-CID: shared-" + strconv.Itoa(i/2) + "\r\n", 0}
			start := at.Add(time.Duration(i) * time.Second)
			l.sendAt(t, start, "INVITE sip:5550002@example.org SIP/2.0", "1 INVITE", false)
			l.sendAt(t, start.Add(200*time.Millisecond), "SIP/2.0 503 Service Unavailable", "1 INVITE", true)
			l.sendAt(t, start.Add(210*time.Millisecond), "ACK sip:5550002@example.org SIP/2.0", "1 ACK", false)
		}
		eventually(t, "the calls stored", func() bool { return db.sum(t, "1", "call", "true") == 6 })
		want := 0
		if enabled {
			want = 6 // three links, each on the day of both legs
		}
		eventually(t, "the links stored", func() bool { return db.sum(t, "1", "leg_link", "true") == want })
		eventually(t, "the statistics stored", func() bool { return db.sum(t, "count", "minute_aggregate", "true") >= 6 })
		ask := asker(t, rt)
		hours := "from=" + at.Add(-time.Hour).UTC().Format(time.RFC3339) + "&to=" + at.Add(time.Hour).UTC().Format(time.RFC3339)
		answers = map[string]string{}
		// Not the calls in progress: their mean depends on how long each
		// collector was looking.
		for _, path := range []string{"/calls?", "/findings?", "/quality?", "/quality/breakdown?"} {
			var v any
			ask(http.MethodGet, path+hours, http.StatusOK, &v)
			text, err := json.MarshalIndent(v, "", " ")
			if err != nil {
				t.Fatal(err)
			}
			answers[path] = identity.ReplaceAllString(string(text), "")
		}
		if e := rt.Events.Recent(0); len(e) != 0 {
			t.Errorf("events: %+v", e)
		}
		var metrics strings.Builder
		if err := rt.Metrics.WriteText(&metrics); err != nil {
			t.Fatal(err)
		}
		if enabled && !strings.Contains(metrics.String(), `collector_links_total{method="header"} 3`) {
			t.Error("the links are not counted")
		}
		for where, s := range map[string]string{"log": logs.String(), "metrics": metrics.String()} {
			for _, private := range []string{"shared-", "same-", "5550001", "5550002"} {
				if strings.Contains(s, private) {
					t.Errorf("%s in the %s", private, where)
				}
			}
		}
		return answers
	}
	with, without := run(true), run(false)
	for path, a := range without {
		if with[path] != a {
			t.Errorf("%s with links:\n%s\nwithout:\n%s", path, with[path], a)
		}
	}
}

// checkSharedValue: a value that a PBX puts in every call links nothing, and
// what it linked before is taken back, also when only the storage has it.
func checkSharedValue(t *testing.T, db *testDB) {
	cfg, path := db.config(t)
	cfg.Correlation.Window = config.Duration(time.Second)
	rt, logs, stop := serve(t, cfg, path)
	defer stop()
	call := func(i int) leg {
		return leg{rt, ingest.SourceAgent, "edge-a", "shared-" + strconv.Itoa(i) + "@example.com", "X-CID: constant-value\r\n", 0}
	}
	for i := range 3 {
		call(i).start(t)
	}
	eventually(t, "links", func() bool { return rt.Metrics.Counter("collector_links_total", "header").Value() == 2 })
	for i := range 3 {
		call(i).refuse(t)
	}
	eventually(t, "links stored", func() bool { return db.sum(t, "1", "leg_link", "true") == 4 })
	eventually(t, "calls out of the memory", func() bool { return rt.correlator.engine.Stats().Legs == 0 })
	for i := range 70 {
		call(i + 3).start(t)
	}
	eventually(t, "the value set aside", func() bool { return len(eventsOf(rt, observe.EventValueSetAside)) == 1 })
	first := callRef(rt.correlator.engine.SetAside()[0].First)
	states := map[string]int{}
	defer func() {
		if t.Failed() {
			t.Logf("links of the first call: %v", states)
		}
	}()
	eventually(t, "the stored links withdrawn", func() bool {
		clear(states)
		l, err := rt.store.Links(t.Context(), []storage.CallRef{first}, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range l[first.UUID] {
			states[x.State]++
			if s := strings.ReplaceAll(string(x.Evidence), " ", ""); x.State == "withdrawn" && !strings.Contains(s, `"withdrawn":"shared_value"`) {
				t.Fatalf("it does not say why: %s", s)
			}
		}
		return states["automatic"] == 0 && states["withdrawn"] >= 2
	})
	if e := eventsOf(rt, observe.EventValueSetAside)[0]; e.Subject != "X-CID" || strings.Contains(logs.String(), "constant-value") {
		t.Errorf("event %+v\n%s", e, logs.String())
	}
}

// gate is a storage that is slow, or down while it is shut.
type gate struct {
	writeq.CallSink
	open atomic.Bool
}

func (g *gate) Write(ctx context.Context, batch []writeq.Record) error {
	if !g.open.Load() {
		return errors.New("the storage is down")
	}
	time.Sleep(100 * time.Millisecond) //aztarn:allow-sleep stands for a slow storage
	return g.CallSink.Write(ctx, batch)
}

// checkCorrelationWithoutStorage: calls are linked while the storage is down,
// and the links are written after their calls once it is back.
func checkCorrelationWithoutStorage(t *testing.T, db *testDB) {
	cfg, path := db.config(t)
	rt, _, stop := serve(t, cfg, path)
	defer stop()
	g := &gate{CallSink: rt.store}
	rt.Queue.SetSink(g)
	groups := &search.Groups{Memory: rt.correlator.engine, Index: rt.Index, Queue: rt.Queue, Storage: rt.store}
	call := func(i int) leg {
		return leg{rt, ingest.SourceAgent, "edge-a", "down-" + strconv.Itoa(i) + "@example.com", "X-CID: " + strconv.Itoa(i/2) + "\r\n", 0}
	}
	const calls = 20
	for i := range calls {
		call(i).start(t)
	}
	total := rt.Metrics.Counter("collector_links_total", "header")
	eventually(t, "calls linked", func() bool { return total.Value() == calls/2 })
	var ids []writeq.UUID
	for r := range rt.Index.Rows(access.Everything()) {
		id, err := writeq.ParseUUID(r.CallUUID)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	for i := range calls {
		call(i).refuse(t)
	}
	eventually(t, "the calls closed", func() bool { return rt.Index.Part(0).Len() == 0 && rt.Queue.Failing() })
	if n := db.sum(t, "1", "leg_link", "true") + db.sum(t, "1", "call", "true"); n != 0 {
		t.Fatalf("%d rows without a storage", n)
	}
	var waiting []*writeq.CallRecord
	for _, id := range ids {
		if r, _ := rt.Queue.Find(id); r != nil {
			waiting = append(waiting, r)
		}
	}
	if len(waiting) != calls {
		t.Fatalf("%d calls wait to be stored", len(waiting))
	}
	whole := func(name string) {
		t.Helper()
		for _, r := range waiting {
			if g, err := groups.Of(t.Context(), search.RefOf(r), access.Everything()); err != nil || g == nil || len(g.Legs) != 2 {
				t.Errorf("%s: %+v %v", name, g, err)
			}
		}
	}
	whole("while the storage is down")
	g.open.Store(true)
	eventually(t, "calls and links stored", func() bool {
		return db.sum(t, "1", "call", "true") == calls && db.sum(t, "1", "leg_link", "true") == calls
	})
	rt.correlator.engine.Reset()
	whole("from the storage alone")
}

// Requirements: 007/FR-009
func TestCorrelationWithoutStorage(t *testing.T) {
	t.Parallel()
	checkCorrelationWithoutStorage(t, sqliteDB(t))
}

// Requirements: 007/FR-001, 007/FR-009, 007/FR-016
func TestCorrelation(t *testing.T) {
	t.Parallel()
	checkCorrelation(t, sqliteDB(t))
}

// Requirements: 007/FR-010, 007/FR-018, 007/FR-020
func TestLinksChangeNothing(t *testing.T) {
	t.Parallel()
	checkLinksChangeNothing(t, sqliteDB)
}

// Requirements: 007/FR-014
func TestSharedValueIsWithdrawn(t *testing.T) {
	t.Parallel()
	checkSharedValue(t, sqliteDB(t))
}

// Definitions and configuration count for the next message.
//
// Requirements: 007/FR-023, 007/FR-028
func TestCorrelationSettings(t *testing.T) {
	cfg, path := testConfig(t, "")
	rt, err := New(cfg, path, &syncBuf{}, clock.NewFake(time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	header := func() correlation.Outcome { return rt.correlator.Outcomes(assembly.UUID{1})[0] }
	if o := header(); o.Reason != correlation.Pressure {
		t.Errorf("a call that nobody told: %+v", o)
	}
	next := *rt.Definitions.Current().Document()
	if err := json.Unmarshal([]byte(`{"correlation": {"methods": {"header": false}}}`), &next); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Definitions.Change(next.Version, "test", &next, func(_, _ *definitions.Document) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if o := header(); o.Reason != correlation.Disabled {
		t.Errorf("after the change: %+v", o)
	}

	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(old, "correlation: {enabled: false}\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Reload(); err != nil {
		t.Fatal(err)
	}
	rt.correlator.Summary(assembly.Summary{Leg: correlation.Leg{ID: correlation.ID{1}}, At: rt.Clock.Now()})
	if n := rt.correlator.queue.Len(); n != 0 {
		t.Errorf("%d summaries wait", n)
	}
	for _, o := range rt.correlator.Outcomes(assembly.UUID{1}) {
		if o.Result != correlation.NotEvaluated || o.Reason != correlation.Disabled {
			t.Errorf("without correlation: %+v", o)
		}
	}
}
