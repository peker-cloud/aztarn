// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package aggregate

import (
	"fmt"
	mrand "math/rand/v2"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

var (
	m0   = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	src1 = netip.MustParseAddr("192.0.2.10")
)

type fixture struct {
	a    *Aggregator
	reg  *metrics.Registry
	rows []writeq.AggregateRow
	n    int // pushes
}

func newFixture(keyCap int) *fixture {
	f := &fixture{reg: metrics.New()}
	f.a = New(func(r writeq.Record) {
		f.n++
		f.rows = append(f.rows, r.(*writeq.AggregateRows).Rows...)
	}, keyCap, clock.NewFake(m0), f.reg)
	return f
}

func (f *fixture) take() []writeq.AggregateRow {
	r := f.rows
	f.rows = nil
	return r
}

// Requirements: 002/FR-013, 002/FR-017
func TestFlushTiming(t *testing.T) {
	f := newFixture(100)
	f.a.Add(m0.Add(5*time.Second), "edge-a", src1, KindMethod, "OPTIONS", 3)
	f.a.Add(m0.Add(59*time.Second), "edge-a", src1, KindMethod, "OPTIONS", 2)
	f.a.Add(m0.Add(61*time.Second), "edge-a", src1, KindMethod, "OPTIONS", 1)
	f.a.Flush(m0.Add(time.Minute + FlushDelay - time.Second))
	if rows := f.take(); len(rows) != 0 {
		t.Fatalf("minute flushed early: %+v", rows)
	}
	f.a.Flush(m0.Add(time.Minute + FlushDelay))
	rows := f.take()
	if len(rows) != 1 || rows[0].Count != 5 || !rows[0].Minute.Equal(m0) || rows[0].Correction || rows[0].Node != "edge-a" || rows[0].SourceAddr != "192.0.2.10" || rows[0].Kind != KindMethod || rows[0].Name != "OPTIONS" {
		t.Fatalf("first minute: %+v", rows)
	}
	// A late contribution to the flushed minute is a correction row with
	// a new row ID; the next minute flushes on time.
	f.a.Add(m0.Add(30*time.Second), "edge-a", src1, KindMethod, "OPTIONS", 4)
	f.a.Flush(m0.Add(2*time.Minute + FlushDelay))
	rows = f.take()
	if len(rows) != 2 || !rows[0].Minute.Equal(m0) || !rows[0].Correction || rows[0].Count != 4 || rows[1].Count != 1 || rows[1].Correction {
		t.Fatalf("correction: %+v", rows)
	}
	if rows[0].RowID == "" || rows[0].RowID == rows[1].RowID {
		t.Error("row IDs")
	}
	f.a.Flush(m0.Add(3 * time.Minute))
	if f.n != 2 {
		t.Errorf("%d pushes; an empty flush pushes nothing", f.n)
	}
	// Stop writes open minutes too.
	f.a.Add(m0.Add(10*time.Minute), "edge-a", src1, KindOutcome, assembly.OutcomeAnswered, 1)
	f.a.FlushAll(m0.Add(10 * time.Minute))
	if rows := f.take(); len(rows) != 1 || rows[0].Kind != KindOutcome {
		t.Errorf("flush all: %+v", rows)
	}
}

// Requirements: 002/FR-013, 002/FR-017
func TestKeysAndNames(t *testing.T) {
	for _, k := range []string{KindMethod, KindOutcome} {
		if _, err := ParseKind(k); err != nil {
			t.Error(err)
		}
	}
	if _, err := ParseKind("calls"); err == nil {
		t.Error("unknown kind accepted")
	}
	f := newFixture(3)
	long := strings.Repeat("X", 40)
	for i, nm := range []string{"OPTIONS", "REGISTER", long, "NOTIFY", "MESSAGE"} {
		f.a.Add(m0.Add(time.Duration(i)*time.Second), "edge-a", src1, KindMethod, nm, 1)
	}
	f.a.FlushAll(m0.Add(2 * time.Minute))
	rows := f.take()
	got := map[string]uint64{}
	for _, r := range rows {
		if len(r.Name) > MaxName {
			t.Errorf("name of %d bytes", len(r.Name))
		}
		got[r.Node+"/"+r.Name] = r.Count
	}
	if len(rows) != 4 || got["other/other"] != 2 || got["edge-a/"+long[:MaxName]] != 1 {
		t.Errorf("rows %v", got)
	}
	if n := f.reg.Counter("collector_drops_total", ReasonKeysCap).Value(); n != 2 {
		t.Errorf("%d folded contributions counted", n)
	}
}

// Agent non-INVITE rows and HEP non-INVITE messages are counted; HEP
// in-dialog requests and their responses join their call instead, and
// closed calls count their outcome.
//
// Requirements: 002/FR-013, 002/FR-017
func TestInputs(t *testing.T) {
	f := newFixture(100)
	clk := clock.NewFake(m0)
	reg := metrics.New()
	idx := live.NewIndex(1)
	sh := assembly.NewShard(0, assembly.Config{DedupWindow: 2 * time.Second, Limits: assembly.Limits{
		ActiveCalls: 10, HopsPerCall: 100, RawBytesPerCall: 1 << 20, FlowsPerCall: 4, RTCPPerCall: 4, DialogsPerCall: 4,
	}}, assembly.Deps{
		Clock: clk, Corrector: clockcorr.New(clockcorr.Config{}, nil, reg), Flows: ingest.NewFlowIndex(10), Index: idx, Metrics: reg,
		NonInvite: f.a.Item, Closed: f.a.Call,
	})
	from, to := netip.MustParseAddrPort("192.0.2.10:5060"), netip.MustParseAddrPort("198.51.100.20:5060")
	send := func(req string, status int, cseqMethod, toTag string) {
		t.Helper()
		first := "SIP/2.0 200 OK"
		if req != "" {
			first = req + " sip:5550002@example.org SIP/2.0"
		} else if status != 200 {
			first = "SIP/2.0 " + map[int]string{404: "404 Not Found", 180: "180 Ringing"}[status]
		}
		if cseqMethod == "" {
			cseqMethod = req
		}
		raw := first + "\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK" + cseqMethod + "\r\nFrom: <sip:5550001@example.com>;tag=f\r\nTo: <sip:5550002@example.org>"
		if toTag != "" {
			raw += ";tag=" + toTag
		}
		raw += "\r\nCall-ID: " + cseqMethod + "-call@example.com\r\nCSeq: 1 " + cseqMethod + "\r\nContent-Length: 0\r\n\r\n"
		if cseqMethod == "BYE" || cseqMethod == "ACK" {
			raw = strings.Replace(raw, cseqMethod+"-call", "INVITE-call", 1)
		}
		it, err := ingest.NewSIP(ingest.SourceHEP, "edge-proxy/1", m0.Add(time.Second).UnixNano(), from, to, agentv1.Transport_TRANSPORT_UDP, []byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		sh.Handle(it)
	}
	send("OPTIONS", 0, "", "")
	send("", 404, "OPTIONS", "x")
	send("REGISTER", 0, "", "")
	send("INVITE", 0, "", "")
	send("", 200, "INVITE", "t")
	send("ACK", 0, "", "t")
	send("BYE", 0, "", "t")
	send("", 200, "BYE", "t")
	sh.Handle(ingest.FromNonInvite("edge-a", &agentv1.NonInviteRow{SourceIp: src1.AsSlice(), MethodOrClass: "SUBSCRIBE", Count: 7, FirstAtNs: m0.Add(2 * time.Second).UnixNano()}))
	if sh.Len() != 1 || len(sh.Calls()[0].Hops) != 5 {
		t.Fatalf("%d calls", sh.Len())
	}
	sh.CloseAll(assembly.CloseShutdown, clk.Now())
	f.a.FlushAll(m0.Add(2 * time.Minute))
	got := map[string]uint64{}
	for _, r := range f.take() {
		got[r.Node+" "+r.Kind+" "+r.Name] = r.Count
	}
	want := map[string]uint64{
		"edge-proxy/1 method OPTIONS": 1, "edge-proxy/1 method 4xx": 1, "edge-proxy/1 method REGISTER": 1,
		"edge-a method SUBSCRIBE": 7, "edge-proxy/1 outcome answered": 1,
	}
	if len(got) != len(want) {
		t.Errorf("rows %v", got)
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("%s: %d, want %d (rows %v)", k, got[k], n, got)
		}
	}
}

// Requirements: 005/FR-010, 005/FR-022
func TestPending(t *testing.T) {
	f := newFixture(100)
	f.a.Add(m0, "edge-a", src1, KindOutcome, "answered", 1)
	f.a.Add(m0, "edge-a", src1, KindMethod, "OPTIONS", 7)
	f.a.Flush(m0.Add(time.Minute + FlushDelay))
	f.a.Add(m0, "edge-a", src1, KindOutcome, "failed", 2) // late
	f.a.Add(m0.Add(time.Minute), "edge-b", src1, KindOutcome, "answered", 4)
	edge, err := access.Nodes("edge-a")
	if err != nil {
		t.Fatal(err)
	}
	for want, scope := range map[uint64]access.Scope{6: access.Everything(), 2: edge} {
		n := uint64(0)
		f.a.Pending(scope, func(_ time.Time, _ string, x uint64) { n += x })
		if n != want {
			t.Errorf("%d calls, want %d", n, want)
		}
	}
}

// A minute of 50 calls per second between 200 sources and trunks of 20
// tenants, where each source reaches three outgoing trunks: how many more rows
// the names make (008 R-09). There is never more than one for each call.
//
// Requirements: 008/FR-009, 008/FR-021
func TestRowsOfTenants(t *testing.T) {
	const calls, sources, trunks, tenants, reached = 3000, 200, 50, 20, 3
	begin := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	count := func(named bool) (rows, total uint64) {
		a := New(func(r writeq.Record) {
			for _, x := range r.(*writeq.AggregateRows).Rows {
				rows, total = rows+1, total+x.Count
			}
		}, 0, clock.NewFake(begin), nil)
		random := mrand.New(mrand.NewPCG(1, 2))
		for i := range calls {
			source := random.IntN(sources)
			in, out := source%trunks, (source+1+random.IntN(reached))%trunks
			c := &assembly.Call{FirstNS: begin.Add(time.Duration(i) * time.Minute / calls).UnixNano(), Nodes: []string{fmt.Sprint(source % 10)}}
			if random.IntN(10) < 6 {
				c.AnsweredNS = c.FirstNS + 1
			}
			c.Src = netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 0, 2, byte(source)}), 5060)
			of := assembly.Named{}
			if named {
				of.TrunkIn, of.TrunkOut = fmt.Sprint("trunk-", in), fmt.Sprint("trunk-", out)
				of.Tenant, of.TenantOut = fmt.Sprint("tenant-", in%tenants), fmt.Sprint("tenant-", out%tenants)
			}
			a.ended(c, of)
		}
		a.FlushAll(begin.Add(time.Hour))
		return rows, total
	}
	before, n := count(false)
	after, m := count(true)
	t.Logf("%d rows for %d calls, and %d with their tenants and trunks", before, calls, after)
	if n != calls || m != calls {
		t.Errorf("%d and %d calls counted, want %d", n, m, calls)
	}
	if after <= before || after > reached*before || after > calls {
		t.Errorf("%d rows, and %d without the names", after, before)
	}
}
