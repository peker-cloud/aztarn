// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package clockcorr

import (
	"math/rand/v2"
	"net/netip"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

const ms = int64(time.Millisecond)

var t0 = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

func cfg() Config {
	return Config{OffsetThreshold: 50 * time.Millisecond, StepThreshold: 50 * time.Millisecond, MinConfidence: 0.3}
}

type recorder struct{ evs []observe.Event }

func (r *recorder) add(e observe.Event) { r.evs = append(r.evs, e) }

// Requirements: 002/FR-009
func TestSourceEnum(t *testing.T) {
	for _, s := range []string{"measured", "estimated", "none"} {
		if _, err := ParseSource(s); err != nil {
			t.Error(err)
		}
	}
	if _, err := ParseSource("guessed"); err == nil {
		t.Error("unknown source accepted")
	}
}

// Requirements: 002/FR-009
func TestMeasuredInterpolationAndStep(t *testing.T) {
	var rec recorder
	c := New(cfg(), rec.add, metrics.New())
	// Drift: +10 ms at t0, +20 ms ten minutes later.
	c.Measured("pbx-1", t0, 10*ms)
	c.Measured("pbx-1", t0.Add(10*time.Minute), 20*ms)
	mid := t0.Add(5*time.Minute).UnixNano() + 15*ms // capture on the node clock
	got, r := c.Correct("pbx-1", mid)
	// The segment is located with the latest offset: within 1 µs.
	if r.Source != Measured || r.Confidence != 1 || abs(r.OffsetNS-15*ms) > 1000 || got != mid-r.OffsetNS {
		t.Errorf("interpolated: offset %d, record %+v", r.OffsetNS, r)
	}
	before, _ := c.Correct("pbx-1", t0.Add(-time.Hour).UnixNano())
	if before != t0.Add(-time.Hour).UnixNano()-10*ms {
		t.Error("before the first value: not the first offset")
	}
	// A step of 80 ms starts a new segment: no interpolation across it.
	c.Measured("pbx-1", t0.Add(20*time.Minute), 100*ms)
	_, r = c.Correct("pbx-1", t0.Add(15*time.Minute).UnixNano()+100*ms)
	if r.OffsetNS != 20*ms {
		t.Errorf("across the step: offset %v ms", r.OffsetNS/ms)
	}
	types := map[observe.EventType]int{}
	for _, e := range rec.evs {
		types[e.Type]++
	}
	if types[observe.EventClockStep] != 1 || types[observe.EventClockOffset] != 1 {
		t.Errorf("events %+v", rec.evs)
	}
	for _, e := range rec.evs {
		if e.Type == observe.EventClockStep && (e.Value != 80 || e.Threshold != 50) {
			t.Errorf("step event %+v", e)
		}
	}
	// Staying above the threshold does not repeat the offset event.
	c.Measured("pbx-1", t0.Add(25*time.Minute), 101*ms)
	if len(rec.evs) != 2 {
		t.Errorf("%d events", len(rec.evs))
	}
}

// Requirements: 002/FR-009
func TestSegmentLimit(t *testing.T) {
	c := New(cfg(), nil, nil)
	for i := range MaxSegmentPoints + 10 {
		c.Measured("n", t0.Add(time.Duration(i)*time.Minute), int64(i)*ms/10)
	}
	if n := len(c.nodes["n"].points); n != MaxSegmentPoints {
		t.Errorf("%d points kept", n)
	}
}

// pairSamples feeds messages between agent A (offset 0 after correction)
// and HEP node H whose clock is ahead by offset, with transits of 1–5 ms.
func pairSamples(c *Corrector, dirs []Dir, n int, offset int64) {
	rng := rand.New(rand.NewPCG(7, 8))
	for i := range n {
		transit := ms + rng.Int64N(4*ms)
		dir := dirs[i%len(dirs)]
		d := offset + transit
		if dir == DirHtoA {
			d = offset - transit
		}
		c.Sample("edge/7", "pbx-1", dir, d, t0.Add(time.Duration(i)*time.Second))
	}
}

// Requirements: 002/FR-009
func TestEstimateBothDirections(t *testing.T) {
	c := New(cfg(), nil, metrics.New())
	pairSamples(c, []Dir{DirAtoH, DirHtoA}, 64, 30*ms)
	got, r := c.Correct("edge/7", 1_000*ms)
	if r.Source != Estimated || r.EstimatedAgainst != "pbx-1" || r.Confidence < 0.3 || r.Confidence > 1 {
		t.Fatalf("record %+v", r)
	}
	if off := r.OffsetNS; off < 29*ms || off > 31*ms {
		t.Errorf("offset %.3f ms, want about 30", float64(off)/1e6)
	}
	if got != 1_000*ms-r.OffsetNS {
		t.Error("corrected time")
	}
}

// Requirements: 002/FR-009
func TestEstimateOneDirectionHalvesConfidence(t *testing.T) {
	both := New(cfg(), nil, nil)
	pairSamples(both, []Dir{DirAtoH, DirHtoA}, 64, 30*ms)
	one := New(cfg(), nil, nil)
	pairSamples(one, []Dir{DirAtoH}, 64, 30*ms)
	rb, _ := both.Get("edge/7")
	ro, _ := one.Get("edge/7")
	if ro.Confidence >= rb.Confidence || ro.OffsetNS < 30*ms {
		t.Errorf("one direction %+v vs both %+v", ro, rb)
	}
}

// Requirements: 002/FR-009
func TestLowConfidenceLeavesUncorrected(t *testing.T) {
	c := New(cfg(), nil, nil)
	pairSamples(c, []Dir{DirAtoH}, 3, 30*ms) // 3 samples, one direction
	got, r := c.Correct("edge/7", 5*ms)
	if r.Source != None || got != 5*ms {
		t.Errorf("record %+v", r)
	}
	if g, _ := c.Get("edge/7"); g.Source != None || g.Confidence <= 0 {
		t.Errorf("status %+v", g)
	}
	if _, r := c.Correct("unknown", 9); r.Source != None {
		t.Error("unknown node corrected")
	}
}

// Requirements: 002/FR-010
func TestEstimatedOffsetEvent(t *testing.T) {
	var rec recorder
	c := New(cfg(), rec.add, nil)
	pairSamples(c, []Dir{DirAtoH, DirHtoA}, 64, 70*ms)
	n := 0
	for _, e := range rec.evs {
		if e.Type == observe.EventClockOffset && e.Subject == "edge/7" && e.Threshold == 50 {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d offset events: %+v", n, rec.evs)
	}
}

// Requirements: 002/FR-009
func TestDirectionFromOwnAddress(t *testing.T) {
	c := New(cfg(), nil, nil)
	own := netip.MustParseAddr("192.0.2.10")
	for i := range 20 {
		peer := netip.AddrFrom4([4]byte{198, 51, 100, byte(i)})
		c.LearnAddrs("pbx-1", own, peer)
	}
	if d := c.Direction("pbx-1", own, netip.MustParseAddr("203.0.113.5")); d != DirAtoH {
		t.Errorf("sent by the agent host: %v", d)
	}
	if d := c.Direction("pbx-1", netip.MustParseAddr("203.0.113.5"), own); d != DirHtoA {
		t.Errorf("received by the agent host: %v", d)
	}
	if d := c.Direction("nobody", own, own); d != DirUnknown {
		t.Error("unknown node")
	}
}
