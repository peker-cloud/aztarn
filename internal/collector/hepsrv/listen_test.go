// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log/slog"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/hep"
)

type recRouter struct {
	mu    sync.Mutex
	items []ingest.Item
	block chan struct{}
}

func (r *recRouter) Route(ctx context.Context, it ingest.Item) error {
	if r.block != nil {
		select {
		case <-r.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	r.mu.Lock()
	r.items = append(r.items, it)
	r.mu.Unlock()
	return nil
}

func (r *recRouter) len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.items)
}

type fixture struct {
	srv    *Server
	router *recRouter
	reg    *metrics.Registry
	nodes  *nodes.Registry
	cancel context.CancelFunc
	done   chan struct{}
}

func serverCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "collector.example.com"}, DNSNames: []string{"collector.example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func start(t *testing.T, queue int, block bool) *fixture {
	t.Helper()
	f := &fixture{router: &recRouter{}, reg: metrics.New(), nodes: nodes.New(), done: make(chan struct{})}
	if block {
		f.router.block = make(chan struct{})
	}
	srv, err := New(Deps{Router: f.router, Nodes: f.nodes, Metrics: f.reg, Log: slog.New(slog.DiscardHandler), Clock: clock.Real()}, testSources(), queue)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Listen("127.0.0.1:0", "127.0.0.1:0", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{serverCert(t)}, MinVersion: tls.VersionTLS12}); err != nil {
		t.Fatal(err)
	}
	f.srv = srv
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	go func() { srv.Serve(ctx); close(f.done) }()
	t.Cleanup(f.stop)
	return f
}

func (f *fixture) stop() {
	f.cancel()
	if f.router.block != nil {
		select {
		case <-f.router.block:
		default:
			close(f.router.block)
		}
	}
	<-f.done
}

