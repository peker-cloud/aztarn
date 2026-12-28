// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package metrics

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// Kind is counter or gauge.
type Kind string

// Metric kinds.
const (
	KindCounter Kind = "counter"
	KindGauge   Kind = "gauge"
)

// Prefix is added by the collector when it exposes the metrics (009).
const Prefix = "aztarn_agent_"

// Family is one metric name with its fixed label names
// (contracts/metrics.md).
type Family struct {
	Name   string
	Kind   Kind
	Labels []string
}

// HelpKey is the catalog key of the family's description.
func (f Family) HelpKey() string { return "metric.agent." + f.Name }

// Families is the complete, fixed list of agent metrics.
var Families = []Family{
	{"packets_total", KindCounter, []string{"interface", "type"}},
	{"packets_per_second", KindGauge, []string{"type"}},
	{"drops_total", KindCounter, []string{"reason", "kind"}},
	{"kernel_drops_total", KindCounter, []string{"interface"}},
	{"queue_bytes", KindGauge, nil},
	{"queue_max_bytes", KindGauge, nil},
	{"batches_sent_total", KindCounter, nil},
	{"batches_acked_total", KindCounter, nil},
	{"dialogs_active", KindGauge, nil},
	{"flows_active", KindGauge, nil},
	{"candidates_active", KindGauge, nil},
	{"full_length_entries", KindGauge, []string{"purpose"}},
	{"evictions_total", KindCounter, []string{"table"}},
	{"dialogs_closed_total", KindCounter, []string{"reason"}},
	{"sip_parse_errors_total", KindCounter, []string{"reason"}},
	{"rtcp_parse_errors_total", KindCounter, []string{"reason"}},
	{"tcp_resync_total", KindCounter, nil},
	{"non_invite_overflow_total", KindCounter, nil},
	{"fingerprints_total", KindCounter, []string{"result"}},
	{"fingerprints_in_progress_total", KindCounter, []string{"result"}},
	{"instructions_total", KindCounter, []string{"type", "status"}},
	{"hep_sent_total", KindCounter, []string{"destination"}},
	{"hep_dropped_total", KindCounter, []string{"destination"}},
	{"hep_errors_total", KindCounter, []string{"destination"}},
	{"connection_state", KindGauge, []string{"state"}},
	{"reconnects_total", KindCounter, nil},
	{"clock_synchronized", KindGauge, nil},
	{"clock_offset_seconds", KindGauge, nil},
	{"clock_round_trip_seconds", KindGauge, nil},
	{"clock_steps_total", KindCounter, nil},
	{"cpu_seconds_total", KindCounter, []string{"mode"}},
	{"resident_memory_bytes", KindGauge, nil},
	{"go_heap_bytes", KindGauge, nil},
}

// Counter is a monotonically increasing count. Methods never allocate.
type Counter struct{ v atomic.Uint64 }

// Inc adds one.
func (c *Counter) Inc() { c.v.Add(1) }

// Add adds n.
func (c *Counter) Add(n uint64) { c.v.Add(n) }

// Value returns the count.
func (c *Counter) Value() uint64 { return c.v.Load() }

// Gauge is a value that goes up and down. Methods never allocate.
type Gauge struct{ bits atomic.Uint64 }

// Set stores v.
func (g *Gauge) Set(v float64) { g.bits.Store(math.Float64bits(v)) }

// Value returns the value.
func (g *Gauge) Value() float64 { return math.Float64frombits(g.bits.Load()) }

type series struct {
	labels  []string
	counter *Counter
	gauge   *Gauge
}

// Registry holds the series of every family. Get series once at setup
// and keep the pointer; the packet path only calls Inc, Add or Set.
type Registry struct {
	mu     sync.Mutex
	byName map[string]*Family
	series map[string]*series // name + \x00 + label values
	order  []string
}

// New returns an empty registry of Families.
func New() *Registry {
	r := &Registry{byName: map[string]*Family{}, series: map[string]*series{}}
	for i := range Families {
		r.byName[Families[i].Name] = &Families[i]
	}
	return r
}

func (r *Registry) get(name string, kind Kind, values []string) *series {
	f, ok := r.byName[name]
	if !ok || f.Kind != kind {
		panic(fmt.Sprintf("metrics: no %s named %s", kind, name))
	}
	if len(values) != len(f.Labels) {
		panic(fmt.Sprintf("metrics: %s takes labels %v, got %d values", name, f.Labels, len(values)))
	}
	key := name + "\x00" + strings.Join(values, "\x00")
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.series[key]
	if !ok {
		s = &series{labels: slices.Clone(values)}
		if kind == KindCounter {
			s.counter = &Counter{}
		} else {
			s.gauge = &Gauge{}
		}
		r.series[key] = s
		r.order = append(r.order, key)
	}
	return s
}

// Counter returns the counter of a family for the label values, in the
// order of the family's labels. It panics on an unknown name or a wrong
// number of values, which are programming errors.
func (r *Registry) Counter(name string, values ...string) *Counter {
	return r.get(name, KindCounter, values).counter
}

// Gauge returns the gauge of a family for the label values.
func (r *Registry) Gauge(name string, values ...string) *Gauge {
	return r.get(name, KindGauge, values).gauge
}

// Label is one label name and value.
type Label struct{ Name, Value string }

// Sample is one series at snapshot time.
type Sample struct {
	Name   string
	Kind   Kind
	Labels []Label
	Value  float64
}

// Snapshot returns every series in creation order.
func (r *Registry) Snapshot() []Sample {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Sample, 0, len(r.order))
	for _, key := range r.order {
		s := r.series[key]
		name, _, _ := strings.Cut(key, "\x00")
		f := r.byName[name]
		sm := Sample{Name: name, Kind: f.Kind}
		for i, v := range s.labels {
			sm.Labels = append(sm.Labels, Label{f.Labels[i], v})
		}
		if s.counter != nil {
			sm.Value = float64(s.counter.Value())
		} else {
			sm.Value = s.gauge.Value()
		}
		out = append(out, sm)
	}
	return out
}
