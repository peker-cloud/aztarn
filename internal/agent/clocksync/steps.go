// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package clocksync

import "time"

// Step detection bounds (R-11).
const (
	StepThreshold = 50 * time.Millisecond
	MaxSteps      = 16 // kept between batches; older steps are counted only
)

// Step is a jump of the wall clock relative to the monotonic clock.
type Step struct {
	At   int64 // wall clock after the step, ns since the Unix epoch
	Size int64 // ns; negative when the clock went back
}

// StepDetector compares wall clock and monotonic deltas, once per second.
type StepDetector struct {
	Threshold time.Duration
	lastWall  int64
	lastMono  int64
	started   bool
	steps     []Step
	Dropped   uint64
}

// Observe takes one reading of both clocks and reports a step when their
// deltas differ by more than the threshold.
func (d *StepDetector) Observe(wall, mono int64) (Step, bool) {
	if d.Threshold == 0 {
		d.Threshold = StepThreshold
	}
	defer func() { d.lastWall, d.lastMono, d.started = wall, mono, true }()
	if !d.started {
		return Step{}, false
	}
	diff := (wall - d.lastWall) - (mono - d.lastMono)
	if diff <= int64(d.Threshold) && diff >= -int64(d.Threshold) {
		return Step{}, false
	}
	s := Step{At: wall, Size: diff}
	if len(d.steps) < MaxSteps {
		d.steps = append(d.steps, s)
	} else {
		d.Dropped++
	}
	return s, true
}

// Take returns the steps since the last call and clears them.
func (d *StepDetector) Take() []Step {
	if len(d.steps) == 0 {
		return nil
	}
	out := d.steps
	d.steps = nil
	return out
}
