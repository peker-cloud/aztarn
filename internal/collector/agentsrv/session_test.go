// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agentsrv

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	cpki "github.com/peker-cloud/aztarn/internal/collector/pki"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

func wantReject(t *testing.T, f *agentv1.Frame, code errcode.Code) {
	t.Helper()
	if r := f.GetReject(); r == nil || r.GetCode() != code.ID() {
		t.Fatalf("got %v, want Reject %s", f, code.ID())
	}
}

func ackOf(t *testing.T, f *agentv1.Frame) uint64 {
	t.Helper()
	if f.GetAck() == nil {
		t.Fatalf("got %v, want Ack", f)
	}
	return f.GetAck().GetUpToSeq()
}

// Requirements: 007/FR-015
func TestAddressesOfANode(t *testing.T) {
	got := make(chan []netip.Addr, 2)
	f := start(t, 10, func(s *Server) {
		s.d.Addresses = func(node string, a []netip.Addr) { got <- append(a, netip.MustParseAddr("192.0.2.255")) }
	})
	cr := f.enrolled(t, "edge-a")
	f.connect(t, cr, "an earlier version")
	if a := <-got; len(a) != 1 {
		t.Errorf("without addresses: %v", a)
	}
	c := f.dial(t, cr)
	h := hello(cr.NodeID, "b")
	h.GetHello().Addresses = [][]byte{{192, 0, 2, 50}, {127, 0, 0, 1}, {1, 2}, netip.MustParseAddr("2001:db8::50").AsSlice(), netip.MustParseAddr("::ffff:192.0.2.51").AsSlice()}
	for range 200 {
		h.GetHello().Addresses = append(h.GetHello().Addresses, []byte{192, 0, 2, 1})
	}
	c.send(h)
	if c.recv().GetHelloAck() == nil {
		t.Fatal("no answer")
	}
	a := <-got
	if len(a) != transport.MaxAddresses-2+1 || a[0].String() != "192.0.2.50" || a[1].String() != "2001:db8::50" || a[2].String() != "192.0.2.51" {
		t.Errorf("%d: %v", len(a), a)
	}
}

// Requirements: 002/FR-024, 002/FR-001
func TestHello(t *testing.T) {
	f := start(t, 10, func(s *Server) { s.HelloTimeout = 200 * time.Millisecond })
	cr := f.enrolled(t, "edge")

	a, ack := f.connect(t, cr, "boot-1")
	if ack.GetProtocolVersion() != 1 || ack.GetResumeFromSeq() != 0 || time.Since(time.Unix(0, ack.GetServerTimeNs())) > time.Minute {
		t.Errorf("HelloAck %v", ack)
	}
	st, _ := f.deps.Nodes.Get(cr.NodeID)
	if st.Connection != nodes.Connected || st.ProtocolVersion != 1 || st.Capabilities == nil || !st.Capabilities.Live {
		t.Errorf("status %+v", st)
	}
	a.c.Close()

	b := f.dial(t, cr)
	b.send(hello("someone-else", "boot-1"))
	wantReject(t, b.recv(), errcode.AgentCertRevoked)

	c := f.dial(t, cr)
	c.send(hello(cr.NodeID, "boot-1", 2, 3))
	wantReject(t, c.recv(), errcode.AgentNoCommonVersion)

	// No Hello in time: closed.
	d := f.dial(t, cr)
	if !d.closed(5 * time.Second) {
		t.Error("no Hello: still open")
	}
	m := f.deps.Metrics
	if m.Counter("collector_agent_handshake_refused_total", RefusedNodeMismatch).Value() != 1 || m.Counter("collector_agent_handshake_refused_total", RefusedVersion).Value() != 1 {
		t.Error("refusals not counted")
	}
}

