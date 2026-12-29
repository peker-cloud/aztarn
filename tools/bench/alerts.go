// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"os"
	"runtime"
	runtimemetrics "runtime/metrics"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// alerts measures what the rules (spec 009 SC-002) and the metrics of calls
// (SC-010) add to the statistics: the same calls, at the rate of the sustained
// load and in simulated time, go to the statistics alone, with an engine
// without rules, with one that has 100, and with the metrics. The profile also
// runs collector-sustain with those rules, for what is dropped.
func init() {
	RegisterSystem(SystemBench{Name: "alerts", Named: true, Budgets: []string{"alerts.evaluation_p95", "alerts.cpu", "alerts.idle_cpu", "alerts.metrics_cpu", "alerts.metrics_memory"}, Run: runAlerts})
}

const (
	alertNodes  = 50
	alertWarm   = 15 * time.Minute // the window of the rules
	alertTime   = 15 * time.Minute // measured, of simulated time
	alertRounds = 3
	collectEach = 15 * time.Second // of a tool that reads /metrics
)

// benchRules are rules of ten kinds, each one for every trunk. Some of their
// thresholds are reached.
func benchRules(n int) []definitions.AlertRule {
	kinds := []definitions.AlertRule{
		{Type: "metric", Parameters: definitions.AlertParameters{Metric: "asr"}},
		{Type: "metric", Parameters: definitions.AlertParameters{Metric: "ner"}},
		{Type: "metric", Parameters: definitions.AlertParameters{Metric: "srd", Percentile: 95}},
		{Type: "metric", Parameters: definitions.AlertParameters{Metric: "loss"}},
		{Type: "metric", Parameters: definitions.AlertParameters{Metric: "one_way"}},
		{Type: "attempts", Parameters: definitions.AlertParameters{Direction: "above"}},
		{Type: "concurrency", Parameters: definitions.AlertParameters{Direction: "above"}},
		{Type: "codes", Parameters: definitions.AlertParameters{Codes: []string{"5xx"}, Share: true}},
		{Type: "findings"},
		{Type: "codes", Parameters: definitions.AlertParameters{Codes: []string{"486", "487"}}, Limits: definitions.AlertLimits{Query: "to:5550*"}},
	}
	limits := []float64{40, 40, 11, 1.5, 5, 250, 45, 25, 12, 60}
	out := make([]definitions.AlertRule, n)
	for i := range out {
		r := kinds[i%len(kinds)]
		r.ID, r.Name, r.Enabled, r.By, r.Window = fmt.Sprintf("%016x", i+1), fmt.Sprintf("rule %d", i+1), true, "trunk", 900
		if r.Type == "concurrency" {
			r.Window = 0
		} else {
			r.MinimumCalls = 20
		}
		if r.Type == "attempts" || r.Type == "findings" || r.Type == "codes" && !r.Parameters.Share {
			r.MinimumCalls = 0
		}
		r.Warning = new(limits[i%len(kinds)] + float64(i/len(kinds)))
		out[i] = r
	}
	return out
}

// alertLoad is a collector of statistics that gets calls.
type alertLoad struct {
	clk    *clock.Fake
	c      *quality.Collector
	random *mrand.Rand
	rates  Rates
	ends   []alertEnd // by time: every call lasts the same
	n      int
	flush  time.Time
}

type alertEnd struct {
	at time.Time
	p  *quality.Presence
	r  *writeq.CallRecord
}

func newAlertLoad(rates Rates) *alertLoad {
	l := &alertLoad{clk: clock.NewFake(time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)), random: mrand.New(mrand.NewPCG(1, 2)), rates: rates}
	l.flush = l.clk.Now().Add(quality.FlushEvery)
	l.c = quality.NewCollector(quality.Options{Limit: config.Defaults().Limits.QualityKeys, Clock: l.clk, Metrics: metrics.New(), Push: func(writeq.Record) {}})
	return l
}

