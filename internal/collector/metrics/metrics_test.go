// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package metrics

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// contractNames is the metric table of contracts/metrics.md of 002 to 005
// and contracts/configuration.md of 006 and 007, in order.
var contractNames = []string{
	"collector_ingest_items_total", "collector_drops_total", "collector_agent_drops_total", "collector_hep_refused_total",
	"collector_active_calls", "collector_calls_closed_total", "collector_evicted_total", "collector_shard_inbox_items",
	"collector_write_queue_bytes", "collector_write_batch_records", "collector_write_seconds", "collector_live_subscribers",
	"collector_live_event_delay_seconds", "collector_agents_connected", "collector_enrollments_total",
	"collector_agent_handshake_refused_total", "collector_agent_ignored_frames_total", "collector_node_clock_offset_seconds", "collector_node_clock_confidence",
	"collector_events_total", "collector_process_cpu_seconds_total", "collector_process_resident_bytes", "collector_go_heap_bytes",
	"collector_storage_rows_total", "collector_storage_bytes_per_call", "collector_storage_retries_total",
	"collector_storage_redirected_total", "collector_storage_partitions", "collector_storage_bytes", "collector_storage_free_ratio",
	"collector_storage_paused", "collector_storage_prepared_days", "collector_storage_read_seconds", "collector_storage_job_seconds",
	"collector_storage_last_success_timestamp_seconds", "collector_archive_pending_age_seconds", "collector_archive_bytes_total",
	"collector_api_requests_total", "collector_api_request_seconds", "collector_api_connections", "collector_api_streams",
	"collector_api_refused_total", "collector_api_tokens", "collector_api_certificate_expiry_timestamp_seconds",
	"collector_search_total", "collector_search_seconds", "collector_search_steps", "collector_search_steps_cut_total", "collector_search_active",
	"collector_deep_search_jobs", "collector_deep_search_ended_total", "collector_deep_search_calls_total",
	"collector_deep_search_busy_seconds_total", "collector_deep_search_read_bytes_total",
	"collector_access_log_bytes", "collector_access_log_records_total", "collector_access_log_deleted_total",
	"collector_ui_requests_total", "collector_ui_request_seconds", "collector_ui_sessions", "collector_ui_sign_ins_total",
	"collector_ui_sessions_ended_total", "collector_ui_panels", "collector_ui_boards", "collector_ui_board_seconds",
	"collector_analysis_seconds",
	"collector_analysis_outcomes_total",
	"collector_analysis_not_evaluated_total",
	"collector_findings_total",
	"collector_analysis_live_paused",
	"collector_series_bytes",
	"collector_series_refused_total",
	"collector_coverage_entries",
	"collector_coverage_evicted_total",
	"collector_node_drop_intervals_joined_total",
	"collector_quality_keys",
	"collector_quality_folded_total",
	"collector_definitions_version",
	"collector_links_total",
	"collector_links_withdrawn_total",
	"collector_links_rejected_total",
	"collector_links_pending",
	"collector_correlation_not_evaluated_total",
	"collector_correlation_seconds",
	"collector_correlation_bytes",
	"collector_correlation_legs",
	"collector_correlation_dropped_total",
	"collector_correlation_values_set_aside",
	"collector_platform_up",
	"collector_platform_last_event_seconds",
	"collector_platform_errors_total",
	"collector_pairs_total",
	"collector_sign_ins_total",
	"collector_sign_in_seconds",
	"collector_users",
	"collector_sso_up",
	"collector_sso_requests_total",
	"collector_audit_bytes",
	"collector_audit_forward_dropped_total",
	"collector_access_scope_total",
	"collector_alert_rules", "collector_alerts_active", "collector_alert_evaluation_seconds", "collector_alert_evaluations_skipped_total", "collector_alert_bytes", "collector_alert_deliveries_total",
	"collector_alert_queue", "collector_alert_dropped_total", "collector_alert_destination_up", "collector_metrics_series", "collector_metrics_folded_total",
}

