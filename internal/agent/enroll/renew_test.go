// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package enroll_test

import (
	"context"
	"crypto/x509"
	"path/filepath"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/enroll/enrolltest"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
)

// Requirements: 001/FR-017
func TestRenewAt(t *testing.T) {
	nb := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := &x509.Certificate{NotBefore: nb, NotAfter: nb.Add(90 * 24 * time.Hour)}
	if got := enroll.RenewAt(c); !got.Equal(nb.Add(60 * 24 * time.Hour)) {
		t.Fatalf("renew at %v", got)
	}
}

// The certificate is renewed at two thirds of its lifetime over the
// session, with a new key, and the new identity is written and used.
//
// Requirements: 001/FR-017
func TestRenewal(t *testing.T) {
	srv := enrolltest.New(t)
	// Lifetime 3 h, issued 2 h 1 min ago: past two thirds.
	srv.Lifetime = 3 * time.Hour
	srv.NotBefore = func() time.Time { return time.Now().Add(-2*time.Hour - time.Minute) }
	cr, err := client().Enroll(context.Background(), "", srv.Token(time.Now().Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "id")
	if err := enroll.Write(dir, cr); err != nil {
		t.Fatal(err)
	}
	cfg, node, err := transport.LoadTLS(dir, "collector.example.com")
	if err != nil {
		t.Fatal(err)
	}
	r, err := enroll.NewRenewer(dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Due(time.Now()) {
		t.Fatal("renewal not due past two thirds")
	}
	oldKey, _ := enroll.LoadKey(dir)
	// The renewed certificate starts now: not due again.
	srv.NotBefore = func() time.Time { return time.Now().Add(-time.Minute) }
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := transport.NewSession(transport.Config{
		Address: srv.Addr, TLS: cfg, NodeID: node, BootID: "b", Queue: transport.NewQueue(1 << 20),
		Renew: r, OnRenew: func(err error) { done <- err },
	})
	go s.Run(ctx)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("no renewal")
	}
	cancel()
	newKey, err := enroll.LoadKey(dir)
	if err != nil || newKey.Equal(oldKey) {
		t.Fatalf("key not replaced: %v", err)
	}
	if r.Due(time.Now()) || r.Current().NotBefore.Before(time.Now().Add(-2*time.Minute)) {
		t.Fatal("renewed certificate not in use")
	}
	if _, n2, err := transport.LoadTLS(dir, "collector.example.com"); err != nil || n2 != node {
		t.Fatalf("renewed identity: %q %v", n2, err)
	}
	// A new session presents the renewed certificate.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	s2 := transport.NewSession(transport.Config{Address: srv.Addr, TLS: cfg, NodeID: node, BootID: "b", Queue: transport.NewQueue(1 << 20)})
	go s2.Run(ctx2)
	for !s2.Connected() {
		if ctx2.Err() != nil {
			t.Fatal("no session with the renewed certificate")
		}
		time.Sleep(10 * time.Millisecond) //aztarn:allow-sleep polls a real TLS session
	}
}
