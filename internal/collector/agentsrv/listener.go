// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agentsrv

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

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
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Timings of contracts/collector-session.md and research R-03.
const (
	HandshakeTimeout = 10 * time.Second
	HelloTimeout     = 10 * time.Second
	IdleTimeout      = 45 * time.Second
	WriteTimeout     = 10 * time.Second
	RouteTimeout     = 5 * time.Second
	RevocationSweep  = 30 * time.Second
	ProgressFlush    = 60 * time.Second
)

// Handshake refusal reasons, the `reason` label of
// collector_agent_handshake_refused_total.
const (
	RefusedALPN         = "alpn"
	RefusedCert         = "cert"
	RefusedRevoked      = "revoked"
	RefusedVersion      = "version"
	RefusedNodeMismatch = "node_mismatch"
)

// Router places items in the assembly shards (ingest.Router).
type Router interface {
	Route(ctx context.Context, it ingest.Item) error
}

// Deps are what the server works with.
type Deps struct {
	Authority *pki.Authority
	Tokens    *state.Tokens
	Store     *state.NodeStore
	Nodes     *nodes.Registry
	// Drops keeps when a node lost data; nil does not.
	Drops     *nodes.DropLog
	Corrector *clockcorr.Corrector
	Router    Router
	// NonInvite receives non-INVITE summary rows (the aggregates); nil
	// discards them.
	NonInvite func(ingest.Item)
	Metrics   *metrics.Registry
	Log       *slog.Logger
	// Clock is the collector's realtime clock: clock replies, timestamps.
	Clock clock.Clock
	// Events receives collector events (node_replaced); nil drops them.
	Events func(observe.Event)
	// Addresses receives those of a node when it connects; nil drops them.
	Addresses func(node string, addresses []netip.Addr)
}

// Server is the agent listener (contracts/collector-session.md).
type Server struct {
	d       Deps
	maxConn atomic.Int64
	tlsCfg  *tls.Config

	// Timings; tests shorten them.
	HandshakeTimeout, HelloTimeout, IdleTimeout, RouteTimeout time.Duration

	mu       sync.Mutex
	ln       net.Listener
	conns    int
	sessions map[string]*session
	partial  map[string]progress // by node: a batch routed in part
	stopping bool
	wg       sync.WaitGroup
	ready    atomic.Bool
}

// New returns a server; maxConn is agents.max_connections.
func New(d Deps, maxConn int) *Server {
	s := &Server{
		d: d, sessions: map[string]*session{}, partial: map[string]progress{},
		HandshakeTimeout: HandshakeTimeout, HelloTimeout: HelloTimeout, IdleTimeout: IdleTimeout, RouteTimeout: RouteTimeout,
	}
	s.maxConn.Store(int64(maxConn))
	s.tlsCfg = &tls.Config{MinVersion: tls.VersionTLS13, GetConfigForClient: s.configFor}
	return s
}

// SetMaxConnections applies agents.max_connections (SIGHUP).
func (s *Server) SetMaxConnections(n int) { s.maxConn.Store(int64(n)) }

// configFor routes the handshake by ALPN: the agent protocol requests a
// client certificate checked in verify; enrollment requests none; any
// other offer fails the handshake.
func (s *Server) configFor(hello *tls.ClientHelloInfo) (*tls.Config, error) {
	base := &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			c := s.d.Authority.ServerCertificate()
			return &c, nil
		},
	}
	switch {
	case slices.Contains(hello.SupportedProtos, transport.ALPN):
		base.NextProtos = []string{transport.ALPN}
		base.ClientAuth = tls.RequestClientCert // checked in verifyAgent, which counts refusals
		base.VerifyConnection = s.verifyAgent
	case slices.Contains(hello.SupportedProtos, enroll.ALPN):
		base.NextProtos = []string{enroll.ALPN}
	default:
		s.refused(RefusedALPN)
		return nil, errors.New("agentsrv: no supported application protocol offered")
	}
	return base, nil
}

// verifyAgent checks an agent certificate against the internal CA, with
// client authentication, and refuses revoked nodes.
func (s *Server) verifyAgent(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		s.refused(RefusedCert)
		return errors.New("agentsrv: no client certificate")
	}
	inter := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	leaf := cs.PeerCertificates[0]
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots: s.d.Authority.Pool(), Intermediates: inter, CurrentTime: s.d.Clock.Now(),
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		s.refused(RefusedCert)
		return err
	}
	if err := pki.VerifyAgent(leaf, s.d.Store.Revoked); err != nil {
		s.refused(RefusedRevoked)
		return err
	}
	return nil
}

func (s *Server) refused(reason string) {
	s.d.Metrics.Counter("collector_agent_handshake_refused_total", reason).Inc()
}

