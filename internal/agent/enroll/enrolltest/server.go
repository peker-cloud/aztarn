// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package enrolltest is a minimal collector for agent tests: enrollment
// (ALPN aztarn-enroll/1) and sessions (ALPN aztarn-agent/1) on one port,
// with the 012 test PKI. It implements only what the agent tests need.
package enrolltest

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/agent/batch"
	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/errcode"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

type token struct {
	secret  []byte
	expires time.Time
	used    bool
}

// Server is the test collector.
type Server struct {
	CA   *pki.CA
	Addr string
	// Lifetime of issued certificates (default one day).
	Lifetime time.Duration
	// NotBefore of issued certificates (default now minus a minute).
	NotBefore func() time.Time

	ln       net.Listener
	tlsCfg   *tls.Config
	mu       sync.Mutex
	held     map[string]uint64 // boot ID → highest batch seq received
	tokens   map[string]*token
	revoked  map[string]bool
	nodes    int
	conns    map[*conn]struct{}
	Enrolled []string // node IDs issued
	Renewed  int
	Results  []*agentv1.InstructionResult
	Chunks   []*agentv1.MediaChunk
	Batches  int
	Hellos   []*agentv1.Hello
	// Received keeps every decoded batch in arrival order (resent batches
	// appear again: delivery is at least once).
	Received []*agentv1.Batch
}

type conn struct {
	mu   sync.Mutex
	c    net.Conn
	node string
	boot string
}

func (c *conn) send(f *agentv1.Frame) {
	b, err := transport.AppendFrame(nil, f)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.c.Write(b)
}

// New starts a server on 127.0.0.1 with a new CA. It stops with the test.
func New(t testing.TB) *Server {
	t.Helper()
	ca := pki.New(t)
	s := &Server{CA: ca, Lifetime: 24 * time.Hour, tokens: map[string]*token{}, revoked: map[string]bool{}, conns: map[*conn]struct{}{}, held: map[string]uint64{}}
	s.NotBefore = func() time.Time { return time.Now().Add(-time.Minute) }
	// The chain carries the CA: the agent checks it against the token pin.
	leaf := ca.Server(t, "collector.example.com", "127.0.0.1")
	leaf.Certificate = append(leaf.Certificate, ca.Cert.Raw)
	cfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{leaf},
		ClientCAs:    ca.Pool,
		ClientAuth:   tls.VerifyClientCertIfGiven,
		NextProtos:   []string{transport.ALPN, enroll.ALPN},
	}
	s.tlsCfg = cfg
	if err := s.listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Down() })
	return s
}

func (s *Server) listen(addr string) error {
	ln, err := tls.Listen("tcp", addr, s.tlsCfg)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.ln, s.Addr = ln, ln.Addr().String()
	s.mu.Unlock()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c.(*tls.Conn))
		}
	}()
	return nil
}

// Down stops listening and closes every session: the collector is
// unreachable until Up.
func (s *Server) Down() {
	s.mu.Lock()
	ln := s.ln
	s.ln = nil
	for c := range s.conns {
		c.c.Close()
	}
	s.mu.Unlock()
	if ln != nil {
		ln.Close()
	}
}

// Up listens again on the same address.
func (s *Server) Up() error { return s.listen(s.Addr) }

// Token creates a single-use token valid until expires.
func (s *Server) Token(expires time.Time) *enroll.Token {
	id := make([]byte, 16)
	secret := make([]byte, enroll.SecretLen)
	rand.Read(id)
	rand.Read(secret)
	s.mu.Lock()
	s.tokens[string(id)] = &token{secret: secret, expires: expires}
	s.mu.Unlock()
	return &enroll.Token{ID: id, Secret: secret, Pin: enroll.Pin(s.CA.Cert), Address: s.Addr}
}

// Revoke marks a node revoked: its sessions are refused with AZ-1013.
func (s *Server) Revoke(node string) {
	s.mu.Lock()
	s.revoked[node] = true
	s.mu.Unlock()
}

// Instruct sends an instruction to every connected agent and reports how
// many received it.
func (s *Server) Instruct(in *agentv1.Instruction) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for c := range s.conns {
		c.send(&agentv1.Frame{Msg: &agentv1.Frame_Instruction{Instruction: in}})
		n++
	}
	return n
}

// DropConnections closes every agent session.
func (s *Server) DropConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		c.c.Close()
	}
}

