// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

// reviewedLinks are links of a place where the numbers say nothing, because
// its server rewrites them, and the start and the end say it all.
func reviewedLinks(confirmed, rejected int) (out []Sample) {
	rng := rand.New(rand.NewPCG(1, 1))
	add := func(ok bool, near, far float64) {
		s := Sample{A: leg(2 * len(out)), B: leg(2*len(out) + 1), Confirmed: ok}
		for i := range s.Signals {
			s.Signals[i] = 0.7 + 0.3*rng.Float64()
		}
		s.Signals[SignalNumbers] = 1
		if ok {
			s.Signals[SignalNumbers] = 0
		}
		s.Signals[SignalStart], s.Signals[SignalEnd] = near+far*rng.Float64(), near+far*rng.Float64()
		s.Signals[SignalSilences] = nan
		out = append(out, s)
	}
	for range confirmed {
		add(true, 0.9, 0.1)
	}
	for range rejected {
		add(false, 0.5, 0.3)
	}
	return out
}

// Requirements: 007/FR-007
func TestRecalibrate(t *testing.T) {
	now := Defaults().Similarity
	for _, n := range [][2]int{{49, 200}, {200, 49}, {0, 0}} {
		if p, ok := Recalibrate(reviewedLinks(n[0], n[1]), now); ok || p.Reviewed != (Reviewed{n[0], n[1]}) {
			t.Errorf("with %v: %v %+v", n, ok, p.Reviewed)
		}
	}
	if _, ok := Recalibrate(reviewedLinks(50, 50), now); !ok {
		t.Error("50 and 50 are enough")
	}

	list := reviewedLinks(200, 100)
	p, ok := Recalibrate(list, now)
	if !ok || p.Current.Weights != now.Weights || p.Current.Threshold != now.Threshold {
		t.Fatalf("%v %+v", ok, p)
	}
	if p.Measured.Confirmed+p.Measured.Rejected < 60 || p.Measured.Confirmed+p.Measured.Rejected > 120 || p.Measured.Rejected == 0 {
		t.Errorf("measured with %+v", p.Measured)
	}
	if *p.Proposed.Precision <= *p.Current.Precision || *p.Proposed.Precision < 95 || *p.Proposed.Found < 95 || p.Proposed.Weights[SignalNumbers] >= now.Weights[SignalNumbers] {
		t.Errorf("proposed %+v: %.1f %.1f; now %.1f %.1f", p.Proposed, *p.Proposed.Precision, *p.Proposed.Found, *p.Current.Precision, *p.Current.Found)
	}
	for i, w := range p.Proposed.Weights {
		if w != now.Weights[i] && (w%weightStep != 0 || w < 0 || w > maxWeight) {
			t.Errorf("weight %s is %d", SignalNames[i], w)
		}
	}
	if p.Proposed.Threshold < lowThreshold || p.Proposed.Threshold > highThreshold {
		t.Errorf("threshold %d", p.Proposed.Threshold)
	}

	// The order of the links and of their legs changes nothing.
	other := slices.Clone(list)
	slices.Reverse(other)
	for i := range other {
		other[i].A, other[i].B = other[i].B, other[i].A
	}
	if again, _ := Recalibrate(other, now); !reflect.DeepEqual(p, again) {
		t.Errorf("another proposal: %+v", again)
	}

	// What already divides them stays as it is.
	good := Similarity{Threshold: p.Proposed.Threshold, Weights: p.Proposed.Weights}
	if again, _ := Recalibrate(list, good); again.Proposed.Weights != good.Weights || again.Proposed.Threshold != good.Threshold {
		t.Errorf("it moves without need: %+v", again.Proposed)
	}
}

// Requirements: 007/FR-007
func TestSampleOf(t *testing.T) {
	l := Link{A: Ref{ID: leg(1)}, B: Ref{ID: leg(2)}, State: Rejected, Evidence: []Evidence{
		{Method: ByFingerprint, Equal: 9}, {Method: BySimilarity, Signals: []Signal{{Name: "end", Value: new(0.5)}, {Name: "start"}, {Name: "later version", Value: new(1.0)}}},
	}}
	s, ok := SampleOf(&l)
	if !ok || s.Confirmed || s.A != leg(1) || s.Signals[SignalEnd] != 0.5 || s.Signals[SignalStart] == s.Signals[SignalStart] || s.Signals[SignalNumbers] == s.Signals[SignalNumbers] {
		t.Errorf("%v %+v", ok, s)
	}
	for _, change := range []func(*Link){func(l *Link) { l.State = Automatic }, func(l *Link) { l.State = Withdrawn }, func(l *Link) { l.Evidence = l.Evidence[:1] }} {
		x := l
		change(&x)
		if _, ok := SampleOf(&x); ok {
			t.Errorf("%s with %d", x.State, len(x.Evidence))
		}
	}
}
