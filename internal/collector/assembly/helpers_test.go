// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

var t0 = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

const ms = int64(time.Millisecond)

var (
	alice = netip.MustParseAddrPort("192.0.2.10:5060")
	proxy = netip.MustParseAddrPort("198.51.100.1:5060")
	bob   = netip.MustParseAddrPort("203.0.113.20:5060")
)

// msg describes one SIP message of a test.
type msg struct {
	req        string // method, or "" for a response
	status     int
	cseq       uint32
	cseqMethod string
	branch     string
	fromTag    string
	toTag      string
	sdp        string // "addr:port" of an audio stream, or ""
	callID     string
	extra      string // further header lines, each ending in CRLF
}

func (m msg) raw() []byte {
	callID := m.callID
	if callID == "" {
		callID = "a84b4c76e66710@example.com"
	}
	cm := m.cseqMethod
	if cm == "" {
		cm = m.req
	}
	var b strings.Builder
	if m.req != "" {
		fmt.Fprintf(&b, "%s sip:5550002@example.org SIP/2.0\r\n", m.req)
	} else {
		fmt.Fprintf(&b, "SIP/2.0 %d %s\r\n", m.status, phrase(m.status))
	}
	fmt.Fprintf(&b, "Via: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK%s\r\n", m.branch)
	b.WriteString("Max-Forwards: 70\r\n")
	b.WriteString(m.extra)
	fmt.Fprintf(&b, "From: <sip:5550001@example.com>;tag=%s\r\n", m.fromTag)
	if m.toTag != "" {
		fmt.Fprintf(&b, "To: <sip:5550002@example.org>;tag=%s\r\n", m.toTag)
	} else {
		b.WriteString("To: <sip:5550002@example.org>\r\n")
	}
	fmt.Fprintf(&b, "Call-ID: %s\r\nCSeq: %d %s\r\n", callID, m.cseq, cm)
	body := ""
	if m.sdp != "" {
		ap := netip.MustParseAddrPort(m.sdp)
		body = fmt.Sprintf("v=0\r\no=- 1 1 IN IP4 %[1]s\r\ns=-\r\nc=IN IP4 %[1]s\r\nt=0 0\r\nm=audio %[2]d RTP/AVP 0\r\n", ap.Addr(), ap.Port())
		b.WriteString("Content-Type: application/sdp\r\n")
	}
	fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n%s", len(body), body)
	return []byte(b.String())
}

func phrase(s int) string {
	switch s {
	case 100:
		return "Trying"
	case 180:
		return "Ringing"
	case 183:
		return "Session Progress"
	case 200:
		return "OK"
	case 302:
		return "Moved Temporarily"
	case 401:
		return "Unauthorized"
	case 486:
		return "Busy Here"
	case 487:
		return "Request Terminated"
	}
	return "Status"
}

// env is a shard with its dependencies.
type env struct {
	t     testing.TB
	clk   *clock.Fake
	corr  *clockcorr.Corrector
	flows *ingest.FlowIndex
	index *live.Index
	hub   *live.Hub
	reg   *metrics.Registry
	sh    *Shard
	sub   *live.Subscription
	sums  *recCorrelator
	arr   uint64
}

type recCorrelator struct{ got []Summary }

func (r *recCorrelator) Summary(s Summary) { r.got = append(r.got, s) }

func limits() Limits {
	return Limits{ActiveCalls: 100, HopsPerCall: 1000, RawBytesPerCall: 1 << 20, FlowsPerCall: 32, RTCPPerCall: 1000, DialogsPerCall: 16}
}

func newEnv(t testing.TB) *env {
	e := &env{t: t, clk: clock.NewFake(t0), reg: metrics.New(), sums: &recCorrelator{}}
	e.corr = clockcorr.New(clockcorr.Config{OffsetThreshold: 50 * time.Millisecond, StepThreshold: 50 * time.Millisecond, MinConfidence: 0.3}, nil, e.reg)
	e.flows = ingest.NewFlowIndex(1000)
	e.index = live.NewIndex(1)
	e.hub = live.NewHub(10, 1024, e.index, e.reg, e.clk.Now)
	e.sh = NewShard(0, Config{DedupWindow: 2 * time.Second, Limits: limits()}, Deps{
		Clock: e.clk, Corrector: e.corr, Flows: e.flows, Index: e.index, Hub: e.hub, Correlator: e.sums, Metrics: e.reg,
	})
	e.sub, _ = e.hub.Subscribe(nil, access.Everything())
	return e
}

// send feeds m as seen on node at t ms after t0 (node clock) from src to dst.
func (e *env) send(node string, tms int64, src, dst netip.AddrPort, m msg) {
	e.t.Helper()
	it, err := ingest.NewSIP(ingest.SourceAgent, node, t0.UnixNano()+tms*ms, src, dst, agentv1.Transport_TRANSPORT_UDP, m.raw())
	if err != nil {
		e.t.Fatal(err)
	}
	e.arr++
	it.Arrival = e.arr
	e.sh.Handle(it)
}

func (e *env) call() *Call {
	e.t.Helper()
	cs := e.sh.Calls()
	if len(cs) != 1 {
		e.t.Fatalf("%d calls", len(cs))
	}
	return cs[0]
}

func (e *env) events() []live.Delivery {
	var out []live.Delivery
	for {
		select {
		case ev := <-e.sub.C:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func (e *env) drops(reason string) uint64 {
	return e.reg.Counter("collector_drops_total", reason).Value()
}
