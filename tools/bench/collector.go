// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// The parts of the collector benchmarks that do not need Linux: the load
// schedule, the delay histogram and the reader of the metrics endpoint.

// loadShape turns the arrival times of a steady load into a run that
// first fills the call table quickly. Calls that would have started
// before the run (up to one call duration earlier) are compressed into
// Ramp, in order; everything after follows at its own pace.
type loadShape struct {
	Start time.Time     // start of the run
	Hold  time.Duration // duration of a call
	Ramp  time.Duration
}

// at maps offset, counted from the first generated call, to a time of the
// run.
func (l loadShape) at(offset time.Duration) time.Time {
	if offset < l.Hold {
		return l.Start.Add(time.Duration(float64(offset) / float64(l.Hold) * float64(l.Ramp)))
	}
	return l.Start.Add(l.Ramp + offset - l.Hold)
}

// delayHist counts delays in milliseconds, bounded at one minute.
type delayHist struct {
	Counts [60_001]uint32
	N      int
}

func (h *delayHist) add(d time.Duration) {
	ms := min(max(int(math.Ceil(float64(d)/float64(time.Millisecond))), 0), len(h.Counts)-1)
	h.Counts[ms]++
	h.N++
}

// percentile is the p-th percentile (0-100) in milliseconds, nearest rank.
func (h *delayHist) percentile(p float64) float64 {
	rank, seen := int(math.Ceil(p/100*float64(h.N))), 0
	for ms, c := range h.Counts {
		if seen += int(c); seen >= max(rank, 1) {
			return float64(ms)
		}
	}
	return 0
}

// samples are the values of a Prometheus text page by series, for example
// `collector_drops_total{reason="hops_cap"}`.
type samples map[string]float64

func parseMetrics(r io.Reader) (samples, error) {
	out := samples{}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if l == "" || l[0] == '#' {
			continue
		}
		i := strings.LastIndexByte(l, ' ')
		if i < 0 {
			return nil, fmt.Errorf("metrics line %q", l)
		}
		v, err := strconv.ParseFloat(l[i+1:], 64)
		if err != nil {
			return nil, fmt.Errorf("metrics line %q: %w", l, err)
		}
		out[l[:i]] = v
	}
	return out, sc.Err()
}

// sum adds every series of a metric whose labels contain all of with.
func (s samples) sum(name string, with ...string) float64 {
	var t float64
series:
	for k, v := range s {
		base, labels, _ := strings.Cut(k, "{")
		if base != name {
			continue
		}
		for _, w := range with {
			if !strings.Contains(labels, w) {
				continue series
			}
		}
		t += v
	}
	return t
}

// sustainDrops is the measurement of collector.sustain_drops
// (contracts/metrics.md "Benchmark mapping").
func (s samples) sustainDrops() float64 {
	return s.sum("collector_drops_total") + s.sum("collector_hep_refused_total", `reason="hep_queue_full"`)
}
