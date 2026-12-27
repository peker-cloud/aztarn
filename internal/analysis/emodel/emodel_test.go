// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package emodel

import (
	"math"
	"testing"
)

// The expected values come from the formulas of the Recommendations,
// computed apart from this package. The codecs are those of Table I.4 of
// G.113.
//
// Requirements: 006/FR-003
func TestEstimate(t *testing.T) {
	for _, c := range []struct {
		codec            string
		loss, delay      float64
		wantR, wantScore float64
	}{
		{"PCMU", 0, 0, 93.200, 4.409},
		{"PCMA", 1, 0, 89.560, 4.328},
		{"PCMU", 2, 150, 86.025, 4.230},
		{"PCMU", 5, 200, 74.375, 3.795},
		{"PCMU", 10, 100, 66.134, 3.411},
		{"PCMU", 20, 400, 27.001, 1.490},
		{"G729", 0, 0, 82.200, 4.104},
		{"g729a", 1, 0, 78.000, 3.946},
		{"G729", 2, 150, 74.036, 3.780},
		{"G729", 5, 200, 61.656, 3.185},
		{"G729", 10, 100, 53.234, 2.745},
		{"G729", 20, 400, 15.053, 1.125},
		{"G723", 0, 0, 78.200, 3.954},
		{"G723", 1, 0, 73.522, 3.758},
		{"G723", 5, 200, 56.198, 2.901},
		{"G723", 20, 400, 9.809, 1.032},
		{"GSM-EFR", 0, 0, 88.200, 4.292},
		{"GSM-EFR", 2, 150, 73.036, 3.736},
		{"GSM-EFR", 10, 100, 43.200, 2.223},
		{"GSM-EFR", 20, 400, 4.130, 1},
	} {
		k, ok := Lookup(c.codec)
		if !ok {
			t.Fatalf("%s has no reference", c.codec)
		}
		r := R(k, c.loss, c.delay)
		if math.Abs(r-c.wantR) > 0.001 || math.Abs(MOS(r)-c.wantScore) > 0.001 {
			t.Errorf("%s with %g %% and %g ms: R %.3f, MOS %.3f, want %.3f and %.3f", c.codec, c.loss, c.delay, r, MOS(r), c.wantR, c.wantScore)
		}
	}
}

// Table B.1 of G.107, and the ends of its formula.
//
// Requirements: 006/FR-003
func TestScore(t *testing.T) {
	for r, want := range map[float64]float64{90: 4.34, 80: 4.03, 70: 3.60, 60: 3.10, 50: 2.58, 0: 1, -20: 1, 3: 1, 100: 4.5, 120: 4.5} {
		if got := MOS(r); math.Abs(got-want) > 0.01 {
			t.Errorf("R %g: MOS %.3f, want %.2f", r, got, want)
		}
	}
}

// More loss or delay never gives a higher value, and every value is in the
// range of the scale.
//
// Requirements: 006/FR-003
func TestEstimateNeverGrows(t *testing.T) {
	for name := range codecs {
		k := codecs[name]
		for loss := 0.0; loss <= 20; loss += 0.5 {
			last := math.Inf(1)
			for delay := 0.0; delay <= 400; delay += 10 {
				r := R(k, loss, delay)
				if r > last || r > R(k, max(loss-0.5, 0), delay) || MOS(r) < 1 || MOS(r) > 4.5 {
					t.Fatalf("%s with %g %% and %g ms: %g", name, loss, delay, r)
				}
				last = r
			}
		}
	}
}

// Requirements: 006/FR-003
func TestCodecWithoutReference(t *testing.T) {
	for _, name := range []string{"", "opus", "G722", "AMR-WB", "H264", "telephone-event", "CN", "GSM"} {
		if _, ok := Lookup(name); ok {
			t.Errorf("%q has a reference", name)
		}
	}
}