// Listen opens the listener on addr.
func (s *Server) Listen(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()
	return nil
}

// Addr is the listening address.
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return nil
	}
	return s.ln.Addr()
}

// Ready reports whether the listener is accepting (/readyz).
func (s *Server) Ready() bool { return s.ready.Load() }

// Serve accepts connections until Shutdown; it also runs the revocation
// sweep and saves batch progress every minute.
func (s *Server) Serve(ctx context.Context) error {
	s.mu.Lock()
	ln := s.ln
	s.mu.Unlock()
	if ln == nil {
		return errors.New("agentsrv: Serve before Listen")
	}
	loopCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.housekeeping(loopCtx)
	s.ready.Store(true)
	defer s.ready.Store(false)
	for {
		c, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			stopping := s.stopping
			s.mu.Unlock()
			if stopping || errors.Is(err, net.ErrClosed) {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		s.mu.Lock()
		over := int64(s.conns) >= s.maxConn.Load()
		s.conns++
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer func() {
				s.mu.Lock()
				s.conns--
				s.mu.Unlock()
				s.wg.Done()
			}()
			s.serveConn(ctx, c, over)
		}()
	}
}

func (s *Server) housekeeping(ctx context.Context) {
	sweep := s.d.Clock.NewTicker(RevocationSweep)
	flush := s.d.Clock.NewTicker(ProgressFlush)
	defer sweep.Stop()
	defer flush.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sweep.C():
			s.Sweep()
		case <-flush.C():
			if err := s.d.Store.Flush(); err != nil {
				s.d.Log.Error("saving batch progress", "error", err)
			}
		}
	}
}

// Sweep ends the session of every revoked node with AZ-1013.
func (s *Server) Sweep() {
	s.mu.Lock()
	var revoked []*session
	for node, ss := range s.sessions {
		if s.d.Store.Revoked(node) {
			revoked = append(revoked, ss)
		}
	}
	s.mu.Unlock()
	for _, ss := range revoked {
		ss.end(errcode.AgentCertRevoked, "node revoked")
	}
}

// Disconnect ends the session of a node revoked by the admin at once.
func (s *Server) Disconnect(node string) {
	s.mu.Lock()
	ss := s.sessions[node]
	s.mu.Unlock()
	if ss != nil {
		ss.end(errcode.AgentCertRevoked, "node revoked")
	}
}

// Shutdown stops accepting, ends each session with AZ-1020 once its
// current batch is acknowledged, waits for the connections until ctx
// ends, and saves batch progress.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.stopping = true
	ln := s.ln
	all := make([]*session, 0, len(s.sessions))
	for _, ss := range s.sessions {
		all = append(all, ss)
	}
	s.mu.Unlock()
	if ln != nil {
		ln.Close()
	}
	for _, ss := range all {
		ss.end(errcode.AgentCollectorOverloaded, "collector stopping")
	}
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	var err error
	select {
	case <-done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	return errors.Join(err, s.d.Store.Flush())
}

func (s *Server) serveConn(ctx context.Context, raw net.Conn, over bool) {
	tc := tls.Server(raw, s.tlsCfg)
	defer tc.Close()
	_ = tc.SetDeadline(time.Now().Add(s.HandshakeTimeout)) // network deadlines follow the real clock
	if err := tc.HandshakeContext(ctx); err != nil {
		s.d.Log.Debug("agent handshake", "remote", raw.RemoteAddr().String(), "error", err)
		return
	}
	_ = tc.SetDeadline(time.Time{})
	c := newConn(tc)
	if over {
		c.send(reject(errcode.AgentCollectorOverloaded, "too many connections"))
		return
	}
	switch tc.ConnectionState().NegotiatedProtocol {
	case enroll.ALPN:
		s.enroll(c)
	case transport.ALPN:
		node := tc.ConnectionState().PeerCertificates[0].Subject.CommonName
		s.session(ctx, c, node)
	}
}

// conn is one connection: frames are written whole under a lock.
type conn struct {
	c  rwConn
	mu sync.Mutex
}

// rwConn is what the handlers need of a connection; tests and fuzzers
// pass an in-memory one.
type rwConn interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	SetReadDeadline(t time.Time) error
	SetWriteDeadline(t time.Time) error
	Close() error
}

func newConn(c rwConn) *conn { return &conn{c: c} }

func (c *conn) send(f *agentv1.Frame) error {
	b, err := transport.AppendFrame(nil, f)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.c.SetWriteDeadline(time.Now().Add(WriteTimeout))
	_, err = c.c.Write(b)
	return err
}

func reject(code errcode.Code, msg string) *agentv1.Frame {
	return &agentv1.Frame{Msg: &agentv1.Frame_Reject{Reject: &agentv1.Reject{Code: code.ID(), Message: msg}}}
}