// The labels of search, API and web UI have fixed sets of values: none of them can
// hold a query, a number, an address or a token.
//
// Requirements: 004/FR-031, 005/FR-031
func TestSearchLabels(t *testing.T) {
	fixed := map[string]bool{"endpoint": true, "status": true, "reason": true, "state": true, "result": true, "kind": true, "page": true, "limit": true}
	for _, f := range Families {
		if !strings.HasPrefix(f.Name, "collector_api_") && !strings.Contains(f.Name, "search") && !strings.HasPrefix(f.Name, "collector_access_") && !strings.HasPrefix(f.Name, "collector_ui_") {
			continue
		}
		for _, l := range f.Labels {
			if !fixed[l] {
				t.Errorf("%s has the label %s", f.Name, l)
			}
		}
	}
	r := New()
	r.Counter("collector_deep_search_busy_seconds_total").Add(1500) // milliseconds
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "collector_deep_search_busy_seconds_total 1.5\n") {
		t.Errorf("busy time:\n%s", b.String())
	}
}

// The labels of the analysis hold rules, results, reasons and severities, all
// fixed by the program. A trunk, a number or a name is never one: metrics by
// trunk are of spec 009.
//
// Requirements: 006/FR-040
func TestAnalysisLabels(t *testing.T) {
	fixed := map[string]bool{"when": true, "rule": true, "result": true, "reason": true, "severity": true, "suppressed": true}
	n := 0
	for _, f := range Families {
		for _, p := range []string{"collector_analysis_", "collector_findings_", "collector_series_", "collector_coverage_", "collector_node_drop_", "collector_quality_", "collector_definitions_"} {
			if !strings.HasPrefix(f.Name, p) {
				continue
			}
			n++
			for _, l := range f.Labels {
				if !fixed[l] {
					t.Errorf("%s has the label %s", f.Name, l)
				}
			}
		}
	}
	if n != 13 {
		t.Errorf("%d metrics, want 13", n)
	}
}

// The name of a platform is from the configuration, 16 at most. No label can
// hold a Call-ID, a number or the value of a header.
//
// Requirements: 007/FR-010
func TestCorrelationLabels(t *testing.T) {
	fixed := map[string]bool{"method": true, "reason": true, "platform": true, "result": true}
	n := 0
	for _, f := range Families {
		for _, p := range []string{"collector_links_", "collector_correlation_", "collector_platform_", "collector_pairs_"} {
			if !strings.HasPrefix(f.Name, p) {
				continue
			}
			n++
			for _, l := range f.Labels {
				if !fixed[l] {
					t.Errorf("%s has the label %s", f.Name, l)
				}
			}
		}
	}
	if n != 14 {
		t.Errorf("%d metrics, want 14", n)
	}
}

// The labels are the method, the result, the kind of limit, and the name that
// the configuration gives to a provider, 8 at most. A person, a group, a
// tenant or an address is never one.
//
// Requirements: 008/FR-028
func TestAccountLabels(t *testing.T) {
	fixed := map[string]bool{"method": true, "result": true, "state": true, "provider": true, "record": true, "limit": true}
	n := 0
	for _, f := range Families {
		for _, p := range []string{"collector_sign_in", "collector_users", "collector_sso_", "collector_audit_", "collector_access_scope_"} {
			if !strings.HasPrefix(f.Name, p) {
				continue
			}
			n++
			for _, l := range f.Labels {
				if !fixed[l] {
					t.Errorf("%s has the label %s", f.Name, l)
				}
			}
		}
	}
	if n != 8 {
		t.Errorf("%d metrics, want 8", n)
	}
}

// destination is a name of the configuration, 16 at most, and the others have
// fixed values. A rule, trunk or tenant is never one.
//
// Requirements: 009/FR-010
func TestAlertLabels(t *testing.T) {
	n := 0
	for _, f := range Families {
		if !strings.HasPrefix(f.Name, "collector_alert") && !strings.HasPrefix(f.Name, "collector_metrics_") {
			continue
		}
		n++
		for _, l := range f.Labels {
			if !slices.Contains([]string{"state", "severity", "silenced", "destination", "result"}, l) {
				t.Errorf("%s has the label %s", f.Name, l)
			}
		}
	}
	if n != 11 {
		t.Errorf("%d metrics, want 11", n)
	}
}

// Requirements: 002/FR-022, 003/FR-024, 004/FR-031, 005/FR-031, 006/FR-040, 007/FR-010, 008/FR-028, 009/FR-010
func TestFamiliesMatchContract(t *testing.T) {
	if len(Families) != len(contractNames) {
		t.Fatalf("%d families, contract lists %d", len(Families), len(contractNames))
	}
	for i, f := range Families {
		if f.Name != contractNames[i] {
			t.Errorf("family %d is %s, want %s", i, f.Name, contractNames[i])
		}
		if f.Kind == KindHistogram && len(f.Buckets) == 0 {
			t.Errorf("%s has no buckets", f.Name)
		}
	}
}

