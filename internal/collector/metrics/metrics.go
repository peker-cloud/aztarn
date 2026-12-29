// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package metrics

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/peker-cloud/aztarn/internal/procself"
)

// Kind is counter, gauge or histogram.
type Kind string

// Metric kinds.
const (
	KindCounter   Kind = "counter"
	KindGauge     Kind = "gauge"
	KindHistogram Kind = "histogram"
)

// MaxNodes is the number of distinct `node` label values per family; the
// rest are summed under "other" (contracts/metrics.md).
const MaxNodes = 1000

// OtherNode is the folded `node` label value.
const OtherNode = "other"

// Family is one metric name with its fixed label names.
type Family struct {
	Name    string
	Kind    Kind
	Labels  []string
	Buckets []float64 // histograms
}

// HelpKey is the catalog key of the family's description.
func (f Family) HelpKey() string { return "metric." + f.Name }

var (
	secondsBuckets = []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10}
	jobBuckets     = []float64{0.01, 0.1, 1, 10, 60, 300, 900, 1800, 3600, 7200}
	// A call takes microseconds to analyze.
	analysisBuckets = []float64{0.00001, 0.000025, 0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.05, 0.25, 1}
	recordBuckets   = []float64{1, 10, 50, 100, 250, 500, 1000, 5000}
	stepBuckets     = []float64{1, 2, 5, 10, 25, 50, 100, 250}
)

// Reasons of collector_drops_total that storage adds (spec 003).
const (
	ReasonDetailTooLarge = "detail_too_large"      // the row of the call is stored
	ReasonNonInviteDay   = "non_invite_tx_day_cap" // storage.non_invite_tx.max_per_day
	ReasonNonInviteOpen  = "non_invite_tx_cap"     // open transactions per shard
)

