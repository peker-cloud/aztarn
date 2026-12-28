// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis/lab"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// relayed is a call through a server: "near" sees the leg of the caller and
// "far" that of the callee. Each lost value is what is missing at the point.
func relayed(l *lab.Lab, near, far uint64) {
	l.Answered("0")
	l.Stream("near", lab.At(lab.A, 10000), lab.At(lab.S, 30000), Caller, 1000, 61000, near)
	l.Stream("far", lab.At(lab.S, 40000), lab.At(lab.B, 20000), Caller, 1005, 61005, far)
}

// Requirements: 006/FR-007
func TestSegmentByAddress(t *testing.T) {
	l := lab.New(t)
	// The order of the flows says nothing.
	relayed(l, 0, 150)
	l.Detail.Flows[0], l.Detail.Flows[1] = l.Detail.Flows[1], l.Detail.Flows[0]
	r := run(l)
	if len(r.Segments) != 1 {
		t.Fatalf("%+v", r.Segments)
	}
	x := r.Segments[0]
	if x.Metric != MetricLoss || x.Direction != writeq.FromCaller || x.After != "near" || x.Before != "far" || !near(x.Previous, 0, 0) || x.Threshold != 3 || x.Origin.Set() || x.Unit != "%" {
		t.Errorf("%+v", x)
	}
	if want := 100 * 150.0 / 3001; x.Measured < want-0.01 || x.Measured > want+0.01 {
		t.Errorf("measured %g", x.Measured)
	}
	if x.AfterFlow != 1 || x.BeforeFlow != 0 {
		t.Errorf("flows %d and %d", x.AfterFlow, x.BeforeFlow)
	}
	if s := r.Scores[0]; !near(s.MOS, 3.923, 0.002) {
		t.Errorf("the score is not that of the point nearest to the receiver: %+v %s", s, show(s.MOS))
	}
}

// Requirements: 006/FR-007
func TestSegmentBeforeTheFirstPoint(t *testing.T) {
	l := lab.New(t)
	relayed(l, 200, 210) // it grows, but not by half of the threshold
	r := run(l)
	if len(r.Segments) != 1 || r.Segments[0].After != "" || r.Segments[0].Before != "near" || r.Segments[0].Previous != nil || r.Segments[0].AfterFlow != -1 {
		t.Errorf("%+v", r.Segments)
	}
	// One point is enough to say that it was before it.
	l.Detail.Flows = l.Detail.Flows[:1]
	if r = run(l); len(r.Segments) != 1 || r.Segments[0].Before != "near" {
		t.Errorf("one point: %+v", r.Segments)
	}
}

// Only the report of the receiver has the loss.
//
// Requirements: 006/FR-007
func TestSegmentAfterTheLastPoint(t *testing.T) {
	l := lab.New(t)
	relayed(l, 0, 10)
	l.RTCP("far", 30000, receiver(0x1000, 26, 1500, 80, 150, 0, 0))
	r := run(l)
	if len(r.Segments) != 1 {
		t.Fatalf("%+v", r.Segments)
	}
	if x := r.Segments[0]; x.After != "far" || x.Before != "" || x.BeforeFlow != -1 || x.Measured < 10 || x.Measured > 10.3 {
		t.Errorf("%+v", x)
	}
	// Without the report nothing crosses the threshold.
	l.Detail.Rtcp = nil
	if r = run(l); len(r.Segments) != 0 {
		t.Errorf("%+v", r.Segments)
	}
}

// Requirements: 006/FR-007
func TestSegmentOfJitter(t *testing.T) {
	l := lab.New(t)
	relayed(l, 0, 0)
	l.Detail.Flows[0].Snapshot.Stats.JitterMs, l.Detail.Flows[1].Snapshot.Stats.JitterMs = new(12.0), new(41.0)
	r := run(l)
	if len(r.Segments) != 1 || r.Segments[0].Metric != MetricJitter || r.Segments[0].Before != "far" || r.Segments[0].Threshold != 30 || r.Segments[0].Unit != "ms" {
		t.Errorf("%+v", r.Segments)
	}
	set := definitions.Compile(&definitions.Document{Format: 1, Rules: map[string]definitions.RuleChange{"media.jitter": {Parameters: map[string]any{"max_jitter_ms": 45.0}}}})
	if r = Analyze(l.Rec, l.Detail, set, Options{}); len(r.Segments) != 0 {
		t.Errorf("with a higher threshold: %+v", r.Segments)
	}
}

// Two nodes between the same addresses: the first packet of the fingerprint
// tells the order, when the clocks allow it.
//
// Requirements: 006/FR-007
func TestSegmentByFingerprint(t *testing.T) {
	build := func(later int64) *lab.Lab {
		l := lab.New(t)
		l.Clock("east", 300*time.Millisecond)
		l.Clock("west", -200*time.Millisecond)
		l.Answered("0")
		a, b := lab.At(lab.A, 10000), lab.At(lab.B, 20000)
		east := l.Stream("east", a, b, Caller, 1000+later, 61000+later, 300)
		west := l.Stream("west", a, b, Caller, 1000, 61000, 0)
		l.Print(east, 7)
		l.Print(west, 7)
		return l
	}
	r := run(build(20))
	if len(r.Segments) != 1 || r.Segments[0].After != "west" || r.Segments[0].Before != "east" {
		t.Errorf("%+v", r.Segments)
	}
	unknown := func(name string, l *lab.Lab) {
		t.Helper()
		if r := run(l); len(r.Segments) != 1 || r.Segments[0].Reason != ReasonOrder || r.Segments[0].Metric != "" {
			t.Errorf("%s: %+v", name, r.Segments)
		} else if s := r.Scores[0]; !near(s.MOS, 3.4, 0.1) {
			t.Errorf("%s: without an order, the score is that of the largest loss: %s", name, show(s.MOS))
		}
	}
	unknown("nearer than the clocks", build(3))
	l := build(20)
	l.Detail.Fingerprints[1].FirstSeq++ // one began to look later
	unknown("another first packet", l)
	l = build(20)
	l.Detail.Fingerprints = l.Detail.Fingerprints[:1]
	unknown("one fingerprint", l)
	l = build(20)
	l.Detail.Corrections[0].Source = 2 // estimated
	unknown("a clock that was not measured", l)
}

// Media that moved to another address is another path, and not two points of
// the same one.
//
// Requirements: 006/FR-007
func TestSegmentOfMediaThatMoved(t *testing.T) {
	l := lab.New(t)
	l.Answered("0")
	l.Stream("edge", lab.At(lab.A, 10000), lab.At(lab.B, 20000), Caller, 1000, 20000, 0)
	l.Stream("edge", lab.At(lab.A, 10000), lab.At(lab.S, 30000), Caller, 20020, 61000, 200)
	r := run(l)
	if len(r.Segments) != 1 || r.Segments[0].After != "" || r.Segments[0].BeforeFlow != 1 {
		t.Errorf("%+v", r.Segments)
	}
}
