// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package noninvite_test

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/noninvite"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
)

var t0 = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

type fixture struct {
	*noninvite.Tracker
	t    *testing.T
	clk  *clock.Fake
	reg  *metrics.Registry
	recs []*writeq.NonInviteTx
	on   bool
	max  int
}

func newFixture(t *testing.T) *fixture {
	x := &fixture{t: t, clk: clock.NewFake(t0), reg: metrics.New(), on: true, max: 1_000_000}
	cl, err := closer.New(func(r writeq.Record) { x.recs = append(x.recs, r.(*writeq.NonInviteTx)) }, nil, x.reg)
	if err != nil {
		t.Fatal(err)
	}
	correct := func(_ string, ns int64) (int64, clockcorr.Record) { return ns + int64(time.Second), clockcorr.Record{} }
	x.Tracker = noninvite.New(func() bool { return x.on }, noninvite.NewQuota(func() int { return x.max }, x.clk),
		func(tx *noninvite.Transaction) { cl.Transaction(tx, x.clk.Now(), correct) }, x.clk, x.reg)
	return x
}

func (x *fixture) drops(reason string) uint64 {
	return x.reg.Counter("collector_drops_total", reason).Value()
}

// send gives the tracker a message; line is a method or a response line.
func (x *fixture) send(src ingest.Source, node, id, line, cseq string) {
	x.t.Helper()
	a, b := netip.MustParseAddrPort("192.0.2.10:5060"), netip.MustParseAddrPort("198.51.100.20:5060")
	if !strings.Contains(line, " ") {
		line += " sip:example.org SIP/2.0"
	} else {
		a, b = b, a
	}
	raw := line + "\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK-" + id + "\r\nFrom: <sip:5550001@example.com>;tag=f\r\nTo: <sip:5550002@example.org>\r\nCall-ID: " + id + "@example.com\r\nCSeq: " + cseq + "\r\nContent-Length: 0\r\n\r\n"
	it, err := ingest.NewSIP(src, node, x.clk.Now().UnixNano(), a, b, agentv1.Transport_TRANSPORT_UDP, []byte(raw))
	if err != nil {
		x.t.Fatal(err)
	}
	x.Item(it)
}

func (x *fixture) hep(id, line string) {
	x.t.Helper()
	x.send(ingest.SourceHEP, "hep-a", id, line, "1 REGISTER")
}

// Requirements: 003/FR-026
func TestJoined(t *testing.T) {
	x := newFixture(t)
	x.hep("a", "REGISTER")
	x.clk.Advance(time.Second)
	x.hep("a", "REGISTER")
	x.hep("a", "SIP/2.0 100 Trying")
	x.send(ingest.SourceHEP, "hep-b", "a", "REGISTER", "1 REGISTER") // another node saw it too
	if len(x.recs) != 0 || x.Len() != 2 {
		t.Fatalf("%d records before the final response, %d open", len(x.recs), x.Len())
	}
	x.clk.Advance(time.Second)
	x.hep("a", "SIP/2.0 401 Unauthorized")
	if len(x.recs) != 1 {
		t.Fatalf("%d records", len(x.recs))
	}
	r := x.recs[0]
	if r.Method != "REGISTER" || r.Node != "hep-a" || *r.FinalStatus != 401 || r.Messages != 4 || !r.StartAt.Equal(t0.Add(time.Second)) || !r.EndAt.Equal(t0.Add(3*time.Second)) ||
		r.Day != storage.DateOf(t0) || r.Src.String() != "192.0.2.10:5060" || *r.FromURI != "sip:5550001@example.com" || *r.ToURI != "sip:5550002@example.org" {
		t.Errorf("record %+v", r)
	}
	d, err := calldetail.DecodeDetail(calldetail.Block{Data: r.Detail, DictID: r.DetailDictID})
	if err != nil || len(d.Hops) != 4 || d.Hops[3].Key.GetStatus() != 401 || !strings.HasPrefix(string(d.Hops[0].Observations[0].Raw), "REGISTER sip:example.org") ||
		d.Hops[3].Observations[0].CaptureNs != t0.Add(2*time.Second).UnixNano() {
		t.Errorf("messages %v %v", d, err)
	}
	// What is repeated after the end is not another transaction, the next
	// request is.
	x.hep("a", "REGISTER")
	x.hep("a", "SIP/2.0 401 Unauthorized")
	x.send(ingest.SourceHEP, "hep-a", "a", "REGISTER", "2 REGISTER")
	x.send(ingest.SourceHEP, "hep-a", "a", "SIP/2.0 200 OK", "2 REGISTER")
	if len(x.recs) != 2 || *x.recs[1].FinalStatus != 200 || x.recs[1].UUID == r.UUID {
		t.Errorf("%d records", len(x.recs))
	}
}