// Families is the complete, fixed list of collector metrics
// (contracts/metrics.md).
var Families = []Family{
	{Name: "collector_ingest_items_total", Kind: KindCounter, Labels: []string{"kind", "source"}},
	{Name: "collector_drops_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_agent_drops_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_hep_refused_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_active_calls", Kind: KindGauge},
	{Name: "collector_calls_closed_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_evicted_total", Kind: KindCounter, Labels: []string{"stored"}},
	{Name: "collector_shard_inbox_items", Kind: KindGauge, Labels: []string{"shard"}},
	{Name: "collector_write_queue_bytes", Kind: KindGauge},
	{Name: "collector_write_batch_records", Kind: KindHistogram, Buckets: recordBuckets},
	{Name: "collector_write_seconds", Kind: KindHistogram, Labels: []string{"result"}, Buckets: secondsBuckets},
	{Name: "collector_live_subscribers", Kind: KindGauge},
	{Name: "collector_live_event_delay_seconds", Kind: KindHistogram, Buckets: secondsBuckets},
	{Name: "collector_agents_connected", Kind: KindGauge},
	{Name: "collector_enrollments_total", Kind: KindCounter, Labels: []string{"result"}},
	{Name: "collector_agent_handshake_refused_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_agent_ignored_frames_total", Kind: KindCounter, Labels: []string{"kind"}},
	{Name: "collector_node_clock_offset_seconds", Kind: KindGauge, Labels: []string{"node", "source"}},
	{Name: "collector_node_clock_confidence", Kind: KindGauge, Labels: []string{"node"}},
	{Name: "collector_events_total", Kind: KindCounter, Labels: []string{"type"}},
	{Name: "collector_process_cpu_seconds_total", Kind: KindCounter},
	{Name: "collector_process_resident_bytes", Kind: KindGauge},
	{Name: "collector_go_heap_bytes", Kind: KindGauge},

	// Storage (spec 003 contracts/metrics.md). A gauge that is not
	// measured has no series.
	{Name: "collector_storage_rows_total", Kind: KindCounter, Labels: []string{"type"}},
	{Name: "collector_storage_bytes_per_call", Kind: KindGauge},
	{Name: "collector_storage_retries_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_storage_redirected_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_storage_partitions", Kind: KindGauge, Labels: []string{"type", "state"}},
	{Name: "collector_storage_bytes", Kind: KindGauge, Labels: []string{"type"}},
	{Name: "collector_storage_free_ratio", Kind: KindGauge},
	{Name: "collector_storage_paused", Kind: KindGauge},
	{Name: "collector_storage_prepared_days", Kind: KindGauge},
	{Name: "collector_storage_read_seconds", Kind: KindHistogram, Labels: []string{"op", "result"}, Buckets: secondsBuckets},
	{Name: "collector_storage_job_seconds", Kind: KindHistogram, Labels: []string{"kind", "result"}, Buckets: jobBuckets},
	{Name: "collector_storage_last_success_timestamp_seconds", Kind: KindGauge, Labels: []string{"kind"}},
	{Name: "collector_archive_pending_age_seconds", Kind: KindGauge},
	{Name: "collector_archive_bytes_total", Kind: KindCounter},

	// Search and API (spec 004 contracts/metrics.md). No label holds a
	// query, a number, an address or a token.
	{Name: "collector_api_requests_total", Kind: KindCounter, Labels: []string{"endpoint", "status"}},
	{Name: "collector_api_request_seconds", Kind: KindHistogram, Labels: []string{"endpoint"}, Buckets: secondsBuckets},
	{Name: "collector_api_connections", Kind: KindGauge},
	{Name: "collector_api_streams", Kind: KindGauge},
	{Name: "collector_api_refused_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_api_tokens", Kind: KindGauge, Labels: []string{"state"}},
	{Name: "collector_api_certificate_expiry_timestamp_seconds", Kind: KindGauge},
	{Name: "collector_search_total", Kind: KindCounter, Labels: []string{"result"}},
	{Name: "collector_search_seconds", Kind: KindHistogram, Labels: []string{"kind"}, Buckets: secondsBuckets},
	{Name: "collector_search_steps", Kind: KindHistogram, Buckets: stepBuckets},
	{Name: "collector_search_steps_cut_total", Kind: KindCounter},
	{Name: "collector_search_active", Kind: KindGauge},
	{Name: "collector_deep_search_jobs", Kind: KindGauge, Labels: []string{"state"}},
	{Name: "collector_deep_search_ended_total", Kind: KindCounter, Labels: []string{"state"}},
	{Name: "collector_deep_search_calls_total", Kind: KindCounter, Labels: []string{"result"}},
	{Name: "collector_deep_search_busy_seconds_total", Kind: KindCounter},
	{Name: "collector_deep_search_read_bytes_total", Kind: KindCounter},
	{Name: "collector_access_log_bytes", Kind: KindGauge},
	{Name: "collector_access_log_records_total", Kind: KindCounter, Labels: []string{"result"}},
	{Name: "collector_access_log_deleted_total", Kind: KindCounter, Labels: []string{"reason"}},

	// Web UI (spec 005 contracts/metrics.md). No label holds an address, a
	// query, a name or a token.
	{Name: "collector_ui_requests_total", Kind: KindCounter, Labels: []string{"page", "status"}},
	{Name: "collector_ui_request_seconds", Kind: KindHistogram, Labels: []string{"page"}, Buckets: secondsBuckets},
	{Name: "collector_ui_sessions", Kind: KindGauge, Labels: []string{"kind"}},
	{Name: "collector_ui_sign_ins_total", Kind: KindCounter, Labels: []string{"result"}},
	{Name: "collector_ui_sessions_ended_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_ui_panels", Kind: KindGauge},
	{Name: "collector_ui_boards", Kind: KindGauge},
	{Name: "collector_ui_board_seconds", Kind: KindHistogram, Buckets: secondsBuckets},

	// Quality and diagnostics (spec 006 contracts/configuration.md). A label
	// never holds a trunk, a number or a name.
	{Name: "collector_analysis_seconds", Kind: KindHistogram, Labels: []string{"when"}, Buckets: analysisBuckets},
	{Name: "collector_analysis_outcomes_total", Kind: KindCounter, Labels: []string{"rule", "result"}},
	{Name: "collector_analysis_not_evaluated_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_findings_total", Kind: KindCounter, Labels: []string{"rule", "severity", "suppressed"}},
	{Name: "collector_analysis_live_paused", Kind: KindGauge},
	{Name: "collector_series_bytes", Kind: KindGauge},
	{Name: "collector_series_refused_total", Kind: KindCounter},
	{Name: "collector_coverage_entries", Kind: KindGauge},
	{Name: "collector_coverage_evicted_total", Kind: KindCounter},
	{Name: "collector_node_drop_intervals_joined_total", Kind: KindCounter},
	{Name: "collector_quality_keys", Kind: KindGauge},
	{Name: "collector_quality_folded_total", Kind: KindCounter},
	{Name: "collector_definitions_version", Kind: KindGauge},

	// Leg correlation (spec 007 contracts/configuration.md). A label never
	// holds a Call-ID, a number or a header value.
	{Name: "collector_links_total", Kind: KindCounter, Labels: []string{"method"}},
	{Name: "collector_links_withdrawn_total", Kind: KindCounter, Labels: []string{"method"}},
	{Name: "collector_links_rejected_total", Kind: KindCounter, Labels: []string{"method"}},
	{Name: "collector_links_pending", Kind: KindGauge},
	{Name: "collector_correlation_not_evaluated_total", Kind: KindCounter, Labels: []string{"method", "reason"}},
	{Name: "collector_correlation_seconds", Kind: KindHistogram, Buckets: analysisBuckets},
	{Name: "collector_correlation_bytes", Kind: KindGauge},
	{Name: "collector_correlation_legs", Kind: KindGauge},
	{Name: "collector_correlation_dropped_total", Kind: KindCounter, Labels: []string{"reason"}},
	{Name: "collector_correlation_values_set_aside", Kind: KindGauge},
	{Name: "collector_platform_up", Kind: KindGauge, Labels: []string{"platform"}},
	{Name: "collector_platform_last_event_seconds", Kind: KindGauge, Labels: []string{"platform"}},
	{Name: "collector_platform_errors_total", Kind: KindCounter, Labels: []string{"platform", "reason"}},
	{Name: "collector_pairs_total", Kind: KindCounter, Labels: []string{"result"}},

	// Users, access and audit (spec 008 contracts/configuration.md). No label
	// is the name of a person, group or tenant.
	{Name: "collector_sign_ins_total", Kind: KindCounter, Labels: []string{"method", "result"}},
	{Name: "collector_sign_in_seconds", Kind: KindHistogram, Labels: []string{"method"}, Buckets: secondsBuckets},
	{Name: "collector_users", Kind: KindGauge, Labels: []string{"state"}},
	{Name: "collector_sso_up", Kind: KindGauge, Labels: []string{"provider"}},
	{Name: "collector_sso_requests_total", Kind: KindCounter, Labels: []string{"provider", "result"}},
	{Name: "collector_audit_bytes", Kind: KindGauge, Labels: []string{"record"}},
	{Name: "collector_audit_forward_dropped_total", Kind: KindCounter},
	{Name: "collector_access_scope_total", Kind: KindCounter, Labels: []string{"limit"}},

	// Alerts (spec 009 contracts/metrics.md). destination is a name of the
	// configuration.
	{Name: "collector_alert_rules", Kind: KindGauge, Labels: []string{"state"}},
	{Name: "collector_alerts_active", Kind: KindGauge, Labels: []string{"severity", "silenced"}},
	{Name: "collector_alert_evaluation_seconds", Kind: KindHistogram, Buckets: secondsBuckets},
	{Name: "collector_alert_evaluations_skipped_total", Kind: KindCounter},
	{Name: "collector_alert_bytes", Kind: KindGauge},
	{Name: "collector_alert_deliveries_total", Kind: KindCounter, Labels: []string{"destination", "result"}},
	{Name: "collector_alert_queue", Kind: KindGauge, Labels: []string{"destination"}},
	{Name: "collector_alert_dropped_total", Kind: KindCounter, Labels: []string{"destination"}},
	{Name: "collector_alert_destination_up", Kind: KindGauge, Labels: []string{"destination"}},
	{Name: "collector_metrics_series", Kind: KindGauge},
	{Name: "collector_metrics_folded_total", Kind: KindCounter},
}

