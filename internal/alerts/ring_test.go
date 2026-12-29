// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/quality"
)

// Requirements: 009/FR-001
func TestShapes(t *testing.T) {
	for _, c := range []struct {
		window, interval, width time.Duration
		slots                   int64
	}{
		{time.Minute, 15 * time.Second, 15 * time.Second, 4},
		{5 * time.Minute, 15 * time.Second, 15 * time.Second, 20},
		{5 * time.Minute, 5 * time.Second, 15 * time.Second, 20},
		{5 * time.Minute, time.Minute, time.Minute, 5},
		{time.Hour, 15 * time.Second, 3 * time.Minute, 20},
		{100 * time.Second, 15 * time.Second, 15 * time.Second, 7},
	} {
		s := shapeOf(c.window, c.interval, false, 1, nil)
		if s.width != c.width || s.slots != c.slots || s.kept() != c.slots+1 {
			t.Errorf("%v every %v: %+v", c.window, c.interval, s)
		}
		if two := shapeOf(c.window, c.interval, true, 1, nil); two.kept() != 2*c.slots+1 || two.bytes() <= s.bytes() {
			t.Errorf("with the window before: %+v", two)
		}
	}
}

// The running sums are those of adding the calls again, whatever the steps
// are.
//
// Requirements: 009/FR-001, 009/FR-027
func TestRunningSums(t *testing.T) {
	type call struct {
		slot, n int64
		bin     int
	}
	for _, before := range []bool{false, true} {
		s := shapeOf(5*time.Minute, 15*time.Second, before, 2, quality.MOSScale)
		rnd := rand.New(rand.NewPCG(1, 2))
		r, now := newRing(&s, 0), int64(0)
		var calls []call
		for step := range 1_000_000 {
			switch x := rnd.IntN(100); {
			case x < 3:
				now++
				r.advance(&s, now)
			case x == 3 && rnd.IntN(50) == 0:
				now += rnd.Int64N(60)
				r.advance(&s, now)
			default:
				c := call{slot: now - min(now, rnd.Int64N(s.slots+3)), n: rnd.Int64N(5), bin: rnd.IntN(s.bins())}
				r.add(&s, c.slot, []int64{1, c.n}, c.bin, c.slot, c.slot+1)
				if now-c.slot <= s.slots {
					calls = append(calls, c)
				}
			}
			if step%997 != 0 {
				continue
			}
			var sums [2][2]int64
			var bins [2][]int32
			bins[0], bins[1] = make([]int32, s.bins()), make([]int32, s.bins())
			from, to, left := int64(math.MaxInt64), int64(0), calls[:0]
			for _, c := range calls {
				i := 0
				if now-c.slot > s.slots {
					i = 1
				}
				if now-c.slot > 2*s.slots {
					continue
				}
				left = append(left, c)
				sums[i][0]++
				sums[i][1] += c.n
				bins[i][c.bin]++
				if i == 0 {
					from, to = min(from, c.slot), max(to, c.slot+1)
				}
			}
			calls = left
			for i := range s.parts {
				if [2]int64(r.sums[i].counts) != sums[i] {
					t.Fatalf("step %d, part %d: %v, want %v", step, i, r.sums[i].counts, sums[i])
				}
				for j, n := range r.sums[i].bins {
					if n != bins[i][j] {
						t.Fatalf("step %d, part %d, bin %d: %d, want %d", step, i, j, n, bins[i][j])
					}
				}
			}
			if a, b, ok := r.span(&s); ok != (sums[0][0] > 0) || ok && (a != from || b != to) {
				t.Fatalf("step %d: span %d–%d %v, want %d–%d", step, a, b, ok, from, to)
			}
		}
	}
}

// Requirements: 009/FR-001
func TestPercentiles(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	s := shapeOf(time.Minute, 15*time.Second, false, 1, quality.SetupScale)
	r := newRing(&s, 0)
	var d quality.Distribution
	if _, of := r.sums[0].percentile(s.scale, 95); of != 0 {
		t.Error("a percentile of nothing")
	}
	for range 5000 {
		bin := s.scale.Position(20 * math.Exp(rnd.Float64()*6))
		r.add(&s, 0, []int64{1}, bin, 0, 0)
		d.Count(bin, 1)
		for _, p := range []int{50, 95, 99} {
			at, _ := d.Percentile(int64(p))
			if v, of := r.sums[0].percentile(s.scale, p); v != s.scale.Middle(at) || of != d.Total() {
				t.Fatalf("p%d of %d: %v", p, of, v)
			}
		}
	}
}
