// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/clocksync"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Protocol constants (contracts/agent-protocol.md).
const (
	ALPN             = "aztarn-agent/1"
	ProtocolVersion  = 1
	PingInterval     = 15 * time.Second
	IdleTimeout      = 45 * time.Second
	HandshakeTimeout = 10 * time.Second
	outboundCap      = 64
)

// Identity file names in identity.dir (R-12).
const (
	KeyFile  = "agent.key"
	CertFile = "agent.crt"
	CAFile   = "ca.crt"
)

// ErrNotEnrolled means identity.dir holds no certificate.
var ErrNotEnrolled = errors.New("transport: agent not enrolled")

// LoadTLS reads the agent identity and returns a TLS 1.3 client
// configuration for sessions, with the node ID from the certificate
// subject.
func LoadTLS(dir, serverName string) (*tls.Config, string, error) {
	certPEM, err := os.ReadFile(filepath.Join(dir, CertFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", ErrNotEnrolled
	}
	if err != nil {
		return nil, "", err
	}
	keyPEM, err := os.ReadFile(filepath.Join(dir, KeyFile))
	if err != nil {
		return nil, "", err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, "", err
	}
	caPEM, err := os.ReadFile(filepath.Join(dir, CAFile))
	if err != nil {
		return nil, "", err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, "", fmt.Errorf("transport: no certificate in %s", CAFile)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, "", err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		ServerName:   serverName,
		NextProtos:   []string{ALPN},
	}, leaf.Subject.CommonName, nil
}

// Config of one session.
type Config struct {
	Address       string
	TLS           *tls.Config
	NodeID        string
	BootID        string
	AgentVersion  string
	Capture, Live bool // capabilities from local configuration
	// Addresses are those of the node, sent in each Hello; nil sends none.
	Addresses      func() []netip.Addr
	Queue          *Queue
	OffsetInterval time.Duration
	// Now is the agent's wall clock; Dial defaults to a TCP dialer.
	Now  func() time.Time
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// OnInstruction and OnClock are called from the session goroutine.
	OnInstruction func(*agentv1.Instruction)
	OnClock       func(clocksync.Offset)
	// Media carries live-forward chunks outside the batch queue (optional).
	Media *MediaQueue
	// Renew renews the certificate at two thirds of its lifetime
	// (optional; enroll.Renewer implements it).
	Renew Renewer
	// OnRenew reports the outcome of a renewal.
	OnRenew func(error)
	// OnConnected is called once Hello completes, with the version the
	// collector chose.
	OnConnected func(version uint32)
	// MoveBack, when closed, ends the session at a batch boundary with
	// ErrMoveBack (failover back to the first address).
	MoveBack <-chan struct{}
}

// Renewer is the certificate renewal of the agent identity.
type Renewer interface {
	Due(now time.Time) bool
	Request() (csr []byte, err error)
	Complete(certDER []byte) error
	Abort()
}

// Session is one connection to one collector. Run blocks until the
// connection ends; the caller handles backoff and failover.
type Session struct {
	cfg      Config
	out      chan *agentv1.Frame
	conn     net.Conn
	buf      []byte
	round    *clocksync.Round
	roundAt  time.Time
	roundID  uint32
	nextProb time.Time

	renewing bool

	connected atomic.Bool
	version   atomic.Uint32
	// Counters.
	SentBatches   atomic.Uint64
	UnknownFrames atomic.Uint64
}

// NewSession returns a session; call Run to connect.
func NewSession(cfg Config) *Session {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Dial == nil {
		d := &net.Dialer{Timeout: HandshakeTimeout, KeepAlive: 30 * time.Second}
		cfg.Dial = d.DialContext
	}
	if cfg.OffsetInterval <= 0 {
		cfg.OffsetInterval = clocksync.DefaultInterval
	}
	return &Session{cfg: cfg, out: make(chan *agentv1.Frame, outboundCap)}
}

// Connected reports whether the session completed Hello.
func (s *Session) Connected() bool { return s.connected.Load() }

// Version returns the negotiated protocol version, 0 before Hello.
func (s *Session) Version() uint32 { return s.version.Load() }

// Send queues a frame (an instruction result or a media chunk) for the
// writer. It reports false when the outbound buffer is full.
func (s *Session) Send(f *agentv1.Frame) bool {
	select {
	case s.out <- f:
		return true
	default:
		return false
	}
}

// RejectError is a Reject received from the collector.
type RejectError struct{ Code, Message string }

func (e *RejectError) Error() string { return "collector rejected the session: " + e.Code }

// rejected returns a Reject as an error carrying the registered code when
// the collector sent a known one, so errcode.Is works on it.
func rejected(r *agentv1.Reject) error {
	e := &RejectError{r.GetCode(), r.GetMessage()}
	for _, c := range errcode.All() {
		if c.ID() == e.Code {
			return errcode.Wrap(c, e)
		}
	}
	return e
}

// certAlerts are the TLS alerts a collector sends for a revoked or
// unknown client certificate.
var certAlerts = []string{"tls: revoked certificate", "tls: bad certificate", "tls: unknown certificate", "tls: unknown certificate authority", "tls: certificate required"}

// certError maps a collector's certificate alert to AZ-1013; other errors
// are returned unchanged.
func certError(err error) error {
	if err == nil || errcode.Is(err, errcode.AgentCertRevoked) {
		return err
	}
	msg := err.Error()
	if !strings.Contains(msg, "remote error") {
		return err
	}
	for _, a := range certAlerts {
		if strings.Contains(msg, a) {
			return errcode.Wrap(errcode.AgentCertRevoked, err)
		}
	}
	return err
}

// Run connects, says Hello, and then sends queued batches, pings and clock
// probes, and handles acknowledgments, replies and instructions, until the
// connection fails or ctx ends.
func (s *Session) Run(ctx context.Context) error {
	defer s.connected.Store(false)
	conn, err := s.connect(ctx)
	if err != nil {
		return err
	}
	s.conn = conn
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	r := NewReader(conn)
	if err := s.hello(r); err != nil {
		return certError(err)
	}
	defer func() {
		if s.renewing && s.cfg.Renew != nil {
			s.cfg.Renew.Abort()
		}
	}()
	s.connected.Store(true)
	if s.cfg.OnConnected != nil {
		s.cfg.OnConnected(s.version.Load())
	}
	s.startRound()

	frames := make(chan *agentv1.Frame, 16)
	readErr := make(chan error, 1)
	go func() {
		for {
			_ = conn.SetReadDeadline(time.Now().Add(IdleTimeout))
			f := new(agentv1.Frame)
			if err := r.Read(f); err != nil {
				readErr <- err
				return
			}
			frames <- f
		}
	}()

	tick := time.NewTicker(ProbeTick)
	defer tick.Stop()
	lastWrite := time.Now()
	moveBack := s.cfg.MoveBack
	var drainUntil time.Time
	for {
		if drainUntil.IsZero() {
			if err := s.drainQueue(&lastWrite); err != nil {
				return err
			}
		} else if s.cfg.Queue.InFlight() == 0 || time.Now().After(drainUntil) {
			// Batch boundary: everything sent is acknowledged (or the wait
			// is over; unacknowledged batches are resent on the next
			// connection).
			return ErrMoveBack
		}
		select {
		case <-moveBack:
			moveBack, drainUntil = nil, time.Now().Add(MoveBackWait)
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readErr:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		case f := <-frames:
			if err := s.handle(f); err != nil {
				return err
			}
		case <-s.cfg.Queue.Ready():
		case <-s.mediaReady():
		case f := <-s.out:
			if err := s.write(f, &lastWrite); err != nil {
				return err
			}
		case <-tick.C:
			if err := s.timers(&lastWrite); err != nil {
				return err
			}
		}
	}
}

// ProbeTick is the resolution of the session's timers.
const ProbeTick = clocksync.ProbeSpacing

// Probe checks that a collector answers: a TCP connection and a TLS
// handshake with ALPN aztarn-agent/1, then nothing is sent.
func Probe(ctx context.Context, cfg Config, addr string) error {
	cfg.Address = addr
	s := NewSession(cfg)
	conn, err := s.connect(ctx)
	if err != nil {
		return err
	}
	return conn.Close()
}

func (s *Session) connect(ctx context.Context) (*tls.Conn, error) {
	hctx, cancel := context.WithTimeout(ctx, HandshakeTimeout)
	defer cancel()
	raw, err := s.cfg.Dial(hctx, "tcp", s.cfg.Address)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, s.cfg.TLS)
	if err := conn.HandshakeContext(hctx); err != nil {
		raw.Close()
		return nil, certError(err)
	}
	if p := conn.ConnectionState().NegotiatedProtocol; p != ALPN {
		conn.Close()
		return nil, fmt.Errorf("transport: collector chose ALPN %q, want %q", p, ALPN)
	}
	return conn, nil
}

