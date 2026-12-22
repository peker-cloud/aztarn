// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package observe

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
)

// ReadyCheck returns the names of the failing readiness conditions
// (`sink`, `write_queue`, `agent_listener`); none means ready.
type ReadyCheck func() []string

// Server serves /healthz, /readyz and /metrics (contracts/metrics.md).
type Server struct {
	reg   *metrics.Registry
	ready ReadyCheck
	srv   *http.Server
	ln    net.Listener
}

// NewServer returns a server for reg; ready may be nil (always ready).
func NewServer(reg *metrics.Registry, ready ReadyCheck) *Server {
	s := &Server{reg: reg, ready: ready}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("GET /metrics", s.metrics)
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second}
	return s
}

// Handler returns the HTTP handler, for tests.
func (s *Server) Handler() http.Handler { return s.srv.Handler }

// Listen binds addr; Serve then answers on it.
func (s *Server) Listen(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.ln = ln
	return nil
}

// Addr returns the bound address.
func (s *Server) Addr() net.Addr { return s.ln.Addr() }

// Serve answers until Shutdown.
func (s *Server) Serve() error {
	if err := s.srv.Serve(s.ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Shutdown stops the server.
func (s *Server) Shutdown(ctx context.Context) error { return s.srv.Shutdown(ctx) }

func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) readyz(w http.ResponseWriter, _ *http.Request) {
	var failing []string
	if s.ready != nil {
		failing = s.ready()
	}
	w.Header().Set("Content-Type", "application/json")
	if len(failing) > 0 {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string][]string{"failing": failing})
		return
	}
	_, _ = w.Write([]byte("{\"ready\":true}\n"))
}

func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	s.reg.UpdateProcess()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_ = s.reg.WriteText(w)
}
