// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package correlation

import (
	"hash/fnv"
	"math"
	"slices"
)

const (
	// MinReviewed is how many confirmed, and how many rejected links a
	// proposal needs.
	MinReviewed = 50
	// proposes is the percentage of them that a proposal comes from. The rest
	// measures it.
	proposes = 70
	// falseLink is what a rejected link counts, in confirmed ones.
	falseLink = 4
	// The grid of the weights and of the threshold.
	weightStep, maxWeight       = 5, 40
	lowThreshold, highThreshold = 50, 99
	// maxRounds bounds the search, which ends when no weight changes.
	maxRounds = 20
)

// Sample is a link that a person reviewed.
type Sample struct {
	A, B      ID
	Signals   [SignalCount]float64 // NaN: not observed
	Confirmed bool
}

// SampleOf returns what a reviewed link of similarity says, or ok false.
func SampleOf(l *Link) (s Sample, ok bool) {
	i := slices.IndexFunc(l.Evidence, func(e Evidence) bool { return e.Method == BySimilarity && len(e.Signals) > 0 })
	if i < 0 || l.State != Confirmed && l.State != Rejected {
		return s, false
	}
	seen := l.Evidence[i].Signals
	s = Sample{A: l.A.ID, B: l.B.ID, Confirmed: l.State == Confirmed}
	for i, name := range SignalNames {
		s.Signals[i] = math.NaN()
		for _, x := range seen {
			if x.Name == name && x.Value != nil {
				s.Signals[i] = *x.Value
			}
		}
	}
	return s, true
}

// Measured is what some values would do with reviewed links.
type Measured struct {
	Threshold int
	Weights   Weights
	// Percent, or nil when there is nothing to divide by.
	Precision *float64 // of the links that they would make, those confirmed
	Found     *float64 // of the confirmed ones, those that they would make
}

// Reviewed counts reviewed links.
type Reviewed struct{ Confirmed, Rejected int }

// Proposal is a recalibration that nobody applied yet.
type Proposal struct {
	Current, Proposed Measured
	Reviewed          Reviewed
	Measured          Reviewed // those that did not serve to propose
}

// Recalibrate proposes a threshold and weights. The figures of both come
// from links that did not serve to propose. ok is false with too few links.
// The same links give the same proposal.
func Recalibrate(samples []Sample, now Similarity) (p Proposal, ok bool) {
	var learn, measure []Sample
	for _, s := range samples {
		p.Reviewed.add(s.Confirmed)
		if s.part() < proposes {
			learn = append(learn, s)
		} else {
			measure = append(measure, s)
			p.Measured.add(s.Confirmed)
		}
	}
	if p.Reviewed.Confirmed < MinReviewed || p.Reviewed.Rejected < MinReviewed {
		return p, false
	}
	threshold, weights := now.Threshold, now.Weights
	best := worth(learn, weights, threshold)
	try := func(w Weights) bool {
		t, v := bestThreshold(learn, w, threshold)
		if v <= best+1e-9 {
			return false
		}
		threshold, weights, best = t, w, v
		return true
	}
	try(weights)
	for range maxRounds {
		changed := false
		for i := range weights {
			for n := 0; n <= maxWeight; n += weightStep {
				w := weights
				w[i] = n
				changed = try(w) || changed
			}
		}
		if !changed {
			break
		}
	}
	p.Current, p.Proposed = measured(measure, now.Weights, now.Threshold), measured(measure, weights, threshold)
	return p, true
}

func (r *Reviewed) add(confirmed bool) {
	if confirmed {
		r.Confirmed++
	} else {
		r.Rejected++
	}
}

// part is a number from 0 to 99 that a pair always has.
func (s *Sample) part() uint32 {
	h := fnv.New32a()
	a, b := s.A, s.B
	if slices.Compare(a[:], b[:]) > 0 {
		a, b = b, a
	}
	h.Write(a[:])
	h.Write(b[:])
	return h.Sum32() % 100
}

// tally has how many links reach each score or more.
type tally [101]Reviewed

func count(samples []Sample, w Weights) (t tally, all Reviewed) {
	for i := range samples {
		s := &samples[i]
		all.add(s.Confirmed)
		if x := w.Score(s.Signals); x.Enough {
			t[x.Percent].add(s.Confirmed)
		}
	}
	for i := len(t) - 2; i >= 0; i-- {
		t[i].Confirmed += t[i+1].Confirmed
		t[i].Rejected += t[i+1].Rejected
	}
	return t, all
}

// value is what a search looks for: the share of the confirmed links, less
// that of the rejected ones, which count more.
func (r Reviewed) value(all Reviewed) float64 {
	return float64(r.Confirmed)/float64(max(all.Confirmed, 1)) - falseLink*float64(r.Rejected)/float64(max(all.Rejected, 1))
}

func worth(samples []Sample, w Weights, threshold int) float64 {
	t, all := count(samples, w)
	return t[threshold].value(all)
}

// bestThreshold is the closest one to that in use among the best ones.
func bestThreshold(samples []Sample, w Weights, now int) (threshold int, value float64) {
	t, all := count(samples, w)
	threshold, value = now, t[now].value(all)
	for i := lowThreshold; i <= highThreshold; i++ {
		v := t[i].value(all)
		if v > value+1e-9 || v > value-1e-9 && max(i-now, now-i) < max(threshold-now, now-threshold) {
			threshold, value = i, v
		}
	}
	return threshold, value
}

func measured(samples []Sample, w Weights, threshold int) Measured {
	t, all := count(samples, w)
	out, x := Measured{Threshold: threshold, Weights: w}, t[threshold]
	if n := x.Confirmed + x.Rejected; n > 0 {
		out.Precision = new(100 * float64(x.Confirmed) / float64(n))
	}
	if all.Confirmed > 0 {
		out.Found = new(100 * float64(x.Confirmed) / float64(all.Confirmed))
	}
	return out
}