func (s *Session) hello(r *Reader) error {
	h := &agentv1.Hello{
		NodeId: s.cfg.NodeID, BootId: s.cfg.BootID, AgentVersion: s.cfg.AgentVersion,
		ProtocolVersions: Offered(),
		Capabilities:     &agentv1.Capabilities{Capture: s.cfg.Capture, Live: s.cfg.Live},
	}
	if s.cfg.Addresses != nil {
		for _, a := range s.cfg.Addresses() {
			h.Addresses = append(h.Addresses, a.AsSlice())
		}
	}
	if seq, ok := s.cfg.Queue.LastAcked(); ok {
		h.LastAckedSeqKnown = &seq
	}
	var last time.Time
	if err := s.write(&agentv1.Frame{Msg: &agentv1.Frame_Hello{Hello: h}}, &last); err != nil {
		return err
	}
	_ = s.conn.SetReadDeadline(time.Now().Add(HandshakeTimeout))
	var f agentv1.Frame
	if err := r.Read(&f); err != nil {
		return err
	}
	switch m := f.Msg.(type) {
	case *agentv1.Frame_HelloAck:
		if !Supported(m.HelloAck.GetProtocolVersion()) {
			return errcode.New(errcode.AgentNoCommonVersion, m.HelloAck.GetProtocolVersion())
		}
		s.version.Store(m.HelloAck.GetProtocolVersion())
		s.cfg.Queue.Resume(m.HelloAck.GetResumeFromSeq())
		return nil
	case *agentv1.Frame_Reject:
		return rejected(m.Reject)
	}
	return errcode.New(errcode.AgentBadFrame, "expected HelloAck")
}

