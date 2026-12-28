// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package platform

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/correlation"
)

// States of a source.
const (
	Connected  = "connected"
	Connecting = "connecting"
	Refused    = "refused"
	Off        = "off"
)

// Reasons why a connection ended or did not begin.
const (
	ReasonAccount     = "account"     // the user or the secret was refused
	ReasonCertificate = "certificate" // it is not valid for the address
	ReasonSecret      = "secret"      // it cannot be read
	ReasonUnreachable = "unreachable"
	ReasonTimeout     = "timeout"
	ReasonClosed      = "closed"
	ReasonInvalid     = "invalid" // it does not speak the protocol
)

// Reasons lists every reason.
var Reasons = []string{ReasonAccount, ReasonCertificate, ReasonSecret, ReasonUnreachable, ReasonTimeout, ReasonClosed, ReasonInvalid}

const (
	// answerIn is how long a platform has to accept the connection and the
	// account.
	answerIn = 10 * time.Second
	// Attempts are further apart each time. A refused account is not tried
	// again soon: a platform can block whoever insists.
	firstWait, lastWait = time.Second, time.Minute
	maxMessage          = 200 // of a text of the platform
)

// NoticeKind says what a Notice is about.
type NoticeKind int

// The notices.
const (
	NoticeRefused      NoticeKind = iota + 1 // AZ-1610
	NoticeSilent                             // AZ-1611
	NoticeWithoutCalls                       // AZ-1612
)

// Notice is something that who administers the platform should know. It is
// given once, until the connection works again.
type Notice struct {
	Kind   NoticeKind
	Reason string
	Detail string
}

// Options of a Source.
type Options struct {
	Name, Address string
	// TLS returns the settings of a connection; nil: without encryption.
	TLS  func() (*tls.Config, error)
	User string
	// Secret is read for each connection, and never kept.
	Secret func() (string, error)
	Clock  clock.Clock
	// Give gets what the platform says that belongs together.
	Give func(*correlation.Given)
	// Changed is called when the state changes, and Failed for each
	// connection that ended or did not begin.
	Changed func()
	Failed  func(reason string)
	Notice  func(Notice)
}

// Status is the state of a source.
type Status struct {
	State  string
	Since  time.Time
	LastAt time.Time // of its last event; zero: none
	Error  string    // why it is not connected
}

// Source is a connection to a platform, which it opens again by itself.
type Source struct {
	o   Options
	max int // channels

	mu     sync.Mutex
	status Status

	told map[NoticeKind]bool // only of Run
}

// New returns a source that is not connected.
func New(o Options) *Source {
	return &Source{o: o, max: MaxChannels, status: Status{State: Connecting, Since: o.Clock.Now()}, told: map[NoticeKind]bool{}}
}

// Status returns its state.
func (s *Source) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Source) set(state, why string) {
	s.mu.Lock()
	changed := s.status.State != state
	if changed {
		s.status.State, s.status.Since = state, s.o.Clock.Now()
	}
	s.status.Error = why
	s.mu.Unlock()
	if changed {
		s.o.Changed()
	}
}

// failure is why a connection ended.
type failure struct {
	reason string
	err    error
}

func (f *failure) Error() string { return f.err.Error() }

func because(reason string, err error) *failure {
	var late net.Error
	if errors.As(err, &late) && late.Timeout() {
		reason = ReasonTimeout
	}
	return &failure{reason, err}
}

// Run keeps the connection until ctx ends.
func (s *Source) Run(ctx context.Context) {
	defer s.set(Off, "")
	wait := firstWait
	for {
		worked, f := s.connect(ctx)
		if ctx.Err() != nil {
			return
		}
		if worked {
			wait = firstWait
			clear(s.told)
		}
		s.o.Failed(f.reason)
		kind, state := NoticeSilent, Connecting
		switch f.reason {
		case ReasonAccount, ReasonCertificate, ReasonSecret:
			kind, state, wait = NoticeRefused, Refused, lastWait
		}
		s.set(state, f.Error())
		s.notice(Notice{Kind: kind, Reason: f.reason, Detail: f.Error()})
		t := s.o.Clock.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C():
		}
		wait = min(2*wait, lastWait)
	}
}

func (s *Source) notice(n Notice) {
	if !s.told[n.Kind] {
		s.told[n.Kind] = true
		s.o.Notice(n)
	}
}

