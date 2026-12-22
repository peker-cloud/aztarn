// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pki

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"testing"
)

// handshake runs one mutual TLS exchange over an in-memory connection and
// returns what the server saw: the client's common name and the ALPN
// protocol. A pipe gives the same handshake as loopback without needing
// socket permissions.
func handshake(t *testing.T, server, client *tls.Config) (string, error) {
	t.Helper()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	seen := make(chan string, 1)
	go func() {
		s := tls.Server(b, server)
		if err := s.Handshake(); err != nil {
			seen <- ""
			b.Close()
			return
		}
		st := s.ConnectionState()
		seen <- st.PeerCertificates[0].Subject.CommonName + "|" + st.NegotiatedProtocol
		_, _ = s.Write([]byte("pong")) // the server speaks first: no write/write deadlock on the pipe
	}()
	c := tls.Client(a, client)
	if err := c.Handshake(); err != nil {
		return "", err
	}
	buf := make([]byte, 4) // a rejected client certificate arrives here as an alert
	if _, err := io.ReadFull(c, buf); err != nil {
		return "", err
	}
	if c.ConnectionState().Version != tls.VersionTLS13 {
		return "", errors.New("not TLS 1.3")
	}
	return <-seen, nil
}

// Requirements: 012/FR-001
func TestMutualTLSHandshake(t *testing.T) {
	ca := New(t)
	srv := ca.ServerConfig(ca.Server(t), "aztarn-agent/1")
	cli := ca.ClientConfig(ca.Client(t, "agent-01"), "127.0.0.1", "aztarn-agent/1")
	got, err := handshake(t, srv, cli)
	if err != nil {
		t.Fatal(err)
	}
	if got != "agent-01|aztarn-agent/1" {
		t.Errorf("server saw %q", got)
	}
}

// Requirements: 012/FR-001
func TestForeignCertificatesAreRejected(t *testing.T) {
	ca, other := New(t), New(t)
	srv := ca.ServerConfig(ca.Server(t))
	if _, err := handshake(t, srv, ca.ClientConfig(other.Client(t, "intruder"), "localhost")); err == nil {
		t.Error("client certificate from another CA was accepted")
	}
	foreignServer := other.ServerConfig(other.Server(t))
	if _, err := handshake(t, foreignServer, ca.ClientConfig(ca.Client(t, "agent"), "localhost")); err == nil {
		t.Error("server certificate from another CA was trusted")
	}
}
