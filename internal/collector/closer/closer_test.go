// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"bytes"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

var (
	t0    = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	alice = netip.MustParseAddrPort("192.0.2.10:5060")
	bob   = netip.MustParseAddrPort("198.51.100.20:5060")
)

type countAnalyzer struct{ n map[assembly.UUID]int }

func (a *countAnalyzer) Analyze(r *writeq.CallRecord, d *callv1.CallDetail) {
	a.n[assembly.UUID(r.UUID)]++
	r.AnalysisRef = new("analysis-" + r.UUID.String())
	d.Outcomes = append(d.Outcomes, &callv1.RuleOutcome{Rule: "a.rule"})
}

type countCorrelator struct{ close map[string]int }

func (c *countCorrelator) Summary(s assembly.Summary) {
	if s.Phase == assembly.PhaseClose {
		c.close[s.Leg.ID.String()]++
	}
}

type env struct {
	t    *testing.T
	clk  *clock.Fake
	reg  *metrics.Registry
	sh   *assembly.Shard
	cl   *Closer
	late *Late
	an   *countAnalyzer
	corr *countCorrelator

	mu   sync.Mutex
	recs []writeq.Record
}

func newEnv(t *testing.T, lateTotal int) *env {
	e := &env{t: t, clk: clock.NewFake(t0), reg: metrics.New(), an: &countAnalyzer{n: map[assembly.UUID]int{}}, corr: &countCorrelator{close: map[string]int{}}}
	cl, err := New(func(r writeq.Record) {
		e.mu.Lock()
		e.recs = append(e.recs, r)
		e.mu.Unlock()
	}, e.an, e.reg)
	if err != nil {
		t.Fatal(err)
	}
	e.cl = cl
	e.late = cl.NewLate(NewLateLimits(5*time.Minute, lateTotal, 1), e.reg)
	e.sh = assembly.NewShard(0, assembly.Config{DedupWindow: 2 * time.Second, Limits: assembly.Limits{
		ActiveCalls: 10, HopsPerCall: 100, RawBytesPerCall: 1 << 20, FlowsPerCall: 4, RTCPPerCall: 4, DialogsPerCall: 4,
	}}, assembly.Deps{
		Clock: e.clk, Corrector: clockcorr.New(clockcorr.Config{}, nil, e.reg), Flows: ingest.NewFlowIndex(10),
		Index: live.NewIndex(1), Metrics: e.reg, Correlator: e.corr, Late: e.late, Closed: func(c *assembly.Call) { cl.Closed(c) },
	})
	return e
}

type msg struct {
	req        string
	status     int
	cseq       uint32
	cseqMethod string
	branch     string
	toTag      string
	callID     string
	extra      string
}

var reasons = map[int]string{100: "Trying", 180: "Ringing", 200: "OK", 486: "Busy Here"}

func raw(m msg) []byte {
	var b strings.Builder
	if m.req != "" {
		b.WriteString(m.req + " sip:5550002@example.org SIP/2.0\r\n")
	} else {
		b.WriteString("SIP/2.0 " + strconv.Itoa(m.status) + " " + reasons[m.status] + "\r\n")
	}
	method := m.cseqMethod
	if method == "" {
		method = m.req
	}
	callID := m.callID
	if callID == "" {
		callID = "a84b4c76e66710@example.com"
	}
	b.WriteString("Via: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK" + m.branch + "\r\n")
	b.WriteString("From: \"Alice\" <sip:5550001@example.com>;tag=f\r\n")
	b.WriteString("To: <sip:5550002@example.org>")
	if m.toTag != "" {
		b.WriteString(";tag=" + m.toTag)
	}
	b.WriteString("\r\nCall-ID: " + callID + "\r\n")
	b.WriteString("CSeq: " + strconv.Itoa(int(m.cseq)) + " " + method + "\r\n")
	b.WriteString(m.extra)
	b.WriteString("Content-Length: 0\r\n\r\n")
	return []byte(b.String())
}