// connect opens a connection and reads it until it ends. It tells whether
// the platform accepted the account.
func (s *Source) connect(ctx context.Context) (worked bool, f *failure) {
	secret, err := s.o.Secret()
	if err != nil {
		return false, because(ReasonSecret, err)
	}
	d := net.Dialer{Timeout: answerIn, KeepAliveConfig: net.KeepAliveConfig{Enable: true, Idle: 30 * time.Second, Interval: 10 * time.Second, Count: 3}}
	conn, err := d.DialContext(ctx, "tcp", s.o.Address)
	if err != nil {
		return false, because(ReasonUnreachable, err)
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	_ = conn.SetDeadline(time.Now().Add(answerIn))
	if s.o.TLS != nil {
		if conn, f = s.encrypt(ctx, conn); f != nil {
			return false, f
		}
	}
	r := newReader(conn)
	if f := s.login(conn, r, secret); f != nil {
		return false, f
	}
	_ = conn.SetDeadline(time.Time{})
	s.set(Connected, "")
	return true, s.follow(r)
}

func (s *Source) encrypt(ctx context.Context, conn net.Conn) (net.Conn, *failure) {
	cfg, err := s.o.TLS()
	if err != nil {
		return nil, because(ReasonCertificate, err)
	}
	if cfg.ServerName == "" {
		cfg.ServerName, _, _ = net.SplitHostPort(s.o.Address)
	}
	c := tls.Client(conn, cfg)
	if err := c.HandshakeContext(ctx); err != nil {
		var invalid *tls.CertificateVerificationError
		var name x509.HostnameError
		if errors.As(err, &invalid) || errors.As(err, &name) {
			return nil, because(ReasonCertificate, err)
		}
		var record tls.RecordHeaderError
		if errors.As(err, &record) {
			return nil, because(ReasonInvalid, err)
		}
		return nil, because(ReasonClosed, err)
	}
	return c, nil
}

// login is the only thing that is ever sent.
func (s *Source) login(conn io.Writer, r *reader, secret string) *failure {
	line, _, _, err := r.next()
	if err != nil {
		return because(ReasonClosed, fmt.Errorf("no greeting: %w", err))
	}
	if !strings.HasPrefix(string(line), "Asterisk Call Manager/") {
		return because(ReasonInvalid, errors.New("it is not the manager interface of Asterisk"))
	}
	if _, err := fmt.Fprintf(conn, "Action: Login\r\nUsername: %s\r\nSecret: %s\r\nEvents: call\r\n\r\n", s.o.User, secret); err != nil {
		return because(ReasonClosed, errors.New("the login could not be sent"))
	}
	for {
		e, err := r.read()
		if err != nil {
			return ended(err)
		}
		switch strings.ToLower(e.response) {
		case "":
			continue
		case "success":
			return nil
		}
		return because(ReasonAccount, errors.New(readable(e.message, secret)))
	}
}

func ended(err error) *failure {
	switch {
	case errors.Is(err, errTooLong):
		return because(ReasonInvalid, err)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return because(ReasonClosed, errors.New("it closed the connection"))
	}
	return because(ReasonClosed, err)
}

// readable is a text of the platform that can be shown.
func readable(text, secret string) string {
	if secret != "" {
		text = strings.ReplaceAll(text, secret, "…")
	}
	text = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	if r := []rune(text); len(r) > maxMessage {
		text = string(r[:maxMessage])
	}
	if text == "" {
		return "the account was refused"
	}
	return text
}

// follow reads events until the connection ends.
func (s *Source) follow(r *reader) *failure {
	channels := newChannels(s.max)
	named := false
	for {
		e, err := r.read()
		if err != nil {
			return ended(err)
		}
		now := s.o.Clock.Now()
		s.mu.Lock()
		s.status.LastAt = now
		s.mu.Unlock()
		named = named || e.from.callID != "" || e.to.callID != ""
		if !named && e.name == "BridgeEnter" && e.from.sip() {
			s.notice(Notice{Kind: NoticeWithoutCalls})
		}
		for _, j := range channels.take(e) {
			s.o.Give(&correlation.Given{Method: correlation.ByPlatform, Source: s.o.Name, Basis: j.basis, Key: j.basis + " " + j.id, At: now, CallIDs: j.callIDs})
		}
	}
}
