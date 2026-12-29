// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package metrics

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func page(t testing.TB, p *Page, names bool) string {
	t.Helper()
	var b bytes.Buffer
	if err := p.Write(&b, names); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// line is in the exposition format 0.0.4.
var line = regexp.MustCompile(`^[a-z_]+(\{([a-z_]+="([^"\\\n]|\\["\\n])*",?)+\})? (\+Inf|-?[0-9.e+-]+)$`)

func none() CallEnd { return CallEnd{SRD: -1, Duration: -1, Jitter: -1, MOS: -1} }

// Requirements: 009/FR-010
func TestCallFamilies(t *testing.T) {
	r := New()
	c := NewCalls(r, 25000, nil)
	p := &Page{Registry: r, Calls: c, Tenant: func(string) string { return "acme" }}
	a, b := CallPlace{Node: "edge-a", TrunkIn: "carrier-a", TrunkOut: "carrier-b", Tenant: "acme", TenantOut: "globex"}, CallPlace{Node: "edge-b"}
	c.Started(nil, &a)
	c.Started(nil, &b)
	c.Started(nil, &CallPlace{Node: "edge-b", TrunkIn: "same", TrunkOut: "same"})
	e := CallEnd{Attempt: true, Effective: true, MediaKnown: true, OneWay: true, PacketsExpected: 100, PacketsLost: 3, SRD: 1.5, Duration: 61, Jitter: 0.01, MOS: 4.2}
	c.Ended(&a, &e)
	f := none()
	f.Attempt, f.Result = true, 3 // 5xx
	c.Ended(&b, &f)
	c.Progress(func(yield func(CallPlace, int)) { yield(a, 3) })
	text := page(t, p, true)
	for _, want := range []string{
		"aztarn_calls_attempts_total 3", `aztarn_trunk_attempts_total{trunk="carrier-a",tenant="acme",direction="in"} 1`, `aztarn_trunk_attempts_total{trunk="carrier-b",tenant="acme",direction="out"} 1`,
		`aztarn_trunk_attempts_total{trunk="none",tenant="",direction="in"} 1`, `aztarn_trunk_attempts_total{trunk="same",tenant="acme",direction="in"} 1`, `aztarn_node_attempts_total{node="edge-b"} 2`,
		`aztarn_tenant_attempts_total{tenant="globex"} 1`, `aztarn_calls_ended_total{result="answered"} 1`, `aztarn_calls_ended_total{result="5xx"} 1`, `aztarn_calls_ended_total{result="none"} 0`, "aztarn_calls_effective_total 1",
		"aztarn_calls_in_progress 3", `aztarn_tenant_in_progress{tenant="acme"} 3`, `aztarn_node_in_progress{node="edge-b"} 0`, "aztarn_calls_media_known_total 1", "aztarn_calls_one_way_total 1", "aztarn_calls_no_media_total 0",
		`aztarn_calls_srd_seconds_bucket{le="1"} 0`, `aztarn_calls_srd_seconds_bucket{le="2"} 1`, `aztarn_calls_srd_seconds_bucket{le="+Inf"} 1`, "aztarn_calls_srd_seconds_sum 1.5", "aztarn_calls_srd_seconds_count 1",
		`aztarn_trunk_duration_seconds_bucket{trunk="carrier-a",tenant="acme",direction="in",le="180"} 1`, "aztarn_calls_packets_expected_total 100", "aztarn_calls_packets_lost_total 3", "aztarn_calls_jitter_seconds_sum 0.01",
		"aztarn_calls_jitter_seconds_count 1", "aztarn_calls_mos_sum 4.2", "aztarn_calls_mos_count 1", "# TYPE aztarn_calls_mos summary", "# TYPE aztarn_trunk_srd_seconds histogram", "# TYPE aztarn_node_in_progress gauge",
	} {
		if !strings.Contains(text, want+"\n") {
			t.Errorf("no %s", want)
		}
	}
	seen := map[string]bool{}
	for l := range strings.Lines(text) {
		l = strings.TrimSuffix(l, "\n")
		if name, ok := strings.CutPrefix(l, "# TYPE "); ok {
			if seen[name] {
				t.Errorf("%s is in two places", name)
			}
			seen[name] = true
		} else if !line.MatchString(l) {
			t.Errorf("not in the format: %s", l)
		}
	}
	// Each trunk, node and tenant has the series that the limit counts with.
	n := strings.Count(text, `{tenant="globex"`)
	if n != seriesOfCalls {
		t.Errorf("%d series of a tenant, and the limit counts %d", n, seriesOfCalls)
	}
	for _, f := range CallFamilies() {
		if !seen[f.Name+" "+string(f.Kind)] {
			t.Errorf("%s is not written", f.Name)
		}
	}
	// Without the right there are no names.
	plain := page(t, p, false)
	for _, hidden := range []string{"carrier-a", "acme", "globex", "aztarn_trunk_", "aztarn_tenant_"} {
		if strings.Contains(plain, hidden) {
			t.Errorf("%s is shown", hidden)
		}
	}
	if !strings.Contains(plain, "aztarn_calls_attempts_total 3\n") || !strings.Contains(plain, `{node="edge-a"}`) {
		t.Error("the total and the nodes are for everybody")
	}
}

// A call gets its outgoing trunk after its start, and only at its end is it
// known that it has none.
//
// Requirements: 009/FR-010
func TestAttemptInALaterPlace(t *testing.T) {
	r := New()
	c := NewCalls(r, 25000, nil)
	p := &Page{Registry: r, Calls: c}
	a, b, end := CallPlace{Node: "n"}, CallPlace{Node: "n", TrunkOut: "x", Tenant: "acme"}, none()
	end.Attempt = true
	c.Started(nil, &a)
	c.Started(&a, &b)
	c.Started(&b, &b)
	c.Ended(&b, &end)
	text := page(t, p, true)
	for _, want := range []string{"aztarn_calls_attempts_total 1", `aztarn_node_attempts_total{node="n"} 1`, `aztarn_trunk_attempts_total{trunk="x",tenant="",direction="out"} 1`, `aztarn_tenant_attempts_total{tenant="acme"} 1`} {
		if !strings.Contains(text, want+"\n") {
			t.Errorf("no %s", want)
		}
	}
	if strings.Contains(text, `trunk="none"`) {
		t.Error("it has a trunk")
	}
}

// Requirements: 009/FR-009, 009/FR-025
func TestNamesAreEscaped(t *testing.T) {
	r := New()
	c := NewCalls(r, 25000, nil)
	name := "a\"} 1\nevil_total{x=\"\\"
	c.Started(nil, &CallPlace{Node: name, TrunkIn: name, Tenant: name})
	p := &Page{Registry: r, Calls: c, Tenant: func(string) string { return name }, Agents: func() []Agent {
		return []Agent{{Node: name, Counters: map[string]float64{`packets_total{interface="eth0",type="sip"}`: 5, "other_total": 1}, Gauges: map[string]float64{"queue_bytes": 7}}, {Node: "b", Gauges: map[string]float64{"queue_bytes": 8}}}
	}, AgentFamilies: []AgentFamily{{"packets_total", "aztarn_agent_packets_total", true}, {"queue_bytes", "aztarn_agent_queue_bytes", false}}}
	text := page(t, p, true)
	for l := range strings.Lines(text) {
		if l = strings.TrimSuffix(l, "\n"); !strings.HasPrefix(l, "# ") && !line.MatchString(l) {
			t.Errorf("not in the format: %s", l)
		}
	}
	if !strings.Contains(text, `,interface="eth0",type="sip"} 5`) || !strings.Contains(text, `aztarn_agent_queue_bytes{node="b"} 8`) || strings.Contains(text, "other_total") || strings.Count(text, "# TYPE aztarn_agent_queue_bytes gauge") != 1 {
		t.Error("the metrics of the agents")
	}
}

// The limit joins what is new. What is there goes on.
//
// Requirements: 009/FR-025
func TestLimitOfSeries(t *testing.T) {
	r := New()
	told := 0
	c := NewCalls(r, 10*seriesOfCalls, func(limit int) {
		if told++; limit != 10*seriesOfCalls {
			t.Errorf("limit %d", limit)
		}
	})
	p := &Page{Registry: r, Calls: c}
	for range 2 {
		for i := range 50 {
			c.Started(nil, &CallPlace{Node: "n", TrunkIn: fmt.Sprintf("t%02d", i)})
		}
	}
	text := page(t, p, true)
	if n := strings.Count(text, "aztarn_trunk_attempts_total{"); n != 9 { // with the total and the node, and other over the limit
		t.Errorf("%d trunks", n)
	}
	if !strings.Contains(text, `aztarn_trunk_attempts_total{trunk="other",tenant="",direction="in"} 84`) || !strings.Contains(text, `trunk="t00",tenant="",direction="in"} 2`) || !strings.Contains(text, "collector_metrics_folded_total 42\n") || told != 42 {
		t.Errorf("told %d\n%s", told, text)
	}
	// With the definitions of now, what is gone leaves its place.
	c.Keep(func(n string) bool { return n >= "t08" }, func(string) bool { return false })
	c.others.Store(0)
	c.Started(nil, &CallPlace{Node: "n", TrunkIn: "t10"})
	if text = page(t, p, true); strings.Contains(text, "t00") || !strings.Contains(text, `trunk="t10",tenant="",direction="in"} 1`) {
		t.Error("the place of a trunk that was deleted")
	}
}

// Requirements: 009/FR-025
// SC-003: under the limit, and collected in under a second.
func TestManyTrunks(t *testing.T) {
	r := New()
	c := NewCalls(r, 25000, func(int) { t.Error("over the limit") })
	e := none()
	for i := range 200 {
		for _, p := range []CallPlace{{TrunkIn: fmt.Sprintf("in-%d", i), Tenant: fmt.Sprintf("tenant-%d", i%20)}, {TrunkOut: fmt.Sprintf("in-%d", i)}} {
			p.Node = fmt.Sprintf("node-%d", i%50)
			c.Started(nil, &p)
			c.Ended(&p, &e)
		}
	}
	p := &Page{Registry: r, Calls: c}
	began := time.Now()
	text := page(t, p, true)
	if took := time.Since(began); took > time.Second {
		t.Errorf("collected in %v", took)
	}
	n := strings.Count(text, "\n") - strings.Count(text, "# TYPE")
	if n < 16000 || n > 25000 {
		t.Errorf("%d series", n)
	}
	if got := r.Gauge("collector_metrics_series").Value(); got < float64(n-5) || got > float64(n+5) {
		t.Errorf("%v series are said, and there are %d", got, n)
	}
}

func TestCallHotPath(t *testing.T) {
	c := NewCalls(New(), 25000, nil)
	p, e := CallPlace{Node: "n", TrunkIn: "a", TrunkOut: "b", Tenant: "x", TenantOut: "y"}, none()
	c.Started(nil, &p)
	if n := testing.AllocsPerRun(100, func() { c.Started(nil, &p); c.Ended(&p, &e) }); n > 0 {
		t.Errorf("%v allocations for each call", n)
	}
	if !slices.Equal(CallResults[:], []string{"answered", "3xx", "4xx", "5xx", "6xx", "none"}) {
		t.Error("the results are part of the contract")
	}
}