// Requirements: 002/FR-004, 002/FR-024
func TestBatchesResumeAndDuplicates(t *testing.T) {
	f := start(t, 10)
	cr := f.enrolled(t, "edge")
	a, _ := f.connect(t, cr, "boot-1")
	for _, seq := range []uint64{1, 2, 5} { // 3 and 4 dropped by the agent: a gap is accepted
		a.send(envelope(sipBatch(cr.NodeID, "boot-1", seq)))
		if got := ackOf(t, a.recv()); got != seq {
			t.Fatalf("ack %d for %d", got, seq)
		}
	}
	a.send(envelope(sipBatch(cr.NodeID, "boot-1", 2))) // a resent batch
	if ackOf(t, a.recv()) != 2 || f.router.count() != 3 {
		t.Errorf("duplicate applied: %d items", f.router.count())
	}
	a.c.Close()

	// Same boot: resume after the last applied batch; it survives a restart of the store.
	_ = f.deps.Store.Flush()
	b, ack := f.connect(t, cr, "boot-1")
	if ack.GetResumeFromSeq() != 6 {
		t.Errorf("resume %d", ack.GetResumeFromSeq())
	}
	b.send(envelope(sipBatch(cr.NodeID, "boot-1", 5)))
	if ackOf(t, b.recv()) != 5 || f.router.count() != 3 {
		t.Error("batch applied twice after reconnecting")
	}
	b.c.Close()

	// New boot: from the beginning.
	c, ack := f.connect(t, cr, "boot-2")
	if ack.GetResumeFromSeq() != 0 {
		t.Errorf("new boot resume %d", ack.GetResumeFromSeq())
	}
	c.send(envelope(sipBatch(cr.NodeID, "boot-2", 1)))
	if ackOf(t, c.recv()) != 1 || f.router.count() != 4 {
		t.Error("new boot batch not applied")
	}
	// A batch of another boot or node is refused.
	c.send(envelope(sipBatch(cr.NodeID, "boot-1", 2)))
	wantReject(t, c.recv(), errcode.AgentBadFrame)
}

// When a node lost data is known on the collector's clock: batches missing
// between two that arrived, streams without room, and what the kernel
// dropped. Packets that were not RTP are not missing media.
//
// Requirements: 006/FR-025
func TestBatchDrops(t *testing.T) {
	f := start(t, 10)
	cr := f.enrolled(t, "edge")
	a, _ := f.connect(t, cr, "boot-1")
	base := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC).UnixNano()
	at := func(s int64) int64 { return base + s*int64(time.Second) }
	off, probe := int64(-2_000_000_000), at(0)
	send := func(seq uint64, from int64, fill func(*agentv1.Batch)) {
		b := sipBatch(cr.NodeID, "boot-1", seq)
		b.WindowStartNs, b.WindowEndNs = at(from), at(from+1)
		if fill != nil {
			fill(b)
		}
		a.send(envelope(b))
		ackOf(t, a.recv())
	}
	kernel := func(n float64, s int64) *agentv1.AgentMetrics {
		return &agentv1.AgentMetrics{AtNs: at(s), Counters: []*agentv1.Metric{{Name: "kernel_drops_total", Value: n}, {Name: "packets_total", Value: 900}}}
	}
	send(1, 10, func(b *agentv1.Batch) {
		b.Clock = &agentv1.ClockStatus{CollectorOffsetNs: &off, ProbeAtNs: &probe} // the node is 2 s ahead
		b.Metrics = kernel(0, 11)
	})
	send(4, 13, func(b *agentv1.Batch) {
		b.Drops = []*agentv1.DropRecord{{Reason: "not_rtp", Kind: "packet", Count: 9, WindowStartNs: at(13), WindowEndNs: at(14)}}
	})
	send(5, 20, func(b *agentv1.Batch) {
		b.Drops = []*agentv1.DropRecord{{Reason: "table_full", Kind: "flow", Count: 1, WindowStartNs: at(20), WindowEndNs: at(21)}}
		b.Metrics = kernel(3, 21)
	})
	want := []nodes.Drop{
		{Node: cr.NodeID, FromNS: at(9), ToNS: at(11), Reason: nodes.DropBatches},
		{Node: cr.NodeID, FromNS: at(18), ToNS: at(19), Reason: nodes.DropTable},
		{Node: cr.NodeID, FromNS: at(9), ToNS: at(19), Reason: nodes.DropKernel},
	}
	if got := f.deps.Drops.Between(cr.NodeID, at(0), at(19)); !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// Requirements: 002/FR-026, 002/FR-009