// Requirements: 002/FR-022
func TestPrometheusText(t *testing.T) {
	r := New()
	r.Counter("collector_ingest_items_total", "sip", "agent").Add(3)
	r.Counter("collector_drops_total", "hops_cap").Inc()
	r.Gauge("collector_active_calls").Set(812)
	r.Gauge("collector_node_clock_offset_seconds", `pbx"1`, "measured").Set(-0.062)
	h := r.Histogram("collector_write_seconds", "ok")
	h.Observe(0.003)
	h.Observe(0.2)
	h.Observe(20)
	r.UpdateProcess()
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"# TYPE collector_ingest_items_total counter\n",
		`collector_ingest_items_total{kind="sip",source="agent"} 3` + "\n",
		`collector_drops_total{reason="hops_cap"} 1` + "\n",
		"collector_active_calls 812\n",
		`collector_node_clock_offset_seconds{node="pbx\"1",source="measured"} -0.062` + "\n",
		"# TYPE collector_write_seconds histogram\n",
		`collector_write_seconds_bucket{result="ok",le="0.005"} 1` + "\n",
		`collector_write_seconds_bucket{result="ok",le="0.25"} 2` + "\n",
		`collector_write_seconds_bucket{result="ok",le="+Inf"} 3` + "\n",
		`collector_write_seconds_count{result="ok"} 3` + "\n",
		"collector_go_heap_bytes ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if q := h.Quantile(0.5); q != 0.25 {
		t.Errorf("p50 = %v", q)
	}
	if q := h.Quantile(0.99); !math.IsInf(q, 1) {
		t.Errorf("p99 = %v", q)
	}
}

// Requirements: 002/FR-022
func TestNodeLabelFold(t *testing.T) {
	r := New()
	for i := range MaxNodes + 5 {
		r.Gauge("collector_node_clock_confidence", fmt.Sprintf("hep/%d", i)).Set(1)
	}
	var b bytes.Buffer
	_ = r.WriteText(&b)
	if n := strings.Count(b.String(), "collector_node_clock_confidence{"); n != MaxNodes+1 {
		t.Errorf("%d series, want %d plus other", n, MaxNodes)
	}
	if !strings.Contains(b.String(), `collector_node_clock_confidence{node="other"}`) {
		t.Error("no other series")
	}
	// A node already known keeps its own series.
	if r.Gauge("collector_node_clock_confidence", "hep/0") == r.Gauge("collector_node_clock_confidence", "hep/9999") {
		t.Error("known node folded")
	}
}

// Requirements: 002/FR-022
func TestWrongUsePanics(t *testing.T) {
	for name, f := range map[string]func(){
		"unknown":     func() { New().Counter("collector_nope") },
		"wrong kind":  func() { New().Gauge("collector_drops_total", "x") },
		"label count": func() { New().Counter("collector_drops_total") },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}

func BenchmarkCounterInc(b *testing.B) {
	c := New().Counter("collector_drops_total", "hops_cap")
	b.ReportAllocs()
	for b.Loop() {
		c.Inc()
	}
}

// Requirements: 003/FR-024
func TestStorageMetrics(t *testing.T) {
	r := New()
	r.Counter("collector_storage_redirected_total", "implausible_time").Inc()
	r.Counter("collector_drops_total", ReasonDetailTooLarge).Inc()
	r.Gauge("collector_storage_partitions", "call", "frozen").Set(12)
	r.Histogram("collector_storage_job_seconds", "freeze", "ok").Observe(1200)
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		`collector_storage_redirected_total{reason="implausible_time"} 1` + "\n",
		`collector_drops_total{reason="detail_too_large"} 1` + "\n",
		`collector_storage_partitions{type="call",state="frozen"} 12` + "\n",
		`collector_storage_job_seconds_bucket{kind="freeze",result="ok",le="1800"} 1` + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	// What is not measured is absent, never 0.
	for _, name := range []string{"collector_storage_free_ratio ", "collector_archive_pending_age_seconds "} {
		if strings.Contains(out, "\n"+name) {
			t.Errorf("%s has a value without a measurement", name)
		}
	}
}