// next starts a call and ends those that last until then.
func (l *alertLoad) next() {
	l.clk.Advance(time.Second / time.Duration(l.rates.CollectorNewCPS))
	at := l.clk.Now()
	if !l.flush.After(at) {
		l.c.Flush(at)
		l.flush = l.flush.Add(quality.FlushEvery)
	}
	for len(l.ends) > 0 && !l.ends[0].at.After(at) {
		l.c.Moved(l.ends[0].p, nil)
		l.c.Call(l.ends[0].r)
		l.ends = l.ends[1:]
	}
	l.n++
	lasts := time.Duration(l.rates.CollectorConcurrentCalls) * time.Second / time.Duration(l.rates.CollectorNewCPS)
	trunk, node := l.random.IntN(l.rates.Trunks), fmt.Sprintf("edge-%02d", l.random.IntN(alertNodes))
	r := &writeq.CallRecord{
		UUID: writeq.UUID{byte(l.n), byte(l.n >> 8), byte(l.n >> 16), 1}, FirstAt: at, LastAt: at.Add(lasts), Nodes: []string{node}, CountNode: &node, Trunk: new(fmt.Sprintf("trunk-%02d", trunk)),
		Tenant: new(synth.TenantOf(trunk, l.rates.Tenants)), Caller: new("5550001"), Callee: new(fmt.Sprintf("5550%03d", l.random.IntN(1000))), SetupMS: new(int64(300 + l.random.ExpFloat64()*2500)), FindingRules: []string{},
	}
	status := []int{200, 200, 200, 200, 200, 200, 486, 487, 503, 404}[l.random.IntN(10)]
	if r.FinalStatus = &status; status == 200 {
		r.AnswerAt, r.DurationMS = new(at.Add(3*time.Second)), new((lasts - 3*time.Second).Milliseconds())
		media := func() *writeq.RTPTotals {
			return &writeq.RTPTotals{Packets: 4850, Lost: uint64(l.random.ExpFloat64() * 50), JitterUS: new(int64(l.random.ExpFloat64() * 8000))}
		}
		r.RTPFwd, r.RTPRev, r.MediaClass, r.MOSx100 = media(), media(), new(writeq.MediaBoth), new(350+l.random.IntN(90))
	}
	if l.random.IntN(20) == 0 {
		id := definitions.Rules[l.random.IntN(len(definitions.Rules))].ID
		r.FindingRules, r.FindingSeverity, r.Findings = []string{id}, new(writeq.SeverityWarning), []writeq.Finding{{Rule: id, Severity: writeq.SeverityWarning}}
	}
	p := &quality.Presence{Node: node, TrunkIn: *r.Trunk, Tenant: *r.Tenant, Finding: len(r.Findings) > 0}
	l.c.Moved(nil, p)
	l.ends = append(l.ends, alertEnd{r.LastAt, p, r})
}

// run goes on for a time, and calls each at every interval of it.
func (l *alertLoad) run(d, interval time.Duration, each func()) {
	per := int(interval.Seconds() * float64(l.rates.CollectorNewCPS))
	for i := range int(d.Seconds()) * l.rates.CollectorNewCPS {
		l.next()
		if (i+1)%per == 0 && each != nil {
			each()
		}
	}
}

// spent is the processor time of this process, its garbage included, and the
// memory in use. Both are exact only after a collection.
func spent() (cpu float64, heap uint64) {
	runtime.GC()
	s := []runtimemetrics.Sample{{Name: "/cpu/classes/user:cpu-seconds"}, {Name: "/cpu/classes/gc/total:cpu-seconds"}}
	runtimemetrics.Read(s)
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return s[0].Value.Float64() + s[1].Value.Float64(), m.HeapAlloc
}

// alertRun is one of the ways in which the calls are counted.
type alertRun struct {
	cpu   float64 // percent of one core
	heap  float64 // MiB
	took  []float64
	fired int
}

func oneAlertRun(rates Rates, rules int, engine, count bool) (out alertRun, err error) {
	l := newAlertLoad(rates)
	doc := &definitions.Document{Format: definitions.Format, Trunks: make([]definitions.Trunk, rates.Trunks)}
	for i := range doc.Trunks {
		doc.Trunks[i] = definitions.Trunk{Name: fmt.Sprintf("trunk-%02d", i), Matches: []definitions.Match{{Network: fmt.Sprintf("198.51.100.%d/32", i+1)}}}
	}
	doc.Tenants, doc.Alerts.Rules = benchTenants(doc.Trunks, rates.Tenants), benchRules(rules)
	if err := definitions.Validate(doc); err != nil {
		return out, err
	}
	set := definitions.Compile(doc)

	var e *alerts.Engine
	var each func()
	defaults := config.Defaults()
	interval := defaults.Alerts.Interval.D()
	switch {
	case engine:
		dir, err := os.MkdirTemp("", "aztarn-bench-alerts-")
		if err != nil {
			return out, err
		}
		defer os.RemoveAll(dir)
		e = alerts.New(alerts.Options{
			Dir: dir, Clock: l.clk, Write: state.WriteAtomic, Calls: l.c, Values: storage.QueryValues, Definitions: func() *definitions.Set { return set }, Facts: func() *alerts.Facts { return nil },
			Notify: nobody{}, Keep: func([]alerts.Alert) error { return nil }, Settings: alerts.Settings{Interval: interval, MaxBytes: int64(defaults.Alerts.MaxBytes), MaxPerRule: defaults.Alerts.MaxPerRule},
		})
		e.Evaluate()
		each = func() {
			at := time.Now()
			e.Evaluate()
			out.took = append(out.took, time.Since(at).Seconds()*1000)
		}
	case count:
		interval = collectEach
		calls := metrics.NewCalls(metrics.New(), defaults.Observe.MaxSeries, nil)
		l.c.Subscribe(&benchMetrics{calls}, nil)
		page := &metrics.Page{Registry: metrics.New(), Calls: calls, Tenant: func(trunk string) string { t, _ := set.TenantsOf(trunk, "", ""); return t }}
		each = func() { err = errors.Join(err, page.Write(io.Discard, true)) }
	}
	l.run(alertWarm, interval, each)
	out.took = nil
	began, _ := spent()
	l.run(alertTime, interval, each)
	end, heap := spent()
	out.cpu, out.heap = 100*(end-began)/alertTime.Seconds(), float64(heap)/(1<<20)
	if e != nil {
		out.fired = len(e.Alerts())
		for _, r := range e.Rules() {
			if r.State == alerts.StateNotEvaluated {
				err = errors.Join(err, fmt.Errorf("%s is %s: %s", r.Rule, r.State, r.Reason))
			}
		}
	}
	runtime.KeepAlive(l)
	runtime.KeepAlive(each)
	return out, err
}