func (s *Session) write(f *agentv1.Frame, last *time.Time) error {
	b, err := AppendFrame(s.buf[:0], f)
	if err != nil {
		return err
	}
	s.buf = b
	return s.flush(last)
}

func (s *Session) flush(last *time.Time) error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(IdleTimeout))
	_, err := s.conn.Write(s.buf)
	*last = time.Now()
	if cap(s.buf) > 1<<20 {
		s.buf = nil
	}
	return err
}

func (s *Session) mediaReady() <-chan struct{} {
	if s.cfg.Media == nil {
		return nil
	}
	return s.cfg.Media.Ready()
}

func (s *Session) drainQueue(last *time.Time) error {
	if s.cfg.Media != nil {
		// Live audio first: it is worthless late, batches are not.
		for f := s.cfg.Media.Pop(); f != nil; f = s.cfg.Media.Pop() {
			if err := s.write(f, last); err != nil {
				return err
			}
		}
	}
	for e := s.cfg.Queue.Next(); e != nil; e = s.cfg.Queue.Next() {
		b, err := AppendBatchFrame(s.buf[:0], e.Encoded)
		if err != nil {
			return err
		}
		s.buf = b
		if err := s.flush(last); err != nil {
			return err
		}
		s.SentBatches.Add(1)
	}
	return nil
}

func (s *Session) handle(f *agentv1.Frame) error {
	switch m := f.Msg.(type) {
	case *agentv1.Frame_Ack:
		s.cfg.Queue.Ack(m.Ack.GetUpToSeq())
	case *agentv1.Frame_ClockReply:
		if s.round != nil && s.round.Reply(m.ClockReply, s.cfg.Now().UnixNano()) {
			s.endRound()
		}
	case *agentv1.Frame_Instruction:
		if s.cfg.OnInstruction != nil {
			s.cfg.OnInstruction(m.Instruction)
		}
	case *agentv1.Frame_RenewOk:
		if !s.renewing || s.cfg.Renew == nil {
			s.UnknownFrames.Add(1)
			return nil
		}
		s.renewing = false
		err := s.cfg.Renew.Complete(m.RenewOk.GetCertificateDer())
		if s.cfg.OnRenew != nil {
			s.cfg.OnRenew(err)
		}
	case *agentv1.Frame_Ping:
		return s.write(&agentv1.Frame{Msg: &agentv1.Frame_Pong{Pong: &agentv1.Pong{SentNs: m.Ping.GetSentNs()}}}, new(time.Time))
	case *agentv1.Frame_Pong:
	case *agentv1.Frame_Reject:
		return rejected(m.Reject)
	default:
		s.UnknownFrames.Add(1)
	}
	return nil
}

func (s *Session) startRound() {
	s.roundID += clocksync.ProbesPerRound
	s.round = clocksync.NewRound(s.roundID)
	s.roundAt = time.Now()
	s.nextProb = s.roundAt
}

func (s *Session) endRound() {
	if res := s.round.Result(); res.Samples > 0 && s.cfg.OnClock != nil {
		s.cfg.OnClock(res)
	}
	s.round = nil
	s.roundAt = time.Now()
}

func (s *Session) timers(last *time.Time) error {
	now := time.Now()
	switch {
	case s.round == nil && now.Sub(s.roundAt) >= s.cfg.OffsetInterval:
		s.startRound()
	case s.round != nil && now.Sub(s.roundAt) >= clocksync.ProbeTimeout:
		s.endRound()
	}
	if s.round != nil && !now.Before(s.nextProb) {
		if p, ok := s.round.Next(s.cfg.Now().UnixNano()); ok {
			s.nextProb = now.Add(clocksync.ProbeSpacing)
			if err := s.write(&agentv1.Frame{Msg: &agentv1.Frame_ClockProbe{ClockProbe: p}}, last); err != nil {
				return err
			}
		}
	}
	if s.cfg.Renew != nil && !s.renewing && s.cfg.Renew.Due(s.cfg.Now()) {
		csr, err := s.cfg.Renew.Request()
		if err != nil {
			if s.cfg.OnRenew != nil {
				s.cfg.OnRenew(err)
			}
		} else {
			s.renewing = true
			if err := s.write(&agentv1.Frame{Msg: &agentv1.Frame_RenewRequest{RenewRequest: &agentv1.RenewRequest{CsrDer: csr}}}, last); err != nil {
				return err
			}
		}
	}
	if now.Sub(*last) >= PingInterval {
		return s.write(&agentv1.Frame{Msg: &agentv1.Frame_Ping{Ping: &agentv1.Ping{SentNs: s.cfg.Now().UnixNano()}}}, last)
	}
	return nil
}
