// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package observe_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

func readyz(t *testing.T, s *observe.Server) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	b, _ := io.ReadAll(w.Result().Body)
	return w.Code, string(b)
}

// /readyz reports a failing sink and a write queue above
// observe.ready_queue_pct, and recovers with them.
//
// Requirements: 002/FR-023, 003/FR-012
func TestReadyConditions(t *testing.T) {
	sink := writeq.NewMemSink(0)
	q := writeq.New(sink, writeq.Options{MaxBytes: 1000, Batch: 500, Clock: clock.NewFake(time.Unix(0, 0))})
	agents := true
	pct, paused := 80, false
	r := observe.Readiness{Sink: q.Ready, QueueFill: q.Fill, QueuePct: func() int { return pct }, Agents: func() bool { return agents }, Paused: func() bool { return paused }}
	s := observe.NewServer(metrics.New(), r.Failing)

	if code, body := readyz(t, s); code != 200 {
		t.Fatalf("ready: %d %s", code, body)
	}
	sink.SetFail(errors.New("down"))
	q.Push(&writeq.CallRecord{Detail: make([]byte, 300)}) // 300 + 512 bytes: above 80 %
	agents = false
	if code, body := readyz(t, s); code != 503 || body != `{"failing":["sink","write_queue","agent_listener"]}`+"\n" {
		t.Fatalf("failing: %d %s", code, body)
	}
	sink.SetFail(nil)
	pct = 90
	agents = true
	if code, body := readyz(t, s); code != 200 {
		t.Fatalf("recovered: %d %s", code, body)
	}
	paused = true
	if code, body := readyz(t, s); code != 503 || body != `{"failing":["storage_paused"]}`+"\n" {
		t.Fatalf("paused: %d %s", code, body)
	}
	if err := q.Drain(context.Background()); err != 0 || q.Fill() != 0 {
		t.Errorf("drain: %d, fill %v", err, q.Fill())
	}
}
