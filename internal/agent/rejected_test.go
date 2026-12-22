// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/agent/config"
	"github.com/peker-cloud/aztarn/internal/agent/enroll"
	"github.com/peker-cloud/aztarn/internal/agent/enroll/enrolltest"
	"github.com/peker-cloud/aztarn/internal/agent/transport"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A revoked certificate leaves the agent idle with backoff in the
// rejected state, logging AZ-1013 once per backoff step even with several
// collector addresses.
//
// Requirements: 001/FR-017
func TestRejectedState(t *testing.T) {
	srv := enrolltest.New(t)
	cr, err := (&enroll.Client{Hostname: "n"}).Enroll(context.Background(), "", srv.Token(time.Now().Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "id")
	if err := enroll.Write(dir, cr); err != nil {
		t.Fatal(err)
	}
	srv.Revoke(cr.NodeID)
	tlsCfg, node, err := transport.LoadTLS(dir, "collector.example.com")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Collector.Addresses = []string{srv.Addr, srv.Addr}
	logs := &syncBuf{}
	rt, err := NewRuntime(cfg, Deps{
		Log: slog.New(slog.NewTextHandler(logs, nil)),
		TLS: transport.Config{TLS: tlsCfg, NodeID: node, BootID: "b"},
	}, node, "b")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3500*time.Millisecond)
	defer cancel()
	rt.sender(ctx) // attempts at about 0 s, 1 s and 3 s
	if rt.EnrollmentState() != StateRejected {
		t.Fatalf("state %s", rt.EnrollmentState())
	}
	n := 0
	for _, l := range strings.Split(logs.String(), "\n") {
		if strings.Contains(l, "code=AZ-1013") {
			n++
		}
	}
	var attempts int
	srv.Snapshot(func(s *enrolltest.Server) { attempts = len(s.Hellos) })
	if n == 0 || n != attempts || attempts > 3 {
		t.Fatalf("%d AZ-1013 lines for %d attempts:\n%s", n, attempts, logs.String())
	}
}
