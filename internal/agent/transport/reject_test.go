// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transport_test

import (
	"context"
	"crypto/tls"
	"path/filepath"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/enroll/enrolltest"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/testkit/pki"
)

// enrolled enrolls a node against srv and returns its identity directory.
func enrolled(t *testing.T, srv *enrolltest.Server) (string, string) {
	t.Helper()
	cr, err := (&enroll.Client{Hostname: "node.example.com"}).Enroll(context.Background(), "", srv.Token(time.Now().Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "id")
	if err := enroll.Write(dir, cr); err != nil {
		t.Fatal(err)
	}
	return dir, cr.NodeID
}

func session(t *testing.T, srv *enrolltest.Server, dir string) *transport.Session {
	t.Helper()
	cfg, node, err := transport.LoadTLS(dir, "collector.example.com")
	if err != nil {
		t.Fatal(err)
	}
	return transport.NewSession(transport.Config{
		Address: srv.Addr, TLS: cfg, NodeID: node, BootID: "boot", Queue: transport.NewQueue(1 << 20),
	})
}

// A revoked certificate, whether refused with Reject{AZ-1013} or with a
// TLS alert, ends the session with AZ-1013.
//
// Requirements: 001/FR-017
func TestRevoked(t *testing.T) {
	srv := enrolltest.New(t)
	dir, node := enrolled(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	srv.Revoke(node)
	if err := session(t, srv, dir).Run(ctx); !errcode.Is(err, errcode.AgentCertRevoked) {
		t.Fatalf("Reject: %v", err)
	}

	// A certificate from another CA: the collector answers with a TLS alert.
	other := pki.New(t)
	cfg, _, err := transport.LoadTLS(dir, "collector.example.com")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Certificates = []tls.Certificate{other.Client(t, node)}
	s := transport.NewSession(transport.Config{Address: srv.Addr, TLS: cfg, NodeID: node, BootID: "boot", Queue: transport.NewQueue(1 << 20)})
	if err := s.Run(ctx); !errcode.Is(err, errcode.AgentCertRevoked) {
		t.Fatalf("TLS alert: %v", err)
	}
}