// milliseconds names the counters that hold milliseconds and are written in
// seconds.
var milliseconds = map[string]bool{"collector_process_cpu_seconds_total": true, "collector_deep_search_busy_seconds_total": true}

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

// Add adds d (negative to subtract).
func (g *Gauge) Add(d float64) {
	for {
		old := g.bits.Load()
		if g.bits.CompareAndSwap(old, math.Float64bits(math.Float64frombits(old)+d)) {
			return
		}
	}
}

// Value returns the value.
func (g *Gauge) Value() float64 { return math.Float64frombits(g.bits.Load()) }

// Histogram counts observations in fixed buckets. Observe never allocates.
type Histogram struct {
	bounds []float64
	counts []atomic.Uint64 // one per bound, plus +Inf
	sum    Gauge
	mu     sync.Mutex // serializes the float sum only
}

// Observe records v.
func (h *Histogram) Observe(v float64) {
	i, _ := slices.BinarySearch(h.bounds, v)
	h.counts[i].Add(1)
	h.mu.Lock()
	h.sum.Set(h.sum.Value() + v)
	h.mu.Unlock()
}

// Count returns the number of observations.
func (h *Histogram) Count() uint64 {
	var n uint64
	for i := range h.counts {
		n += h.counts[i].Load()
	}
	return n
}