// nobody is told of the alerts.
type nobody struct{}

func (nobody) Has(string) bool                       { return true }
func (nobody) Notify(string, string, *alerts.Notice) {}
func (nobody) Drop(string, string) bool              { return false }

// benchMetrics counts a call as the collector does.
type benchMetrics struct{ to *metrics.Calls }

func (b *benchMetrics) Moved(before, after *quality.Presence) {
	if before == nil && after != nil {
		b.to.Started(nil, &metrics.CallPlace{Node: after.Node, TrunkIn: after.TrunkIn, Tenant: after.Tenant})
	}
}

func (b *benchMetrics) Ended(r *writeq.CallRecord, v *quality.Values) {
	n := &v.Counts
	b.to.Ended(&metrics.CallPlace{Node: *r.CountNode, TrunkIn: *r.Trunk, Tenant: *r.Tenant}, &metrics.CallEnd{
		Attempt: n[quality.Attempts] > 0, Effective: n[quality.Effective] > 0, MediaKnown: n[quality.MediaKnown] > 0, SRD: 1, Duration: 97,
		PacketsExpected: uint64(n[quality.PacketsExpected]), PacketsLost: uint64(n[quality.PacketsLost]), Jitter: quality.Jitter(r).Seconds(), MOS: 4,
	})
}

func runAlerts(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	rates := env.Profile.Rates
	var cpu, idle, counting, memory, took []float64
	var fired int
	for range alertRounds {
		var runs [4]alertRun
		for i, x := range []struct {
			rules         int
			engine, count bool
		}{{}, {engine: true}, {rules: rates.AlertRules, engine: true}, {count: true}} {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			var err error
			if runs[i], err = oneAlertRun(rates, x.rules, x.engine, x.count); err != nil {
				return nil, err
			}
		}
		base := runs[0]
		idle, cpu, counting = append(idle, runs[1].cpu-base.cpu), append(cpu, runs[2].cpu-base.cpu), append(counting, runs[3].cpu-base.cpu)
		memory = append(memory, runs[3].heap-base.heap)
		took, fired = append(took, runs[2].took...), runs[2].fired
		fmt.Fprintf(os.Stderr, "bench: alerts: the statistics alone take %.2f %% of one core; an engine without rules adds %.2f %% and %.1f MiB, one with %d rules %.2f %% and %.1f MiB, the metrics %.2f %% and %.1f MiB\n",
			base.cpu, runs[1].cpu-base.cpu, runs[1].heap-base.heap, rates.AlertRules, runs[2].cpu-base.cpu, runs[2].heap-base.heap, runs[3].cpu-base.cpu, runs[3].heap-base.heap)
	}
	if fired == 0 {
		return nil, errors.New("no rule fired")
	}
	fmt.Fprintf(os.Stderr, "bench: alerts: %d rules over %d trunks, %d evaluations: p50 %.1f ms, p95 %.1f ms, p99 %.1f ms; %d alerts at the end\n", rates.AlertRules, rates.Trunks, len(took), percentile(took, 50), percentile(took, 95), percentile(took, 99), fired)
	return []Measurement{
		{BudgetID: "alerts.evaluation_p95", Values: took},
		{BudgetID: "alerts.cpu", Values: cpu, Reduce: "mean"},
		{BudgetID: "alerts.idle_cpu", Values: idle, Reduce: "mean"},
		{BudgetID: "alerts.metrics_cpu", Values: counting, Reduce: "mean"},
		{BudgetID: "alerts.metrics_memory", Values: memory, Reduce: "mean"},
	}, nil
}