func TestBatchStatus(t *testing.T) {
	f := start(t, 10)
	cr := f.enrolled(t, "edge")
	a, _ := f.connect(t, cr, "boot-1")
	sync := true
	est, off, probe := int64(250), int64(-40_000_000), time.Now().UnixNano()
	b := sipBatch(cr.NodeID, "boot-1", 1)
	b.Clock = &agentv1.ClockStatus{Synchronized: &sync, EstimatedErrorUs: &est, CollectorOffsetNs: &off, ProbeAtNs: &probe}
	b.Drops = []*agentv1.DropRecord{{Reason: "ring_full", Count: 7}}
	b.Metrics = &agentv1.AgentMetrics{AtNs: probe, Counters: []*agentv1.Metric{{Name: "packets_total", Labels: []*agentv1.Label{{Name: "interface", Value: "eth0"}}, Value: 42}}}
	a.send(envelope(b))
	ackOf(t, a.recv())

	st, _ := f.deps.Nodes.Get(cr.NodeID)
	if st.HostClock == nil || st.HostClock.Synchronized == nil || !*st.HostClock.Synchronized || *st.HostClock.EstErrorNS != 250_000 || st.HostClock.MaxErrorNS != nil {
		t.Errorf("host clock %+v", st.HostClock)
	}
	// collector − agent = −40 ms: the node is 40 ms ahead.
	if st.Clock == nil || st.Clock.Source != string(clockcorr.Measured) || st.Clock.OffsetNS != 40_000_000 {
		t.Errorf("clock %+v", st.Clock)
	}
	if st.Drops["ring_full"] != 7 || f.deps.Metrics.Counter("collector_agent_drops_total", "ring_full").Value() != 7 {
		t.Errorf("drops %v", st.Drops)
	}
	if st.AgentMetrics == nil || st.AgentMetrics.Counters[`packets_total{interface="eth0"}`] != 42 {
		t.Errorf("metrics %+v", st.AgentMetrics)
	}
	if st.LastAppliedSeq != 1 || st.LastDataAt.IsZero() {
		t.Errorf("progress %+v", st)
	}
}

// Requirements: 002/FR-024
func TestClockPingAndIgnoredFrames(t *testing.T) {
	f := start(t, 10)
	cr := f.enrolled(t, "edge")
	a, _ := f.connect(t, cr, "boot-1")
	before := time.Now().UnixNano()
	a.send(&agentv1.Frame{Msg: &agentv1.Frame_ClockProbe{ClockProbe: &agentv1.ClockProbe{Id: 9, T1Ns: 12345}}})
	r := a.recv().GetClockReply()
	if r == nil || r.GetId() != 9 || r.GetT1Ns() != 12345 || r.GetT2Ns() < before || r.GetT3Ns() < r.GetT2Ns() || r.GetT3Ns() > time.Now().UnixNano() {
		t.Errorf("clock reply %v", r)
	}
	a.send(&agentv1.Frame{Msg: &agentv1.Frame_Ping{Ping: &agentv1.Ping{SentNs: 77}}})
	if p := a.recv().GetPong(); p == nil || p.GetSentNs() != 77 {
		t.Errorf("pong %v", p)
	}
	// A frame of a later protocol (field 99) and an instruction result.
	if _, err := a.c.Write([]byte{0, 0, 0, 3, 0x98, 0x06, 0x01}); err != nil {
		t.Fatal(err)
	}
	a.send(&agentv1.Frame{Msg: &agentv1.Frame_InstructionResult{InstructionResult: &agentv1.InstructionResult{}}})
	a.send(&agentv1.Frame{Msg: &agentv1.Frame_Ping{Ping: &agentv1.Ping{SentNs: 78}}})
	a.recv()
	m := f.deps.Metrics
	if m.Counter("collector_agent_ignored_frames_total", IgnoredUnknown).Value() != 1 || m.Counter("collector_agent_ignored_frames_total", IgnoredInstructionResult).Value() != 1 {
		t.Error("ignored frames not counted")
	}
}

// Requirements: 002/FR-024
func TestSizeLimitsAndIdle(t *testing.T) {
	f := start(t, 10, func(s *Server) { s.IdleTimeout = 300 * time.Millisecond })
	cr := f.enrolled(t, "edge")

	a, _ := f.connect(t, cr, "boot-1")
	big := envelope(sipBatch(cr.NodeID, "boot-1", 1))
	big.GetBatch().UncompressedSize = MaxBatch + 1
	a.send(big)
	wantReject(t, a.recv(), errcode.AgentBadFrame)

	b, _ := f.connect(t, cr, "boot-1")
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], transport.MaxFrame+1)
	if _, err := b.c.Write(hdr[:]); err != nil {
		t.Fatal(err)
	}
	wantReject(t, b.recv(), errcode.AgentBadFrame)

	// A batch that claims a small size but inflates past the limit.
	c, _ := f.connect(t, cr, "boot-1")
	bomb := &agentv1.Frame{Msg: &agentv1.Frame_Batch{Batch: &agentv1.BatchEnvelope{
		Seq: 1, Codec: agentv1.Codec_CODEC_ZSTD, UncompressedSize: 10, Data: encoder.EncodeAll(make([]byte, MaxBatch+1024), nil),
	}}}
	c.send(bomb)
	wantReject(t, c.recv(), errcode.AgentBadFrame)

	d, _ := f.connect(t, cr, "boot-1")
	start := time.Now()
	if !d.closed(5*time.Second) || time.Since(start) > 4*time.Second {
		t.Error("idle session not closed")
	}
}

