// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"bytes"
	"errors"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// exact is the smallest value with at least p percent of the values up to it.
func exact(list []float64, p int) float64 {
	list = slices.Sorted(slices.Values(list))
	return list[(len(list)*p+99)/100-1]
}

// Requirements: 006/FR-029
func TestPercentilesAreNearTheExactOnes(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	log := func(low, high float64) func() float64 {
		return func() float64 { return low * math.Pow(high/low, rnd.Float64()) }
	}
	for name, c := range map[string]struct {
		s    *Scale
		next func() float64
		far  func(got, want float64) bool
	}{
		"setup":  {SetupScale, log(10, 100_000), relative},
		"jitter": {JitterScale, log(0.1, 1000), relative},
		"loss": {LossScale, func() float64 {
			if rnd.IntN(3) == 0 {
				return 0
			}
			return log(0.01, 100)()
		}, relative},
		"mos": {MOSScale, func() float64 { return math.Round(100+400*rnd.Float64()) / 100 }, func(got, want float64) bool { return math.Abs(got-want) > 0.05+1e-9 }},
	} {
		for range 200 {
			var d Distribution
			list := make([]float64, 1+rnd.IntN(400))
			for i := range list {
				list[i] = c.next()
				d.Count(c.s.Position(list[i]), 1)
			}
			for _, p := range []int{1, 50, 95, 99, 100} {
				at, ok := d.Percentile(int64(p))
				if got, want := c.s.Middle(at), exact(list, p); !ok || c.far(got, want) {
					t.Fatalf("%s: percentile %d of %d values is %v, exactly %v", name, p, len(list), got, want)
				}
			}
		}
	}
}

func relative(got, want float64) bool { return math.Abs(got-want) > 0.1*want }

// Requirements: 006/FR-029
func TestScales(t *testing.T) {
	for name, c := range map[string]struct {
		s     *Scale
		len   int
		first float64
		last  float64
	}{"setup": {SetupScale, 51, 10, 100_000}, "jitter": {JitterScale, 51, 0.1, 1000}, "loss": {LossScale, 52, 0, 100}, "mos": {MOSScale, 41, 1, 5}} {
		if c.s.Len() != c.len || c.s.Position(c.first) != 0 || c.s.Position(c.last) != c.len-1 || c.s.Position(-1) != 0 || c.s.Position(1e12) != c.len-1 {
			t.Errorf("%s: %d ranges, %v is in %d and %v in %d", name, c.s.Len(), c.first, c.s.Position(c.first), c.last, c.s.Position(c.last))
		}
		for i := range c.s.Len() {
			from, to := c.s.Range(i)
			if mid := c.s.Middle(i); mid < from || mid > to || c.s.Position(mid) != i {
				t.Errorf("%s: %v is not in its range %d, %v to %v", name, mid, i, from, to)
			}
		}
	}
	if LossScale.Position(0.0001) != 1 {
		t.Error("the smallest loss counts as no loss")
	}
	if _, ok := Distribution(nil).Percentile(95); ok {
		t.Error("nothing has a percentile")
	}
}

func randomValues(rnd *rand.Rand) *Values {
	v := &Values{}
	n := func() int64 { return rnd.Int64N(1000) - 300 }
	for i := range v.Counts {
		if rnd.IntN(2) == 0 {
			v.Counts[i] = n()
		}
	}
	for i, d := range v.distributions() {
		for range rnd.IntN(5) {
			d.Count(rnd.IntN(scales[i].Len()), n())
		}
	}
	for range rnd.IntN(4) {
		v.code(Code{[]int{0, 404, 486, 503, 699}[rnd.IntN(5)], n()})
		v.found(Found{[]string{"media.none", "sip.retransmission", "media.loss"}[rnd.IntN(3)], writeq.Severity(1 + rnd.IntN(4)), rnd.IntN(2) == 0, n()})
	}
	if rnd.IntN(2) == 0 {
		v.Concurrency = Concurrency{rnd.Int64N(50), rnd.Int64N(1e6), rnd.Int64N(60_000), rnd.Int64N(9), rnd.Int64N(1e5)}
	}
	return v
}

// Requirements: 006/FR-020, 006/FR-029
func TestValuesAddInAnyOrder(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	for range 300 {
		list := make([]*Values, 2+rnd.IntN(8))
		for i := range list {
			list[i] = randomValues(rnd)
		}
		sum := func() *Values {
			out := &Values{}
			for _, v := range list {
				out.Add(v)
			}
			return out
		}
		a := sum()
		rnd.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
		b := sum()
		if !bytes.Equal(a.Encode(), b.Encode()) {
			t.Fatal("the order changes the sum")
		}
		for _, v := range list {
			a.Without(v)
		}
		if a.HasCalls() || a.Concurrency != b.Concurrency {
			t.Fatalf("something is left after everything was taken away: %+v", a)
		}
		back, err := Decode(b.Encode())
		if err != nil || !bytes.Equal(back.Encode(), b.Encode()) || back.Counts != b.Counts || back.Concurrency != b.Concurrency || len(back.Findings) != len(b.Findings) {
			t.Fatalf("%v: %+v is read as %+v", err, b, back)
		}
	}
}

func TestBlocksOfOtherVersionsAreRefused(t *testing.T) {
	v := &Values{}
	v.Counts[Calls] = 2
	ok := v.Encode()
	for name, b := range map[string][]byte{
		"empty": {}, "newer": append([]byte{2}, ok[1:]...), "cut": ok[:len(ok)-1], "unknown part": append(slices.Clone(ok), 40),
		"part twice": append(slices.Clone(ok), ok[1:]...), "position over the scale": {1, partDistributions, 1, 51, 2},
	} {
		if _, err := Decode(b); !errors.Is(err, ErrBlock) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if x, err := Decode([]byte{1}); err != nil || !x.Empty() {
		t.Errorf("a block without parts: %+v, %v", x, err)
	}
}

func FuzzDistribution(f *testing.F) {
	rnd := rand.New(rand.NewPCG(5, 6))
	for range 20 {
		f.Add(randomValues(rnd).Encode())
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		v, err := Decode(b)
		if err != nil {
			return
		}
		again, err := Decode(v.Encode())
		if err != nil || !reflect.DeepEqual(v, again) {
			t.Fatalf("%v: %+v is read again as %+v", err, v, again)
		}
		for _, m := range MetricNames() {
			if x, of := v.Metric(m); math.IsNaN(x) || math.IsInf(x, 0) || of < 0 {
				t.Fatalf("%s is %v of %d", m, x, of)
			}
		}
	})
}
