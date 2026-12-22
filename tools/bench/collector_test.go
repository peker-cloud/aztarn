// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"
	"time"
)

// Requirements: 002/FR-018
func TestLoadShape(t *testing.T) {
	start := time.Unix(1000, 0)
	l := loadShape{Start: start, Hold: 100 * time.Second, Ramp: 20 * time.Second}
	for off, want := range map[time.Duration]time.Duration{
		0: 0, 50 * time.Second: 10 * time.Second, 100 * time.Second: 20 * time.Second, 130 * time.Second: 50 * time.Second,
	} {
		if got := l.at(off).Sub(start); got != want {
			t.Errorf("offset %v at %v, want %v", off, got, want)
		}
	}
}

func TestDelayHist(t *testing.T) {
	var h delayHist
	if h.percentile(99) != 0 {
		t.Error("empty histogram")
	}
	for i := 1; i <= 100; i++ {
		h.add(time.Duration(i) * time.Millisecond)
	}
	h.add(-time.Second)
	h.add(time.Hour)
	if p := h.percentile(50); p != 50 {
		t.Errorf("p50 %v", p)
	}
	if p := h.percentile(100); p != 60_000 {
		t.Errorf("maximum %v", p)
	}
}

func TestParseMetrics(t *testing.T) {
	s, err := parseMetrics(strings.NewReader(`# TYPE collector_drops_total counter
collector_drops_total{reason="hops_cap"} 2
collector_drops_total{reason="late_dropped"} 1
collector_hep_refused_total{reason="hep_queue_full"} 4
collector_hep_refused_total{reason="hep_wrong_key"} 9
collector_process_resident_bytes 1.5e+07
`))
	if err != nil {
		t.Fatal(err)
	}
	if s.sustainDrops() != 7 || s.sum("collector_process_resident_bytes") != 1.5e7 || s.sum("collector_drops") != 0 {
		t.Errorf("%v", s)
	}
	if _, err := parseMetrics(strings.NewReader("collector_x one\n")); err == nil {
		t.Error("a value that is no number is accepted")
	}
}
