// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hepsrv

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/hep"
)

// Stream limits (contracts/hep-input.md "TCP and TLS framing").
const (
	MaxConnections   = 256
	IdleTimeout      = 5 * time.Minute
	HandshakeTimeout = 10 * time.Second
)

// Router places items in their shard (ingest.Router).
type Router interface {
	Route(ctx context.Context, it ingest.Item) error
}

// Deps are the collector parts the HEP server feeds.
type Deps struct {
	Router  Router
	Nodes   *nodes.Registry
	Metrics *metrics.Registry
	Log     *slog.Logger
	Clock   clock.Clock
}

type queued struct {
	p   *hep.Packet
	src *Source
}

// Server receives HEP over UDP, TCP and TLS. Nothing is logged per packet:
// refusals are counted by reason and the node shows its last refusal.
type Server struct {
	d       Deps
	sources atomic.Pointer[Sources]
	queue   chan queued

	// IdleTimeout closes a quiet TCP or TLS connection; tests shorten it.
	IdleTimeout time.Duration

	udp      net.PacketConn
	tcp, tls net.Listener
	tlsCfg   *tls.Config

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
	wg     sync.WaitGroup
}

// New builds a server for the sources of a validated configuration;
// queue bounds the UDP packets waiting to be normalized (hep.queue).
func New(d Deps, sources []config.HEPSource, queue int) (*Server, error) {
	s := &Server{d: d, queue: make(chan queued, queue), IdleTimeout: IdleTimeout, conns: map[net.Conn]struct{}{}}
	if err := s.SetSources(sources); err != nil {
		return nil, err
	}
	return s, nil
}

// SetSources replaces the sources (SIGHUP); packets already checked keep
// the source they were checked against.
func (s *Server) SetSources(cfg []config.HEPSource) error {
	srcs, err := NewSources(cfg)
	if err != nil {
		return err
	}
	s.sources.Store(srcs)
	return nil
}

// Listen opens each listener whose address is set. None opens without a
// source: no HEP port is open unless someone is allowed to send.
func (s *Server) Listen(udp, tcp, tlsAddr string, tlsCfg *tls.Config) error {
	if s.sources.Load().Len() == 0 {
		return nil
	}
	var err error
	if udp != "" {
		if s.udp, err = net.ListenPacket("udp", udp); err != nil {
			return err
		}
	}
	if tcp != "" {
		if s.tcp, err = net.Listen("tcp", tcp); err != nil {
			s.closeListeners()
			return err
		}
	}
	if tlsAddr != "" {
		if s.tls, err = net.Listen("tcp", tlsAddr); err != nil {
			s.closeListeners()
			return err
		}
		s.tlsCfg = tlsCfg
	}
	return nil
}

// Addrs returns the open listeners' addresses; nil for a closed one.
func (s *Server) Addrs() (udp, tcp, tlsAddr net.Addr) {
	if s.udp != nil {
		udp = s.udp.LocalAddr()
	}
	if s.tcp != nil {
		tcp = s.tcp.Addr()
	}
	if s.tls != nil {
		tlsAddr = s.tls.Addr()
	}
	return
}

// Serve receives until ctx ends, then closes every listener and
// connection and routes the packets already queued. No item is routed
// after it returns.
func (s *Server) Serve(ctx context.Context) {
	if s.udp == nil && s.tcp == nil && s.tls == nil {
		return
	}
	// Items queued before the stop are still routed: the shards run
	// until the router closes, after Serve returns.
	route := context.WithoutCancel(ctx)
	var workers sync.WaitGroup
	workers.Go(func() {
		for q := range s.queue {
			s.ingest(route, q.p, q.src)
		}
	})
	var readers sync.WaitGroup
	if s.udp != nil {
		readers.Go(s.readUDP)
	}
	if s.tcp != nil {
		readers.Go(func() { s.accept(ctx, s.tcp, nil) })
	}
	if s.tls != nil {
		readers.Go(func() { s.accept(ctx, s.tls, s.tlsCfg) })
	}
	<-ctx.Done()
	s.mu.Lock()
	s.closed = true
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.closeListeners()
	readers.Wait()
	s.wg.Wait()
	close(s.queue)
	workers.Wait()
}