// Requirements: 002/FR-024, 002/FR-026
func TestSecondSessionReplacesFirst(t *testing.T) {
	f := start(t, 10)
	cr := f.enrolled(t, "edge")
	a, _ := f.connect(t, cr, "boot-1")
	_, _ = f.connect(t, cr, "boot-1")
	wantReject(t, a.recv(), errcode.CollectorNodeReplaced)
	if !strings.Contains(f.logs.String(), errcode.CollectorNodeReplaced.ID()) {
		t.Error("replacement not logged")
	}
	st, _ := f.deps.Nodes.Get(cr.NodeID)
	if st.ReplacedSessions != 1 || st.Connection != nodes.Connected {
		t.Errorf("status %+v", st)
	}
	if f.deps.Metrics.Gauge("collector_agents_connected").Value() != 1 {
		t.Error("connected gauge")
	}
}

// Requirements: 002/FR-025, 002/FR-001
func TestRenewalAndRevocation(t *testing.T) {
	f := start(t, 10)
	cr := f.enrolled(t, "edge")
	a, _ := f.connect(t, cr, "boot-1")
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csr, _ := enroll.CSR(key, "edge")
	a.send(&agentv1.Frame{Msg: &agentv1.Frame_RenewRequest{RenewRequest: &agentv1.RenewRequest{CsrDer: csr}}})
	ok := a.recv().GetRenewOk()
	if ok == nil {
		t.Fatal("no RenewOK")
	}
	renewed, _ := x509.ParseCertificate(ok.GetCertificateDer())
	old, _ := x509.ParseCertificate(cr.Cert)
	rec, _ := f.deps.Store.Get(cr.NodeID)
	if renewed.Subject.CommonName != cr.NodeID || renewed.SerialNumber.Cmp(old.SerialNumber) == 0 || rec.Cert.Serial != cpki.Serial(renewed) {
		t.Errorf("renewal %s %s", renewed.Subject.CommonName, rec.Cert.Serial)
	}

	// Revoked while connected: the sweep ends the session with AZ-1013.
	if _, err := f.deps.Store.Revoke(cr.NodeID, "root", time.Now()); err != nil {
		t.Fatal(err)
	}
	f.srv.Sweep()
	wantReject(t, a.recv(), errcode.AgentCertRevoked)
	if waitFor(func() bool { st, _ := f.deps.Nodes.Get(cr.NodeID); return st.Connection == nodes.Revoked }) != nil {
		t.Error("status not revoked")
	}
	// New connections are refused in the handshake.
	if c, err := f.dialErr(cr, transport.ALPN); err == nil {
		if _, err := c.recvErr(5 * time.Second); err == nil {
			t.Error("revoked node connected")
		}
		c.c.Close()
	}
	if f.deps.Metrics.Counter("collector_agent_handshake_refused_total", RefusedRevoked).Value() != 1 {
		t.Error("revoked refusal not counted")
	}
}

