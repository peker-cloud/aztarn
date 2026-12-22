// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package observe

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
)

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	b, _ := io.ReadAll(rec.Result().Body)
	return rec.Code, string(b)
}

// Requirements: 002/FR-022, 002/FR-023
func TestEndpoints(t *testing.T) {
	reg := metrics.New()
	reg.Gauge("collector_active_calls").Set(3)
	var failing []string
	s := NewServer(reg, func() []string { return failing })
	h := s.Handler()
	if code, body := get(t, h, "/healthz"); code != 200 || body != "ok\n" {
		t.Errorf("healthz: %d %q", code, body)
	}
	if code, body := get(t, h, "/readyz"); code != 200 || !strings.Contains(body, "true") {
		t.Errorf("readyz: %d %q", code, body)
	}
	failing = []string{"sink", "write_queue"}
	if code, body := get(t, h, "/readyz"); code != 503 || !strings.Contains(body, `{"failing":["sink","write_queue"]}`) {
		t.Errorf("readyz failing: %d %q", code, body)
	}
	if code, body := get(t, h, "/metrics"); code != 200 || !strings.Contains(body, "collector_active_calls 3\n") || !strings.Contains(body, "collector_go_heap_bytes") {
		t.Errorf("metrics: %d %q", code, body)
	}
	if code, _ := get(t, h, "/other"); code != 404 {
		t.Errorf("unknown path: %d", code)
	}
}

// Requirements: 002/FR-023
func TestListenServeShutdown(t *testing.T) {
	s := NewServer(metrics.New(), nil)
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	resp, err := http.Get("http://" + s.Addr().String() + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if err := s.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("serve: %v", err)
	}
}
