// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package clocksync

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	agentv1 "github.com/peker-cloud/aztarn/internal/proto/agent/v1"
)

// Requirements: 001/FR-015
func TestTimexMapping(t *testing.T) {
	cases := []struct {
		name   string
		ret    int
		status int32
		offset int64
		sync   bool
		offUs  int64
	}{
		{"synchronized", 0, 0x0001, 250, true, 250},
		{"unsync bit", 0, staUnsync, 0, false, 0},
		{"time error", timeError, 0, 0, false, 0},
		{"nanosecond offset", 0, staNano, 250_000, true, 250},
	}
	for _, tc := range cases {
		s := FromTimex(tc.ret, tc.status, 12, 34, tc.offset)
		if !s.Known || s.Synchronized != tc.sync || s.KernelOffsetUs != tc.offUs || s.EstimatedErrorUs != 12 || s.MaxErrorUs != 34 {
			t.Errorf("%s: %+v", tc.name, s)
		}
	}
	// Unknown status and no probe: every field absent.
	p := Proto(Status{}, Offset{}, nil)
	if p.Synchronized != nil || p.EstimatedErrorUs != nil || p.CollectorOffsetNs != nil || p.RoundTripNs != nil || len(p.Steps) != 0 {
		t.Errorf("unknown values sent: %+v", p)
	}
	p = Proto(FromTimex(timeError, 0, 1, 2, 3), Offset{OffsetNs: -5, RoundTripNs: 9, At: 7, Samples: 8}, []Step{{At: 1, Size: 2}})
	if p.GetSynchronized() || p.Synchronized == nil || p.GetCollectorOffsetNs() != -5 || p.GetProbeAtNs() != 7 || len(p.Steps) != 1 {
		t.Errorf("known values: %+v", p)
	}
}

// Requirements: 001/FR-016
func TestOffsetBestOfEight(t *testing.T) {
	const skew = int64(3 * time.Millisecond) // collector ahead of the agent
	r := NewRound(100)
	var probes []*agentv1.ClockProbe
	now := int64(1_000_000_000)
	for {
		p, ok := r.Next(now)
		if !ok {
			break
		}
		probes = append(probes, p)
		now += int64(ProbeSpacing)
	}
	if len(probes) != ProbesPerRound {
		t.Fatalf("%d probes", len(probes))
	}
	// Asymmetric delays; probe 5 has the lowest round trip (1 ms each way).
	delays := []int64{20, 9, 14, 30, 7, 1, 12, 8}
	var done bool
	for i, p := range probes {
		d := delays[i] * int64(time.Millisecond)
		t2 := p.T1Ns + skew + d
		t3 := t2 + int64(100*time.Microsecond)
		t4 := t3 - skew + d/2*2
		// A stale reply from another round and a duplicate are ignored.
		r.Reply(&agentv1.ClockReply{Id: 7, T1Ns: p.T1Ns, T2Ns: 1, T3Ns: 2}, t4)
		done = r.Reply(&agentv1.ClockReply{Id: p.Id, T1Ns: p.T1Ns, T2Ns: t2, T3Ns: t3}, t4)
		r.Reply(&agentv1.ClockReply{Id: p.Id, T1Ns: p.T1Ns, T2Ns: t2, T3Ns: t3}, t4)
	}
	res := r.Result()
	if !done || res.Samples != 8 || res.OffsetNs != skew || res.RoundTripNs != 2*int64(time.Millisecond) {
		t.Errorf("result %+v done %v", res, done)
	}
	if empty := NewRound(0).Result(); empty.Samples != 0 {
		t.Error("estimate without replies")
	}
}

// Requirements: 001/FR-015
func TestStepDetection(t *testing.T) {
	wall := clock.NewFake(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))
	mono := int64(0)
	var d StepDetector
	tick := func(extra time.Duration) (Step, bool) {
		wall.Advance(time.Second + extra)
		mono += int64(time.Second)
		return d.Observe(wall.Now().UnixNano(), mono)
	}
	d.Observe(wall.Now().UnixNano(), mono)
	if _, ok := tick(40 * time.Millisecond); ok {
		t.Error("40 ms slew reported as a step")
	}
	if s, ok := tick(-200 * time.Millisecond); !ok || s.Size != -int64(200*time.Millisecond) {
		t.Errorf("backward step %+v", s)
	}
	if s, ok := tick(2 * time.Second); !ok || s.Size != int64(2*time.Second) || s.At != wall.Now().UnixNano() {
		t.Errorf("forward step %+v", s)
	}
	if got := d.Take(); len(got) != 2 || d.Take() != nil {
		t.Errorf("steps %+v", got)
	}
	for range MaxSteps + 3 {
		tick(time.Second)
	}
	if len(d.Take()) != MaxSteps || d.Dropped != 3 {
		t.Errorf("bounded steps, dropped %d", d.Dropped)
	}
}