// Requirements: 003/FR-026
func TestWithoutFinalResponse(t *testing.T) {
	x := newFixture(t)
	x.hep("a", "REGISTER")
	x.hep("a", "SIP/2.0 100 Trying")
	x.clk.Advance(noninvite.Timeout - time.Second)
	x.hep("b", "REGISTER")
	x.Expire(x.clk.Now())
	if len(x.recs) != 0 {
		t.Fatal("ended before 32 s")
	}
	x.clk.Advance(time.Second)
	x.Expire(x.clk.Now())
	if len(x.recs) != 1 || x.recs[0].EndAt != nil || x.recs[0].FinalStatus != nil || x.recs[0].Messages != 2 || x.Len() != 1 {
		t.Fatalf("%+v", x.recs)
	}
	x.hep("a", "SIP/2.0 200 OK") // too late: it has no request
	x.Flush()
	if len(x.recs) != 2 || x.Len() != 0 {
		t.Errorf("%d records after the stop", len(x.recs))
	}
}

// Agents send counts; an ACK has no response; nothing is kept while the
// key is off.
//
// Requirements: 003/FR-026
func TestNotTracked(t *testing.T) {
	x := newFixture(t)
	x.Item(ingest.FromNonInvite("edge-a", &agentv1.NonInviteRow{MethodOrClass: "OPTIONS", Count: 9}))
	x.send(ingest.SourceAgent, "edge-a", "a", "OPTIONS", "1 OPTIONS")
	x.send(ingest.SourceHEP, "hep-a", "b", "ACK", "1 ACK")
	x.hep("c", "SIP/2.0 200 OK")
	x.on = false
	x.hep("d", "REGISTER")
	x.on = true
	x.hep("e", "REGISTER")
	x.on = false
	x.hep("e", "SIP/2.0 200 OK") // it was open: it ends as usual
	x.Flush()
	if len(x.recs) != 1 {
		t.Errorf("%d records, want 1", len(x.recs))
	}
}

// Requirements: 003/FR-026
func TestLimits(t *testing.T) {
	x := newFixture(t)
	for i := range noninvite.MaxOpen + 5 {
		x.hep(fmt.Sprint("r", i), "REGISTER")
	}
	if x.Len() != noninvite.MaxOpen || x.drops("non_invite_tx_cap") != 5 {
		t.Errorf("%d open, %d dropped", x.Len(), x.drops("non_invite_tx_cap"))
	}

	x = newFixture(t)
	x.max = 2
	for i := range 3 {
		x.hep(fmt.Sprint("r", i), "REGISTER")
		x.hep(fmt.Sprint("r", i), "SIP/2.0 200 OK")
	}
	if len(x.recs) != 2 || x.drops("non_invite_tx_day_cap") != 1 {
		t.Errorf("%d stored, %d dropped", len(x.recs), x.drops("non_invite_tx_day_cap"))
	}
	x.clk.AdvanceTo(t0.Add(12 * time.Hour))
	x.hep("tomorrow", "REGISTER")
	x.hep("tomorrow", "SIP/2.0 200 OK")
	if len(x.recs) != 3 {
		t.Error("the limit does not begin again with the day")
	}

	// A repeated request is counted, and kept up to a limit; the final
	// response is always kept.
	x = newFixture(t)
	for range 100 {
		x.hep("a", "REGISTER")
	}
	x.hep("a", "SIP/2.0 200 OK")
	r := x.recs[0]
	d, err := calldetail.DecodeDetail(calldetail.Block{Data: r.Detail, DictID: r.DetailDictID})
	if err != nil || r.Messages != 101 || len(d.Hops) != noninvite.MaxMessages || d.Hops[len(d.Hops)-1].Key.GetStatus() != 200 {
		t.Errorf("%d messages, %d kept, %v", r.Messages, len(d.GetHops()), err)
	}
}
