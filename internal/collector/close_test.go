// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/ingest"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// startRuntime serves a runtime until the test stops it with the
// returned function.
func startRuntime(t *testing.T, extra string) (*Runtime, func() error, *syncBuf) {
	t.Helper()
	cfg, path := testConfig(t, extra)
	logs := &syncBuf{}
	rt, err := New(cfg, path, logs, clock.Real())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- rt.Serve(ctx) }()
	select {
	case <-rt.StartedC():
	case err := <-done:
		t.Fatalf("not started: %v\n%s", err, logs.String())
	}
	stopped := false
	stop := func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancel()
		return <-done
	}
	t.Cleanup(func() { _ = stop() })
	return rt, stop, logs
}

// routeInvite routes an initial INVITE of callID captured now.
func routeInvite(t *testing.T, rt *Runtime, callID string) {
	t.Helper()
	raw := "INVITE sip:5550002@example.org SIP/2.0\r\nVia: SIP/2.0/UDP 192.0.2.10;branch=z9hG4bK-" + callID + "\r\n" +
		"From: <sip:5550001@example.com>;tag=f\r\nTo: <sip:5550002@example.org>\r\nCall-ID: " + callID + "\r\nCSeq: 1 INVITE\r\nContent-Length: 0\r\n\r\n"
	it, err := ingest.NewSIP(ingest.SourceAgent, "edge-a", time.Now().UnixNano(), netip.MustParseAddrPort("192.0.2.10:5060"),
		netip.MustParseAddrPort("198.51.100.20:5060"), agentv1.Transport_TRANSPORT_UDP, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Router.Route(context.Background(), it); err != nil {
		t.Fatal(err)
	}
}

// A stop closes active calls with collector_shutdown and writes them and
// the open aggregate minutes before the process ends.
//
// Requirements: 002/FR-030, 002/FR-011
func TestGracefulStop(t *testing.T) {
	rt, stop, logs := startRuntime(t, "")
	for _, id := range []string{"s1@example.com", "s2@example.com", "s3@example.com"} {
		routeInvite(t, rt, id)
	}
	waitUntil(t, func() bool { return rt.Metrics.Gauge("collector_active_calls").Value() == 3 })
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	var calls []string
	aggregates := 0
	for _, r := range rt.Sink.Records() {
		switch r := r.(type) {
		case *writeq.CallRecord:
			if r.CloseReason != assembly.CloseShutdown {
				t.Errorf("call %s closed with %q", r.CallID, r.CloseReason)
			}
			calls = append(calls, r.CallID)
		case *writeq.AggregateRows:
			for _, row := range r.Rows {
				aggregates += int(row.Count)
			}
		}
	}
	slices.Sort(calls)
	if !slices.Equal(calls, []string{"s1@example.com", "s2@example.com", "s3@example.com"}) || aggregates != 3 {
		t.Errorf("stored calls %v, aggregate count %d\n%s", calls, aggregates, logs.String())
	}
	if n := rt.Metrics.Counter("collector_calls_closed_total", assembly.CloseShutdown).Value(); n != 3 {
		t.Errorf("%d closes counted", n)
	}
}

// failSink refuses every write.
type failSink struct{}

func (failSink) Write(context.Context, []writeq.Record) error { return errors.New("sink down") }
func (failSink) Ready(context.Context) error                  { return errors.New("sink down") }

// With the sink down, /readyz names it, and a stop gives up after
// shutdown.timeout and counts what was not written.
//
// Requirements: 002/FR-030, 002/FR-023
func TestStopDrainTimeout(t *testing.T) {
	rt, stop, logs := startRuntime(t, "shutdown: {timeout: 1s}\n")
	rt.Queue.SetSink(failSink{})
	if f := rt.failing(); !slices.Contains(f, observe.ReadySink) {
		t.Errorf("failing %v", f)
	}
	routeInvite(t, rt, "d1@example.com")
	waitUntil(t, func() bool { return rt.Metrics.Gauge("collector_active_calls").Value() == 1 })
	start := time.Now()
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("stop took %v", d)
	}
	// The call record, the aggregate flush and the statistics of quality.
	if n := rt.Metrics.Counter("collector_drops_total", writeq.ReasonShutdownTimeout).Value(); n != 3 {
		t.Errorf("%d records counted as not written\n%s", n, logs.String())
	}
}
