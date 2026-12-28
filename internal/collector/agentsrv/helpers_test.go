// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agentsrv

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/clockcorr"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/pki"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// router records routed items; while block is set it waits for ctx.
type router struct {
	mu    sync.Mutex
	items []ingest.Item
	block bool
	// refuse, when it is set, answers for an item instead of taking it.
	refuse func(ingest.Item) error
}

func (r *router) Route(ctx context.Context, it ingest.Item) error {
	r.mu.Lock()
	block := r.block
	r.mu.Unlock()
	if block {
		<-ctx.Done()
		return ctx.Err()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refuse != nil {
		if err := r.refuse(it); err != nil {
			return err
		}
	}
	r.items = append(r.items, it)
	return nil
}

func (r *router) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.items)
}

// syncBuffer is a log destination read while sessions write to it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type fixture struct {
	srv    *Server
	deps   Deps
	router *router
	logs   *syncBuffer
	addr   string
	st     *state.Files
}

func newDeps(t testing.TB) (Deps, *router, *syncBuffer, *state.Files) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.Real()
	auth, err := pki.Load(st, []string{"127.0.0.1"}, 24*time.Hour, clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	ns, err := state.OpenNodes(st)
	if err != nil {
		t.Fatal(err)
	}
	reg := metrics.New()
	logs := &syncBuffer{}
	r := &router{}
	return Deps{
		Authority: auth, Tokens: state.NewTokens(st, clk.Now), Store: ns, Nodes: nodes.New(), Drops: nodes.NewDropLog(reg),
		Corrector: clockcorr.New(clockcorr.Config{OffsetThreshold: 50 * time.Millisecond, StepThreshold: 100 * time.Millisecond}, func(observe.Event) {}, reg),
		Router:    r, Metrics: reg, Log: slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})), Clock: clk,
	}, r, logs, st
}

func start(t *testing.T, maxConn int, opts ...func(*Server)) *fixture {
	t.Helper()
	d, r, logs, st := newDeps(t)
	s := New(d, maxConn)
	for _, o := range opts {
		o(s)
	}
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	t.Cleanup(func() {
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = s.Shutdown(sctx)
		cancel()
		<-done
	})
	return &fixture{srv: s, deps: d, router: r, logs: logs, addr: s.Addr().String(), st: st}
}

func (f *fixture) token(t *testing.T, node string, ttl time.Duration) *enroll.Token {
	t.Helper()
	r, secret, err := f.deps.Tokens.Create(node, ttl, state.Actor{UID: 0, User: "root"})
	if err != nil {
		t.Fatal(err)
	}
	return &enroll.Token{ID: r.ID, Secret: secret, Pin: f.deps.Authority.Pin(), Address: f.addr}
}