func (f *fixture) refused(reason string) uint64 {
	return f.reg.Counter("collector_hep_refused_total", reason).Value()
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(5 * time.Second)
	for !cond() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func localPacket(key string) *hep.Packet {
	p := sipPacket()
	p.AuthKey = key
	return p
}

// Requirements: 002/FR-002, 002/FR-003
func TestListeners(t *testing.T) {
	f := start(t, 64, false)
	udp, tcp, tlsAddr := f.srv.Addrs()

	u, err := net.Dial("udp", udp.String())
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	u.Write(encode(t, localPacket(testKey)))
	u.Write(encode(t, localPacket("wrong")))
	waitFor(t, "UDP packet", func() bool { return f.router.len() == 1 && f.refused(ReasonWrongKey) == 1 })

	c, err := net.Dial("tcp", tcp.String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write(append(encode(t, localPacket(testKey)), encode(t, localPacket(testKey))...))
	waitFor(t, "TCP packets", func() bool { return f.router.len() == 3 })

	tc, err := tls.Dial("tcp", tlsAddr.String(), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // test server certificate
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	tc.Write(encode(t, localPacket(testKey)))
	waitFor(t, "TLS packet", func() bool { return f.router.len() == 4 })

	st, ok := f.nodes.Get("edge-proxy/2001")
	if !ok || st.Auth != nodes.AuthHEPKey || st.Connection != nodes.Receiving || st.SourceName != "edge-proxy" {
		t.Errorf("node status %+v", st)
	}
	// A wrong key does not record a refusal on the node (it did not prove
	// its source); a missing timestamp does.
	if st.LastRefusal != nil {
		t.Errorf("refusal recorded without the key: %+v", st.LastRefusal)
	}
	p := localPacket(testKey)
	p.Time = time.Unix(0, 0)
	u.Write(encode(t, p))
	waitFor(t, "refusal", func() bool { st, _ := f.nodes.Get("edge-proxy/2001"); return st.LastRefusal != nil })
	if st, _ := f.nodes.Get("edge-proxy/2001"); st.LastRefusal.Reason != ReasonMissingTimestamp {
		t.Errorf("last refusal %+v", st.LastRefusal)
	}
	p = localPacket("wrong")
	p.NodeID = 2002
	u.Write(encode(t, p))
	waitFor(t, "wrong key", func() bool { return f.refused(ReasonWrongKey) == 2 })
	if _, ok := f.nodes.Get("edge-proxy/2002"); ok {
		t.Error("a packet without the key created a node")
	}

	// A malformed stream closes the connection.
	c.Write([]byte("HEP2\x00\x10garbagegarbage"))
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("malformed stream: %v", err)
	}
	if f.refused(ReasonStreamMalformed) != 1 {
		t.Error("hep_stream_malformed not counted")
	}
	for _, it := range f.router.items {
		if it.Source != ingest.SourceHEP || it.Node != "edge-proxy/2001" {
			t.Errorf("item %v %q", it.Source, it.Node)
		}
	}
}

// Requirements: 002/FR-002
func TestNoListenerWithoutSources(t *testing.T) {
	srv, err := New(Deps{Metrics: metrics.New(), Nodes: nodes.New(), Clock: clock.Real()}, nil, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Listen("127.0.0.1:0", "127.0.0.1:0", "127.0.0.1:0", nil); err != nil {
		t.Fatal(err)
	}
	if u, c, s := srv.Addrs(); u != nil || c != nil || s != nil {
		t.Errorf("listeners open without sources: %v %v %v", u, c, s)
	}
	srv.Serve(context.Background()) // returns at once: nothing to serve
}

// The UDP queue drops what does not fit (hep_queue_full); a full shard
// slows a stream sender instead.
//
// Requirements: 002/FR-002
func TestQueueAndConnectionLimits(t *testing.T) {
	f := start(t, 64, true)
	udp, tcp, _ := f.srv.Addrs()
	u, _ := net.Dial("udp", udp.String())
	defer u.Close()
	b := encode(t, localPacket(testKey))
	for range 200 {
		u.Write(b)
	}
	waitFor(t, "queue full", func() bool { return f.refused(ReasonQueueFull) > 0 })

	// Unknown source at accept: 127.0.0.2 is not in any CIDR. Not every
	// system routes 127.0.0.2, so the check is skipped when it cannot dial.
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}, Timeout: time.Second}
	if c, err := d.Dial("tcp", tcp.String()); err == nil {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.Read(make([]byte, 1)); err != io.EOF {
			t.Errorf("unknown source kept: %v", err)
		}
		c.Close()
		if f.refused(ReasonUnknownSource) == 0 {
			t.Error("unknown source not counted")
		}
	}

	var conns []net.Conn
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	for range MaxConnections {
		c, err := net.Dial("tcp", tcp.String())
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	waitFor(t, "connections", func() bool { f.srv.mu.Lock(); defer f.srv.mu.Unlock(); return len(f.srv.conns) == MaxConnections })
	extra, err := net.Dial("tcp", tcp.String())
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	extra.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := extra.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("connection above the cap: %v", err)
	}
	if f.refused(ReasonConnectionLimit) != 1 {
		t.Error("hep_connection_limit not counted")
	}
}

// Requirements: 002/FR-002
func TestIdleAndStop(t *testing.T) {
	f := start(t, 64, false)
	f.srv.IdleTimeout = 100 * time.Millisecond
	_, tcp, _ := f.srv.Addrs()
	c, err := net.Dial("tcp", tcp.String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("idle connection: %v", err)
	}

	// Packets queued before the stop are routed; Serve returns after.
	udp, _, _ := f.srv.Addrs()
	u, _ := net.Dial("udp", udp.String())
	defer u.Close()
	u.Write(encode(t, localPacket(testKey)))
	waitFor(t, "packet", func() bool { return f.router.len() == 1 })
	f.stop()
	if _, err := net.Dial("tcp", tcp.String()); err == nil {
		t.Error("listener open after stop")
	}
}

// Requirements: 002/FR-002, 002/FR-003
func TestReloadSources(t *testing.T) {
	f := start(t, 64, false)
	udp, _, _ := f.srv.Addrs()
	u, _ := net.Dial("udp", udp.String())
	defer u.Close()
	srcs := testSources()
	srcs[0].Key = []byte("rotated")
	if err := f.srv.SetSources(srcs); err != nil {
		t.Fatal(err)
	}
	u.Write(encode(t, localPacket(testKey)))
	u.Write(encode(t, localPacket("rotated")))
	waitFor(t, "rotated key", func() bool { return f.router.len() == 1 && f.refused(ReasonWrongKey) == 1 })
}