// send applies a message captured at t0+ms on node edge-a.
func (e *env) send(ms int64, src, dst netip.AddrPort, m msg) []byte {
	e.t.Helper()
	r := raw(m)
	it, err := ingest.NewSIP(ingest.SourceAgent, "edge-a", t0.Add(time.Duration(ms)*time.Millisecond).UnixNano(), src, dst, agentv1.Transport_TRANSPORT_UDP, bytes.Clone(r))
	if err != nil {
		e.t.Fatal(err)
	}
	e.sh.Handle(it)
	return r
}

func (e *env) records() []writeq.Record {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]writeq.Record(nil), e.recs...)
}

// answeredCall sends an answered call ended by a BYE; it returns the raw
// INVITE.
func (e *env) answeredCall(callID string) []byte {
	inv := e.send(0, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", callID: callID})
	e.send(500, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1", callID: callID}) // retransmission
	e.send(1000, bob, alice, msg{status: 180, cseq: 1, cseqMethod: "INVITE", branch: "1", toTag: "t", callID: callID})
	e.send(2000, bob, alice, msg{status: 200, cseq: 1, cseqMethod: "INVITE", branch: "1", toTag: "t", callID: callID})
	e.send(2100, alice, bob, msg{req: "ACK", cseq: 1, branch: "2", toTag: "t", callID: callID})
	e.send(9000, alice, bob, msg{req: "BYE", cseq: 2, branch: "3", toTag: "t", callID: callID, extra: "Reason: Q.850;cause=16;text=\"Normal call clearing\"\r\n"})
	e.send(9100, bob, alice, msg{status: 200, cseq: 2, cseqMethod: "BYE", branch: "3", toTag: "t", callID: callID})
	return inv
}

// Requirements: 002/FR-016, 002/FR-021
func TestRecord(t *testing.T) {
	e := newEnv(t, 100)
	inv := e.answeredCall("")
	e.sh.CloseAll(assembly.CloseBye, e.clk.Now())
	recs := e.records()
	if len(recs) != 1 {
		t.Fatalf("%d records", len(recs))
	}
	r := recs[0].(*writeq.CallRecord)
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	if r.CallID != "a84b4c76e66710@example.com" || r.Partial || r.CloseReason != assembly.CloseBye ||
		str(r.Caller) != "5550001" || str(r.Callee) != "5550002" || str(r.FromURI) != "sip:5550001@example.com" ||
		len(r.Nodes) != 1 || r.Hops != 7 || r.Retransmissions != 1 || str(r.Outcome) != "answered" ||
		r.ReleaseStatus != nil || str(r.ReleaseReason) == "<nil>" || r.Q850Cause == nil || *r.Q850Cause != 16 ||
		r.Flows != 0 || !r.FirstAt.Equal(t0) || !r.LastAt.Equal(t0.Add(9100*time.Millisecond)) ||
		str(r.AnalysisRef) != "analysis-"+r.UUID.String() {
		t.Errorf("summary %+v: outcome %s reason %s analysis %s", r, str(r.Outcome), str(r.ReleaseReason), str(r.AnalysisRef))
	}
	if len(r.Corrections) != 1 || r.Corrections[0].Node != "edge-a" || r.Corrections[0].Source != "none" {
		t.Errorf("corrections %+v", r.Corrections)
	}
	d, err := calldetail.DecodeDetail(calldetail.Block{DictID: r.DetailDictID, Data: r.Detail})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.GetOutcomes()) != 1 {
		t.Error("the detail was encoded before the analysis")
	}
	if !bytes.Equal(d.GetCallUuid(), r.UUID[:]) || len(d.GetHops()) != 7 || d.GetPartial() {
		t.Fatalf("detail %v", d)
	}
	h := d.GetHops()[0]
	o := h.GetObservations()[0]
	if !bytes.Equal(o.GetRaw(), inv) || h.GetKey().GetMethod() != "INVITE" || h.GetKey().Status != nil || h.GetSeq() != 1 {
		t.Errorf("first hop %v", h)
	}
	// Unknown values are absent: no usable offset gives no correction.
	if o.Correction != nil || !h.GetUncorrected() || o.GetSrc().GetPort() != 5060 || o.GetCaptureNs() != t0.UnixNano() {
		t.Errorf("observation %v", o)
	}
	if d.GetHops()[2].GetKey().GetStatus() != 180 || d.GetHops()[2].GetKey().Method != nil {
		t.Errorf("response key %v", d.GetHops()[2].GetKey())
	}
	if len(d.GetCorrections()) != 1 || d.GetCorrections()[0].GetSource() != callv1.CorrectionSource_CORRECTION_SOURCE_NONE {
		t.Errorf("detail corrections %v", d.GetCorrections())
	}
	if e.an.n[assembly.UUID(r.UUID)] != 1 || e.corr.close[r.UUID.String()] != 1 {
		t.Errorf("analyzer %d, correlator close %d", e.an.n[assembly.UUID(r.UUID)], e.corr.close[r.UUID.String()])
	}
}

// Requirements: 007/FR-016
func TestRecordOfCorrelation(t *testing.T) {
	e := newEnv(t, 100)
	var asked []assembly.UUID
	e.cl.SetOutcomes(func(id assembly.UUID) []correlation.Outcome {
		asked = append(asked, id)
		return []correlation.Outcome{
			{Method: correlation.ByHeader, Result: correlation.Linked},
			{Method: correlation.ByReplaces, Result: correlation.None},
			{Method: correlation.BySimilarity, Result: correlation.NotEvaluated, Reason: correlation.Disabled},
		}
	})
	e.answeredCall("")
	e.sh.CloseAll(assembly.CloseBye, e.clk.Now())
	r := e.records()[0].(*writeq.CallRecord)
	d, err := calldetail.DecodeDetail(calldetail.Block{DictID: r.DetailDictID, Data: r.Detail})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range d.GetCorrelation() {
		got = append(got, o.GetMethod()+" "+o.GetResult().String()+" "+o.GetReason())
	}
	want := []string{"header CORRELATION_RESULT_LINKED ", "replaces CORRELATION_RESULT_NONE ", "similarity CORRELATION_RESULT_NOT_EVALUATED disabled"}
	if !slices.Equal(got, want) || !slices.Equal(asked, []assembly.UUID{assembly.UUID(r.UUID)}) {
		t.Errorf("%q of %v", got, asked)
	}
}

// Requirements: 002/FR-016
func TestRecordFailed(t *testing.T) {
	e := newEnv(t, 100)
	e.send(0, alice, bob, msg{req: "INVITE", cseq: 1, branch: "1"})
	e.send(800, bob, alice, msg{status: 486, cseq: 1, cseqMethod: "INVITE", branch: "1", toTag: "t"})
	e.sh.CloseAll(assembly.CloseFailureResponse, e.clk.Now())
	r := e.records()[0].(*writeq.CallRecord)
	if r.Outcome == nil || *r.Outcome != "486" || r.ReleaseStatus == nil || *r.ReleaseStatus != 486 ||
		r.ReleaseReason != nil || r.Q850Cause != nil || r.Overflow != nil {
		t.Errorf("summary %+v", r)
	}
}

// Requirements: 002/FR-016
func TestQ850(t *testing.T) {
	for in, want := range map[string]int{
		"Q.850;cause=16":                    16,
		`SIP;cause=480, Q.850 ; cause = 19`: 19,
		`q.850;text="x";cause="41"`:         41,
		"SIP;cause=487":                     -1,
		"Q.850;cause=900":                   -1,
		"":                                  -1,
	} {
		got := q850(in)
		if (got == nil) != (want < 0) || got != nil && *got != want {
			t.Errorf("%q: %v, want %d", in, got, want)
		}
	}
}
