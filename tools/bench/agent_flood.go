// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"time"
)

// The SIP flood benchmark (spec 001 SC-005, profile sip-flood) sends
// flood.requests_per_s SIP requests from one source to a SIP responder on
// the loopback interface while a prober sends flood.invites_per_s test
// INVITEs and times each 100 Trying. It runs once without the agent and
// once with `aztarn agent run` capturing the loopback interface, and
// reports the agent's CPU and how much the p95 INVITE-to-provisional time
// grew. It needs root in a network namespace (unshare -rn).
//
// AZTARN_BENCH_FLOOD_S shortens each run for a smoke test.
func init() {
	RegisterSystem(SystemBench{
		Name:    "agent-flood",
		Budgets: []string{"agent.flood_cpu", "agent.flood_latency"},
		Run:     runFloodBench,
		Named:   true,
	})
}

const (
	floodResponder = "127.0.0.1:5060"
	floodSource    = "127.0.0.3:5070"
	probeSource    = "127.0.0.2:5062"
	probeTimeout   = 500 * time.Millisecond
)

// floodRun runs the flood and the prober for d and returns the probe
// times; during reaches the agent while both run.
func floodRun(ctx context.Context, f Flood, d time.Duration, during func(context.Context) error) ([]float64, uint64, error) {
	srv, err := net.ListenPacket("udp", floodResponder)
	if err != nil {
		return nil, 0, err
	}
	rctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	go respond(rctx, srv)
	fc, err := net.ListenPacket("udp", floodSource)
	if err != nil {
		return nil, 0, err
	}
	defer fc.Close()
	pc, err := net.ListenPacket("udp", probeSource)
	if err != nil {
		return nil, 0, err
	}
	sent := make(chan uint64, 1)
	go func() { sent <- flood(rctx, fc, srv.LocalAddr(), f.RequestsPerS) }()
	errc := make(chan error, 1)
	go func() {
		if during == nil {
			errc <- nil
			return
		}
		errc <- during(rctx)
	}()
	lat := probe(rctx, pc, srv.LocalAddr(), f.InvitesPerS, probeTimeout)
	n := <-sent
	if err := <-errc; err != nil {
		return nil, n, err
	}
	return lat, n, nil
}

func runFloodBench(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	if os.Geteuid() != 0 {
		return nil, fmt.Errorf("sip flood benchmark: needs root in a network namespace (unshare -rn)")
	}
	f := env.Profile.Flood
	if f.RequestsPerS <= 0 || f.InvitesPerS <= 0 || f.DurationS <= 0 {
		return nil, fmt.Errorf("sip flood benchmark: profile %s has no flood section", env.Profile.Name)
	}
	d := time.Duration(f.DurationS) * time.Second
	if s, err := strconv.Atoi(os.Getenv("AZTARN_BENCH_FLOOD_S")); err == nil && s > 0 {
		d = time.Duration(s) * time.Second
	}
	if out, err := exec.CommandContext(ctx, "ip", "link", "set", "lo", "up").CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ip link set lo up: %v: %s", err, out)
	}
	dir, err := os.MkdirTemp("", "aztarn-bench-flood")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	without, sent0, err := floodRun(ctx, f, d, nil)
	if err != nil {
		return nil, err
	}
	agent, _, stop, err := startBenchAgent(ctx, env, dir, "lo")
	if err != nil {
		return nil, err
	}
	defer stop()
	select { // enrollment is local; give the agent time to start capturing
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(5 * time.Second):
	}
	var usage *Usage
	with, sent1, err := floodRun(ctx, f, d, func(rctx context.Context) error {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		var err error
		usage, err = MeasureWindow(rctx, ProcOf(agent.Process.Pid), d-time.Second, time.Second, func(ctx context.Context) bool {
			select {
			case <-ctx.Done():
				return false
			case <-t.C:
				return true
			}
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	if agent.ProcessState != nil {
		return nil, fmt.Errorf("sip flood benchmark: the agent exited: %v", agent.ProcessState)
	}
	fmt.Fprintf(os.Stderr, "sip flood: %d and %d requests; p95 %.3f ms without the agent, %.3f ms with it (%d and %d probes)\n",
		sent0, sent1, percentile(without, 95), percentile(with, 95), len(without), len(with))
	return []Measurement{
		{BudgetID: "agent.flood_cpu", Values: usage.CPUPercent, Reduce: "mean"},
		{BudgetID: "agent.flood_latency", Values: []float64{latencyDelta(without, with)}, Reduce: "last"},
	}, nil
}
