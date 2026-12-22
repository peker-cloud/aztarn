// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/sip"
)

// The flood and probe messages are valid SIP, and the responder answers
// INVITE with 100 Trying and anything else with 200 OK.
//
// Requirements: 001/FR-009
func TestFloodMessages(t *testing.T) {
	var m sip.Message
	for _, b := range [][]byte{floodRequest(7, "192.0.2.1:5060"), probeInvite(9, "192.0.2.1:5060"), reply(probeInvite(9, "x")), reply(floodRequest(7, "x"))} {
		if _, err := sip.Parse(b, &m, sip.Limits{}, false); err != nil {
			t.Fatalf("%v:\n%s", err, b)
		}
	}
	if r := reply(probeInvite(9, "x")); !bytes.HasPrefix(r, []byte("SIP/2.0 100 Trying")) {
		t.Errorf("INVITE answered %q", r[:20])
	}
	if r := reply(floodRequest(7, "x")); !bytes.HasPrefix(r, []byte("SIP/2.0 200 OK")) {
		t.Errorf("OPTIONS answered %q", r[:20])
	}
	if n, ok := callIDNumber(reply(probeInvite(42, "x"))); !ok || n != 42 {
		t.Errorf("call ID number %d %v", n, ok)
	}
	if _, ok := callIDNumber(reply(floodRequest(42, "x"))); ok {
		t.Error("a flood response counted as a probe")
	}
}

// Requirements: 001/FR-009
func TestPercentileAndDelta(t *testing.T) {
	xs := make([]float64, 100)
	for i := range xs {
		xs[i] = float64(i + 1)
	}
	if p := percentile(xs, 95); p != 95 {
		t.Errorf("p95 %v", p)
	}
	if percentile(nil, 95) != 0 || percentile([]float64{3}, 95) != 3 {
		t.Error("edge cases")
	}
	with := make([]float64, 100)
	for i := range with {
		with[i] = xs[i] * 1.04
	}
	if d := latencyDelta(xs, with); d < 3.99 || d > 4.01 {
		t.Errorf("delta %v", d)
	}
}

// A short loopback run: the flooder reaches its rate and every probe gets
// its 100 Trying.
//
// Requirements: 001/FR-009
func TestFloodLoopback(t *testing.T) {
	srv, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	go respond(ctx, srv)
	fc, _ := net.ListenPacket("udp", "127.0.0.1:0")
	defer fc.Close()
	pc, _ := net.ListenPacket("udp", "127.0.0.1:0")
	sent := make(chan uint64, 1)
	go func() { sent <- flood(ctx, fc, srv.LocalAddr(), 2000) }()
	lat := probe(ctx, pc, srv.LocalAddr(), 50, 200*time.Millisecond)
	if n := <-sent; n < 1500 || n > 2100 {
		t.Errorf("flood sent %d in 1 s at 2000/s", n)
	}
	if len(lat) < 40 || percentile(lat, 95) >= 200 {
		t.Errorf("%d probes, p95 %v ms", len(lat), percentile(lat, 95))
	}
}

// The sip-flood profile carries the SC-005 load and runs only the flood
// benchmark; other profiles never run a named benchmark.
//
// Requirements: 001/FR-009
func TestFloodProfile(t *testing.T) {
	p, err := LoadProfile(repo + "/bench/profiles/sip-flood.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if p.Flood.RequestsPerS != 10000 || p.Flood.InvitesPerS <= 0 || p.Flood.DurationS <= 0 {
		t.Errorf("flood %+v", p.Flood)
	}
	ref, _ := LoadProfile(repo + "/bench/profiles/reference.yaml")
	flood, agent := SystemBench{Name: "agent-flood", Named: true}, SystemBench{Name: "agent"}
	if !selected(p, flood) || selected(p, agent) || selected(ref, flood) || !selected(ref, agent) {
		t.Error("benchmark selection")
	}
	budgets, _ := LoadBudgets(repo + "/bench/budgets.yaml")
	want := map[string]float64{"agent.flood_cpu": 2, "agent.flood_latency": 5}
	for _, b := range budgets {
		if v, ok := want[b.ID]; ok {
			if b.Value != v || b.Comparator != "le" || b.Source != "spec 001 SC-005" {
				t.Errorf("%+v", b)
			}
			delete(want, b.ID)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing budgets %v", want)
	}
}
