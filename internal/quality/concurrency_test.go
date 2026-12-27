// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"testing"
	"time"
)

func (r *rig) level(t *testing.T, k Key) Concurrency {
	t.Helper()
	m, q := r.sum(t, false, true)[k], r.sum(t, true, true)[k]
	if m == nil || q == nil {
		t.Fatalf("%+v has no values", k)
	}
	if m.Concurrency != q.Concurrency {
		t.Errorf("%+v by minute %+v, by quarter %+v", k, m.Concurrency, q.Concurrency)
	}
	return m.Concurrency
}

// Requirements: 006/FR-019, 006/FR-020
func TestConcurrency(t *testing.T) {
	r := newRig(t, noon.Add(30*time.Second), 0)
	a, b := &Presence{Node: "edge-a", TrunkIn: "a", TrunkOut: "b"}, &Presence{Node: "edge-b"}
	r.Moved(nil, a)
	r.pass(10 * time.Second)
	// It is exact: this call lasts a millisecond, between two looks.
	r.Moved(nil, b)
	r.clk.Advance(time.Millisecond)
	r.Moved(b, nil)
	r.pass(10*time.Second - time.Millisecond)
	found := *a
	found.Finding = true
	r.Moved(a, &found)
	r.pass(20 * time.Second) // into the next minute
	r.Moved(&found, nil)
	r.pass(20 * time.Minute)
	seconds := func(s int64) int64 { return s * 1000 }
	if got, want := r.level(t, total), (Concurrency{Max: 2, Sum: seconds(40) + 1, Observed: seconds(20*60 + 40), FindingMax: 1, FindingSum: seconds(20)}); got != want {
		t.Errorf("total: %+v, want %+v", got, want)
	}
	if got, want := r.level(t, Key{Scope: "trunk", Trunk: "b"}), (Concurrency{Max: 1, Sum: seconds(40), FindingMax: 1, FindingSum: seconds(20)}); got != want {
		t.Errorf("trunk: %+v, want %+v", got, want)
	}
	if got, want := r.level(t, Key{Scope: "node", Node: "edge-b"}), (Concurrency{Max: 1, Sum: 1}); got != want {
		t.Errorf("node: %+v, want %+v", got, want)
	}
	for k := range r.sum(t, false, true) {
		if k.Destination != "" {
			t.Errorf("%+v has calls in progress", k)
		}
	}
	if n := len(r.progress.levels); n != 1 {
		t.Errorf("%d combinations are kept without a call", n)
	}
}

// Requirements: 006/FR-019
func TestConcurrencyWhenTheTrunkIsKnownLater(t *testing.T) {
	r := newRig(t, noon, 0)
	first, later := &Presence{Node: "edge-a", TrunkIn: "a"}, &Presence{Node: "edge-a", TrunkIn: "a", TrunkOut: "b"}
	r.Moved(nil, first)
	r.pass(10 * time.Second)
	r.Moved(first, later)
	r.pass(10 * time.Second)
	for k, want := range map[Key]Concurrency{
		total: {Max: 1, Sum: 20_000, Observed: 20_000}, {Scope: "trunk", Trunk: "a"}: {Max: 1, Sum: 20_000}, {Scope: "trunk", Trunk: "b"}: {Max: 1, Sum: 10_000},
	} {
		if got := r.level(t, k); got != want {
			t.Errorf("%+v: %+v, want %+v", k, got, want)
		}
	}
}

// Time in which the collector did not run was not observed.
//
// Requirements: 006/FR-019
func TestConcurrencyWithoutTheCollector(t *testing.T) {
	r := newRig(t, noon, 0)
	r.Moved(nil, &Presence{Node: "edge-a"})
	r.pass(10 * time.Second)
	r.clk.Advance(3 * time.Hour) // the machine was suspended
	r.pass(10 * time.Second)
	if got, want := r.level(t, total), (Concurrency{Max: 1, Sum: 15_000, Observed: 15_000}); got != want {
		t.Errorf("%+v, want %+v", got, want) // up to the next look nothing is known
	}
	// A clock that is set back does not count a time twice.
	p := newProgress(noon.Add(30 * time.Second))
	none := func(int64, Key, *Values) { t.Error("a minute ended") }
	p.advance(noon.Add(40*time.Second), none)
	p.advance(noon.Add(35*time.Second), none)
	if p.advance(noon.Add(45*time.Second), none); p.observed != 15_000 {
		t.Errorf("observed for %d ms", p.observed)
	}
	ended := 0
	if p.advance(noon.Add(-2*time.Hour), func(int64, Key, *Values) { ended++ }); ended != 1 || p.observed != 0 || p.minute != noon.Add(-2*time.Hour).UnixMilli() {
		t.Errorf("after two hours back: %d, %+v", ended, p)
	}
}

// Requirements: 006/FR-019
func TestConcurrencyAcrossAStop(t *testing.T) {
	r := newRig(t, noon.Add(10*time.Second), 0)
	x := &Presence{Node: "edge-a"}
	r.Moved(nil, x)
	r.pass(10 * time.Second)
	r.FlushAll(r.clk.Now())
	r.clk.Advance(20 * time.Second)
	r.restart(0)
	r.pass(15 * time.Second)
	if got, want := r.level(t, total), (Concurrency{Max: 1, Sum: 10_000, Observed: 25_000}); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
}

// Requirements: 006/FR-019
func TestConcurrencyOverTheLimit(t *testing.T) {
	r := newRig(t, noon, 4)
	list := []*Presence{{Node: "n", TrunkIn: "a"}, {Node: "n", TrunkIn: "b"}, {Node: "n", TrunkIn: "c"}}
	for _, x := range list {
		r.Moved(nil, x)
	}
	r.pass(5 * time.Second)
	if got := r.level(t, Key{Scope: "trunk", Trunk: Other}); got.Max != 2 {
		t.Errorf("other: %+v", got)
	}
	for _, x := range list {
		r.Moved(x, nil)
	}
	for k, l := range r.progress.levels {
		if l.calls != 0 {
			t.Errorf("%+v still has %d calls", k, l.calls)
		}
	}
}