// Connected returns the number of agent sessions.
func (s *Server) Connected() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// Snapshot runs f with the server locked, to read the recorded fields.
func (s *Server) Snapshot(f func(s *Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

func (s *Server) serve(tc *tls.Conn) {
	defer tc.Close()
	tc.SetDeadline(time.Now().Add(10 * time.Second))
	if err := tc.Handshake(); err != nil {
		return
	}
	tc.SetDeadline(time.Time{})
	if tc.ConnectionState().NegotiatedProtocol == enroll.ALPN {
		s.enroll(tc)
		return
	}
	peers := tc.ConnectionState().PeerCertificates
	if len(peers) == 0 {
		return
	}
	c := &conn{c: tc, node: peers[0].Subject.CommonName}
	r := transport.NewReader(tc)
	for {
		f := new(agentv1.Frame)
		if r.Read(f) != nil {
			break
		}
		if !s.handle(c, f) {
			break
		}
	}
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}

func reject(code errcode.Code) *agentv1.Frame {
	return &agentv1.Frame{Msg: &agentv1.Frame_Reject{Reject: &agentv1.Reject{Code: code.ID(), Message: "test collector"}}}
}

func (s *Server) handle(c *conn, f *agentv1.Frame) bool {
	switch m := f.Msg.(type) {
	case *agentv1.Frame_Hello:
		s.mu.Lock()
		revoked := s.revoked[c.node]
		s.Hellos = append(s.Hellos, m.Hello)
		if !revoked {
			s.conns[c] = struct{}{}
		}
		s.mu.Unlock()
		if revoked {
			c.send(reject(errcode.AgentCertRevoked))
			return false
		}
		// Resume after the highest batch held for this boot (a simple
		// collector without gaps to fill).
		ack := &agentv1.HelloAck{ProtocolVersion: 1}
		s.mu.Lock()
		if seq, ok := s.held[m.Hello.GetBootId()]; ok {
			ack.ResumeFromSeq = seq + 1
		}
		c.boot = m.Hello.GetBootId()
		s.mu.Unlock()
		c.send(&agentv1.Frame{Msg: &agentv1.Frame_HelloAck{HelloAck: ack}})
	case *agentv1.Frame_ClockProbe:
		now := time.Now().UnixNano()
		c.send(&agentv1.Frame{Msg: &agentv1.Frame_ClockReply{ClockReply: &agentv1.ClockReply{Id: m.ClockProbe.Id, T1Ns: m.ClockProbe.T1Ns, T2Ns: now, T3Ns: now}}})
	case *agentv1.Frame_Batch:
		raw, _ := proto.Marshal(m.Batch)
		b, err := batch.Decode(raw)
		s.mu.Lock()
		s.Batches++
		if err == nil {
			s.Received = append(s.Received, b)
		}
		if m.Batch.Seq > s.held[c.boot] {
			s.held[c.boot] = m.Batch.Seq
		}
		s.mu.Unlock()
		c.send(&agentv1.Frame{Msg: &agentv1.Frame_Ack{Ack: &agentv1.Ack{UpToSeq: m.Batch.Seq}}})
	case *agentv1.Frame_RenewRequest:
		der, err := s.CA.Sign(m.RenewRequest.GetCsrDer(), c.node, s.NotBefore(), s.Lifetime)
		if err != nil {
			c.send(reject(errcode.AgentCertRevoked))
			return false
		}
		s.mu.Lock()
		s.Renewed++
		s.mu.Unlock()
		c.send(&agentv1.Frame{Msg: &agentv1.Frame_RenewOk{RenewOk: &agentv1.RenewOK{CertificateDer: der}}})
	case *agentv1.Frame_InstructionResult:
		s.mu.Lock()
		s.Results = append(s.Results, m.InstructionResult)
		s.mu.Unlock()
	case *agentv1.Frame_MediaChunk:
		s.mu.Lock()
		s.Chunks = append(s.Chunks, m.MediaChunk)
		s.mu.Unlock()
	case *agentv1.Frame_Ping:
		c.send(&agentv1.Frame{Msg: &agentv1.Frame_Pong{Pong: &agentv1.Pong{SentNs: m.Ping.GetSentNs()}}})
	}
	return true
}

func (s *Server) enroll(tc *tls.Conn) {
	c := &conn{c: tc}
	var f agentv1.Frame
	if transport.NewReader(tc).Read(&f) != nil {
		return
	}
	req := f.GetEnrollRequest()
	if req == nil {
		return
	}
	s.mu.Lock()
	tok := s.tokens[string(req.GetTokenId())]
	var code errcode.Code
	switch {
	case tok == nil || !bytes.Equal(tok.secret, req.GetSecret()):
		code = errcode.AgentTokenUnknown
	case tok.used:
		code = errcode.AgentTokenUsed
	case time.Now().After(tok.expires):
		code = errcode.AgentTokenExpired
	default:
		tok.used = true
		s.nodes++
	}
	node := fmt.Sprintf("00000000-0000-4000-8000-%012d", s.nodes)
	s.mu.Unlock()
	if code.Number != 0 {
		c.send(reject(code))
		return
	}
	der, err := s.CA.Sign(req.GetCsrDer(), node, s.NotBefore(), s.Lifetime)
	if err != nil {
		c.send(reject(errcode.AgentTokenUnknown))
		return
	}
	s.mu.Lock()
	s.Enrolled = append(s.Enrolled, node)
	s.mu.Unlock()
	c.send(&agentv1.Frame{Msg: &agentv1.Frame_EnrollOk{EnrollOk: &agentv1.EnrollOK{
		NodeId: node, CertificateDer: der, CaChainDer: [][]byte{s.CA.Cert.Raw},
	}}})
}
