// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// The clock of a virtual machine can be set forward in steps, by seconds and
// every half minute. A delay is the difference between a captured time and
// the present, so a step in between counts as delay although no time passed,
// and the synthetic agents send what falls into the step at once.
const (
	stepAtLeast = 20 * time.Millisecond // less is the correction of a clock that keeps going
	stepLook    = 10 * time.Millisecond
)

type clockStep struct{ before, after time.Duration } // the wall clock at the step

// clockSteps finds the steps of the wall clock by comparing it with the
// monotonic one, and leaves them out of delays. Times count from start.
type clockSteps struct {
	start  time.Time
	mu     sync.Mutex
	offset time.Duration // of the wall clock to the monotonic one
	steps  []clockStep
}

func newClockSteps() *clockSteps { return &clockSteps{start: time.Now()} }

// run looks at the clock until ctx ends.
func (c *clockSteps) run(ctx context.Context) {
	t := time.NewTicker(stepLook)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.since(time.Now())
		}
	}
}

// since returns the time that passed after a captured time, which is one of
// the wall clock.
func (c *clockSteps) since(captured time.Time) time.Duration {
	now := time.Now()
	return c.passed(now.Round(0).Sub(c.start.Round(0)), now.Sub(c.start), captured.Round(0).Sub(c.start.Round(0)))
}

// passed is since for a time of the wall clock and of the monotonic one. Of
// a step forward, what is later than the captured time is left out. A step
// back shows a delay as shorter than it was, and stays as it is.
func (c *clockSteps) passed(wall, mono, captured time.Duration) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	offset := wall - mono
	if offset-c.offset >= stepAtLeast {
		c.steps = append(c.steps, clockStep{mono + c.offset, wall})
	}
	c.offset = offset
	d := wall - captured
	for i := len(c.steps) - 1; i >= 0 && c.steps[i].after > captured; i-- {
		d -= c.steps[i].after - max(c.steps[i].before, captured)
	}
	return d
}

// count returns how many steps there were, and their sum.
func (c *clockSteps) count() (n int, sum time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.steps {
		sum += s.after - s.before
	}
	return len(c.steps), sum
}

// note says how many steps were left out, with the delays that include them;
// empty without any.
func (c *clockSteps) note(raw *delayHist) string {
	n, sum := c.count()
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("; the clock was set forward %d times by %.1f s in total, and with that the delays are p50 %.0f, p95 %.0f, p99 %.0f ms",
		n, sum.Seconds(), raw.percentile(50), raw.percentile(95), raw.percentile(99))
}