// enrolled enrolls an agent with the 001 client.
func (f *fixture) enrolled(t *testing.T, host string) *enroll.Credentials {
	t.Helper()
	cr, err := (&enroll.Client{Hostname: host, AgentVersion: "test"}).Enroll(context.Background(), "", f.token(t, "", time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return cr
}

// agentConn is a raw agent-protocol client.
type agentConn struct {
	t  *testing.T
	c  *tls.Conn
	rd *transport.Reader
}

func (f *fixture) dial(t *testing.T, cr *enroll.Credentials) *agentConn {
	t.Helper()
	c, err := f.dialErr(cr, transport.ALPN)
	if err != nil {
		t.Fatal(err)
	}
	return c.withT(t)
}

func (f *fixture) dialErr(cr *enroll.Credentials, alpn string) (*agentConn, error) {
	pool := x509.NewCertPool()
	pool.AddCert(f.deps.Authority.CA())
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: "127.0.0.1", NextProtos: []string{alpn}}
	if cr != nil {
		cfg.Certificates = []tls.Certificate{{Certificate: [][]byte{cr.Cert}, PrivateKey: cr.Key}}
	}
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", f.addr, cfg)
	if err != nil {
		return nil, err
	}
	// TLS 1.3 reports a refused client certificate at the first read.
	return &agentConn{c: c, rd: transport.NewReader(c)}, nil
}

func (a *agentConn) withT(t *testing.T) *agentConn {
	a.t = t
	t.Cleanup(func() { a.c.Close() })
	return a
}

func (a *agentConn) send(f *agentv1.Frame) {
	a.t.Helper()
	b, err := transport.AppendFrame(nil, f)
	if err != nil {
		a.t.Fatal(err)
	}
	if _, err := a.c.Write(b); err != nil {
		a.t.Fatal(err)
	}
}

// recv reads one frame; an error ends the test.
func (a *agentConn) recv() *agentv1.Frame {
	a.t.Helper()
	f, err := a.recvErr(5 * time.Second)
	if err != nil {
		a.t.Fatal(err)
	}
	return f
}

func (a *agentConn) recvErr(d time.Duration) (*agentv1.Frame, error) {
	_ = a.c.SetReadDeadline(time.Now().Add(d))
	f := new(agentv1.Frame)
	return f, a.rd.Read(f)
}

// closedAfter reports whether the server closed the connection.
func (a *agentConn) closed(d time.Duration) bool {
	for {
		_, err := a.recvErr(d)
		if err == nil {
			continue
		}
		return err == io.EOF || !isTimeout(err)
	}
}

func isTimeout(err error) bool {
	ne, ok := err.(net.Error)
	return ok && ne.Timeout()
}

func hello(node, boot string, versions ...uint32) *agentv1.Frame {
	if len(versions) == 0 {
		versions = []uint32{1}
	}
	return &agentv1.Frame{Msg: &agentv1.Frame_Hello{Hello: &agentv1.Hello{
		NodeId: node, BootId: boot, AgentVersion: "test", ProtocolVersions: versions,
		Capabilities: &agentv1.Capabilities{Capture: true, Live: true},
	}}}
}

// connect dials and completes Hello.
func (f *fixture) connect(t *testing.T, cr *enroll.Credentials, boot string) (*agentConn, *agentv1.HelloAck) {
	t.Helper()
	a := f.dial(t, cr)
	a.send(hello(cr.NodeID, boot))
	r := a.recv()
	if r.GetHelloAck() == nil {
		t.Fatalf("answer to Hello: %v", r)
	}
	return a, r.GetHelloAck()
}

var encoder, _ = zstd.NewWriter(nil)

func envelope(b *agentv1.Batch) *agentv1.Frame {
	raw, _ := proto.Marshal(b)
	return &agentv1.Frame{Msg: &agentv1.Frame_Batch{Batch: &agentv1.BatchEnvelope{
		Seq: b.GetSeq(), Codec: agentv1.Codec_CODEC_ZSTD, UncompressedSize: uint32(len(raw)), Data: encoder.EncodeAll(raw, nil),
	}}}
}

const invite = "INVITE sip:bob@example.com SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.10:5060;branch=z9hG4bK-1\r\nFrom: <sip:alice@example.com>;tag=a1\r\nTo: <sip:bob@example.com>\r\nCall-ID: call-1@example.com\r\nCSeq: 1 INVITE\r\nContent-Length: 0\r\n\r\n"

func sipBatch(node, boot string, seq uint64) *agentv1.Batch {
	return &agentv1.Batch{AgentId: node, BootId: boot, Seq: seq, SipMessages: []*agentv1.SipMessage{{
		TsNs: time.Date(2026, 12, 22, 10, 0, 0, int(seq), time.UTC).UnixNano(),
		Src:  &agentv1.Endpoint{Ip: []byte{192, 0, 2, 10}, Port: 5060}, Dst: &agentv1.Endpoint{Ip: []byte{198, 51, 100, 20}, Port: 5060},
		Transport: agentv1.Transport_TRANSPORT_UDP, Raw: []byte(invite),
	}}}
}