func (s *Server) closeListeners() {
	for _, l := range []net.Listener{s.tcp, s.tls} {
		if l != nil {
			l.Close()
		}
	}
	if s.udp != nil {
		s.udp.Close()
	}
}

func (s *Server) readUDP() {
	buf := make([]byte, MaxPacket+1)
	for {
		n, addr, err := s.udp.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		from := addrOf(addr)
		b := make([]byte, n)
		copy(b, buf[:n])
		p, src, reason := Check(b, from, s.sources.Load())
		if reason != "" {
			s.refuse(reason, src, p)
			continue
		}
		select {
		case s.queue <- queued{p, src}:
		default:
			s.refuse(ReasonQueueFull, src, p)
		}
	}
}

func (s *Server) accept(ctx context.Context, l net.Listener, cfg *tls.Config) {
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		from := addrOf(c.RemoteAddr())
		if s.sources.Load().Lookup(from) == nil {
			s.refuse(ReasonUnknownSource, nil, nil)
			c.Close()
			continue
		}
		s.mu.Lock()
		if s.closed || len(s.conns) >= MaxConnections {
			closed := s.closed
			s.mu.Unlock()
			if !closed {
				s.refuse(ReasonConnectionLimit, nil, nil)
			}
			c.Close()
			continue
		}
		s.conns[c] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
				c.Close()
			}()
			s.serveConn(ctx, c, from, cfg)
		}()
	}
}

func (s *Server) serveConn(ctx context.Context, c net.Conn, from netip.Addr, cfg *tls.Config) {
	var r net.Conn = c
	if cfg != nil {
		tc := tls.Server(c, cfg)
		_ = c.SetDeadline(time.Now().Add(HandshakeTimeout))
		if err := tc.HandshakeContext(ctx); err != nil {
			return
		}
		r = tc
	}
	sr := NewStreamReader(r)
	for {
		_ = c.SetReadDeadline(time.Now().Add(s.IdleTimeout))
		b, err := sr.Next()
		if err != nil {
			if errors.Is(err, ErrStream) {
				s.refuse(ReasonStreamMalformed, nil, nil)
			}
			return
		}
		p, src, reason := Check(b, from, s.sources.Load())
		if reason != "" {
			s.refuse(reason, src, p)
			continue
		}
		// Routing waits while the shard is full: a stream sender is
		// slowed down, not dropped (R-02).
		s.ingest(ctx, p, src)
	}
}

func (s *Server) ingest(ctx context.Context, p *hep.Packet, src *Source) {
	it, reason := Normalize(p, src)
	if reason != "" {
		s.refuse(reason, src, p)
		return
	}
	s.d.Nodes.HEPPacket(src.Name, p.NodeID, src.Auth(), s.d.Clock.Now())
	err := s.d.Router.Route(ctx, it)
	switch {
	case err == nil, errors.Is(err, ingest.ErrNotOwned):
		// counted by the shard; 003 forwards calls owned elsewhere
	case errors.Is(err, ingest.ErrUnmatched):
		s.d.Metrics.Counter("collector_drops_total", ingest.ReasonUnmatchedFlow).Inc()
	}
}

// refuse counts a refused packet and, when the packet proved its source,
// records it as the node's last refusal.
func (s *Server) refuse(reason string, src *Source, p *hep.Packet) {
	s.d.Metrics.Counter("collector_hep_refused_total", reason).Inc()
	if src != nil && p != nil && authenticated(reason) {
		s.d.Nodes.HEPRefusal(src.Name, p.NodeID, src.Auth(), reason, s.d.Clock.Now())
	}
}

func addrOf(a net.Addr) netip.Addr {
	switch a := a.(type) {
	case *net.UDPAddr:
		return a.AddrPort().Addr().Unmap()
	case *net.TCPAddr:
		return a.AddrPort().Addr().Unmap()
	}
	return netip.Addr{}
}