// Requirements: 002/FR-001
func TestListenerRefusals(t *testing.T) {
	f := start(t, 1)
	cr := f.enrolled(t, "edge")
	m := f.deps.Metrics
	if _, err := f.dialErr(nil, "h2"); err == nil {
		t.Error("unknown ALPN accepted")
	}
	if m.Counter("collector_agent_handshake_refused_total", RefusedALPN).Value() != 1 {
		t.Error("alpn refusal not counted")
	}
	// No certificate, or one from another CA.
	if c, err := f.dialErr(nil, transport.ALPN); err == nil {
		if _, err := c.recvErr(5 * time.Second); err == nil {
			t.Error("agent without certificate accepted")
		}
		c.c.Close()
	}
	other := pki.New(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csr, _ := enroll.CSR(key, "x")
	der, err := other.Sign(csr, cr.NodeID, time.Now().Add(-time.Minute), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := f.dialErr(&enroll.Credentials{NodeID: cr.NodeID, Cert: der, Key: key}, transport.ALPN); err == nil {
		if _, err := c.recvErr(5 * time.Second); err == nil {
			t.Error("certificate of another CA accepted")
		}
		c.c.Close()
	}
	if m.Counter("collector_agent_handshake_refused_total", RefusedCert).Value() != 2 {
		t.Errorf("cert refusals %d", m.Counter("collector_agent_handshake_refused_total", RefusedCert).Value())
	}
	// A refused connection is counted a moment before its place is free.
	if err := waitFor(func() bool {
		f.srv.mu.Lock()
		defer f.srv.mu.Unlock()
		return f.srv.conns == 0
	}); err != nil {
		t.Fatal(err)
	}
	// Connection cap of one: the second connection gets AZ-1020.
	a, _ := f.connect(t, cr, "boot-1")
	b := f.dial(t, cr)
	wantReject(t, b.recv(), errcode.AgentCollectorOverloaded)
	_ = a
}

// Requirements: 002/FR-024
func TestOverloadAndShutdown(t *testing.T) {
	f := start(t, 10, func(s *Server) { s.RouteTimeout = 100 * time.Millisecond })
	cr := f.enrolled(t, "edge")
	a, _ := f.connect(t, cr, "boot-1")
	f.router.mu.Lock()
	f.router.block = true
	f.router.mu.Unlock()
	a.send(envelope(sipBatch(cr.NodeID, "boot-1", 1)))
	wantReject(t, a.recv(), errcode.AgentCollectorOverloaded) // no Ack: the agent sends it again
	if f.deps.Store.LastApplied(cr.NodeID, "boot-1") != 0 {
		t.Error("batch recorded as applied")
	}
	f.router.mu.Lock()
	f.router.block = false
	f.router.mu.Unlock()

	b, _ := f.connect(t, cr, "boot-1")
	b.send(envelope(sipBatch(cr.NodeID, "boot-1", 1)))
	ackOf(t, b.recv())
	stopped := make(chan error, 1)
	go func() { stopped <- f.srv.Shutdown(t.Context()) }()
	wantReject(t, b.recv(), errcode.AgentCollectorOverloaded)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if waitFor(func() bool { return !f.srv.Ready() }) != nil {
		t.Error("still ready after shutdown")
	}
	saved, err := state.OpenNodes(f.st)
	if err != nil || saved.LastApplied(cr.NodeID, "boot-1") != 1 {
		t.Errorf("progress not saved on stop: %v", err)
	}
}

// waitFor polls cond every 5 ms for up to 5 s.
func waitFor(cond func() bool) error {
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			return errors.New("condition not met within 5 s")
		}
		<-tick.C
	}
	return nil
}

// ahead is a clock that the test sets forward.
type ahead struct {
	clock.Clock
	by atomic.Int64
}

func (a *ahead) Now() time.Time { return a.Clock.Now().Add(time.Duration(a.by.Load())) }

// A call that is answered at once comes in one batch with the fingerprints of
// its streams, before any shard announced them: they wait 2 seconds, and
// only then are they without a call.
//
// Requirements: 007/FR-015, 002/FR-026
func TestFingerprintsBeforeTheirCall(t *testing.T) {
	clk := &ahead{Clock: clock.Real()}
	f := start(t, 10, func(s *Server) { s.d.Clock = clk })
	announced := false
	f.router.refuse = func(it ingest.Item) error {
		if it.Kind == ingest.KindFingerprint && !(announced && it.Flow.Dst.Port() == 4000) {
			return ingest.ErrUnmatched
		}
		return nil
	}
	cr := f.enrolled(t, "edge")
	a, _ := f.connect(t, cr, "boot-1")
	unmatched := f.deps.Metrics.Counter("collector_drops_total", ingest.ReasonUnmatchedFlow)
	send := func(seq uint64, ports ...uint32) {
		b := sipBatch(cr.NodeID, "boot-1", seq)
		for _, p := range ports {
			b.Fingerprints = append(b.Fingerprints, &agentv1.Fingerprint{Hashes: []uint64{1}, Key: &agentv1.FlowKey{
				Src: &agentv1.Endpoint{Ip: []byte{192, 0, 2, 10}, Port: 3000}, Dst: &agentv1.Endpoint{Ip: []byte{198, 51, 100, 20}, Port: p},
			}})
		}
		a.send(envelope(b))
		ackOf(t, a.recv())
	}
	send(1, 4000, 5000)
	if f.router.count() != 1 || unmatched.Value() != 0 {
		t.Errorf("%d items, %d without a call", f.router.count(), unmatched.Value())
	}
	f.router.mu.Lock()
	announced = true
	f.router.mu.Unlock()
	send(2, 6000)
	if f.router.count() != 3 || unmatched.Value() != 0 {
		t.Errorf("after a batch: %d items, %d without a call", f.router.count(), unmatched.Value())
	}
	clk.by.Store(int64(3 * time.Second))
	send(3, 7000)
	if f.router.count() != 4 || unmatched.Value() != 2 {
		t.Errorf("after 3 seconds: %d items, %d without a call", f.router.count(), unmatched.Value())
	}
	a.c.Close()
	if err := waitFor(func() bool { return unmatched.Value() == 3 }); err != nil {
		t.Errorf("after the session: %d without a call", unmatched.Value())
	}
}