// Mean returns the mean of the observations, 0 without any.
func (h *Histogram) Mean() float64 {
	if n := h.Count(); n > 0 {
		return h.sum.Value() / float64(n)
	}
	return 0
}

// Quantile estimates the q quantile (0–1) as the upper bound of the bucket
// holding it; +Inf when it is above the last bound.
func (h *Histogram) Quantile(q float64) float64 {
	total := h.Count()
	if total == 0 {
		return 0
	}
	rank := uint64(math.Ceil(q * float64(total)))
	var n uint64
	for i := range h.counts {
		n += h.counts[i].Load()
		if n >= rank {
			if i < len(h.bounds) {
				return h.bounds[i]
			}
			return math.Inf(1)
		}
	}
	return math.Inf(1)
}

type series struct {
	values []string
	c      *Counter
	g      *Gauge
	h      *Histogram
}

// Registry holds the series of every family. Get a series once and keep
// the pointer; hot paths only call Inc, Add, Set or Observe.
type Registry struct {
	mu     sync.Mutex
	byName map[string]*Family
	series map[string]*series
	order  []string
	nodes  map[string]map[string]bool // family → node values in use
}

// New returns an empty registry of Families.
func New() *Registry {
	r := &Registry{byName: map[string]*Family{}, series: map[string]*series{}, nodes: map[string]map[string]bool{}}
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
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := slices.Index(f.Labels, "node"); i >= 0 {
		values = slices.Clone(values)
		used := r.nodes[name]
		if used == nil {
			used = map[string]bool{}
			r.nodes[name] = used
		}
		if !used[values[i]] {
			if len(used) >= MaxNodes {
				values[i] = OtherNode
			} else {
				used[values[i]] = true
			}
		}
	}
	key := name + "\x00" + strings.Join(values, "\x00")
	s, ok := r.series[key]
	if !ok {
		s = &series{values: slices.Clone(values)}
		switch kind {
		case KindCounter:
			s.c = &Counter{}
		case KindGauge:
			s.g = &Gauge{}
		case KindHistogram:
			s.h = &Histogram{bounds: f.Buckets, counts: make([]atomic.Uint64, len(f.Buckets)+1)}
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
	return r.get(name, KindCounter, values).c
}

// Gauge returns the gauge of a family for the label values.
func (r *Registry) Gauge(name string, values ...string) *Gauge {
	return r.get(name, KindGauge, values).g
}

// Histogram returns the histogram of a family for the label values.
func (r *Registry) Histogram(name string, values ...string) *Histogram {
	return r.get(name, KindHistogram, values).h
}

// UpdateProcess reads the process CPU time, resident memory and Go heap.
func (r *Registry) UpdateProcess() {
	if u, ok := procself.Read(); ok {
		cpu := r.Counter("collector_process_cpu_seconds_total")
		ms := uint64((u.UserS + u.SystemS) * 1000)
		if cur := cpu.Value(); ms > cur {
			cpu.Add(ms - cur) // stored in milliseconds, written in seconds
		}
		r.Gauge("collector_process_resident_bytes").Set(float64(u.RSSBytes))
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	r.Gauge("collector_go_heap_bytes").Set(float64(m.HeapAlloc))
}

// WriteText writes every series in the Prometheus text format 0.0.4.
func (r *Registry) WriteText(w io.Writer) error { return r.write(w, nil) }

// count is how many series are written.
func (r *Registry) count() (n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.series {
		if n++; s.h != nil {
			n += len(s.h.bounds) + 2
		}
	}
	return n
}

func (r *Registry) write(w io.Writer, without func(*Family) bool) error {
	r.mu.Lock()
	keys := slices.Clone(r.order)
	r.mu.Unlock()
	slices.Sort(keys)
	bw := bufio.NewWriter(w)
	last := ""
	for _, key := range keys {
		r.mu.Lock()
		s := r.series[key]
		r.mu.Unlock()
		name, _, _ := strings.Cut(key, "\x00")
		f := r.byName[name]
		if without != nil && without(f) {
			continue
		}
		if name != last {
			fmt.Fprintf(bw, "# TYPE %s %s\n", name, f.Kind)
			last = name
		}
		labels := labelText(f.Labels, s.values, "", "")
		switch {
		case s.c != nil:
			v := float64(s.c.Value())
			if milliseconds[name] {
				v /= 1000
			}
			fmt.Fprintf(bw, "%s%s %s\n", name, labels, num(v))
		case s.g != nil:
			fmt.Fprintf(bw, "%s%s %s\n", name, labels, num(s.g.Value()))
		case s.h != nil:
			var cum uint64
			for i, b := range s.h.bounds {
				cum += s.h.counts[i].Load()
				fmt.Fprintf(bw, "%s_bucket%s %d\n", name, labelText(f.Labels, s.values, "le", num(b)), cum)
			}
			cum += s.h.counts[len(s.h.bounds)].Load()
			fmt.Fprintf(bw, "%s_bucket%s %d\n", name, labelText(f.Labels, s.values, "le", "+Inf"), cum)
			fmt.Fprintf(bw, "%s_sum%s %s\n", name, labels, num(s.h.sum.Value()))
			fmt.Fprintf(bw, "%s_count%s %d\n", name, labels, cum)
		}
	}
	return bw.Flush()
}

func labelText(names, values []string, extraName, extraValue string) string {
	if len(names) == 0 && extraName == "" {
		return ""
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, n := range names {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(n)
		b.WriteString(`="`)
		b.WriteString(escape(values[i]))
		b.WriteByte('"')
	}
	if extraName != "" {
		if len(names) > 0 {
			b.WriteByte(',')
		}
		b.WriteString(extraName)
		b.WriteString(`="`)
		b.WriteString(extraValue)
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

func escape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

func num(v float64) string {
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}
