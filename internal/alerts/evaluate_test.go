// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// The whole life of an alert on one of several trunks.
//
// Requirements: 009/FR-001, 009/FR-002, 009/FR-012, 009/FR-013
func TestLife(t *testing.T) {
	l := newLab(t, oneWayRule())
	bad := 0
	calls := func() {
		l.ends(25-bad, "carrier-a")
		l.ends(bad, "carrier-a", oneWay)
		l.ends(25, "carrier-b")
	}
	l.is("carrier-a", StateCollecting) // a whole window first
	l.during(45*time.Second, calls)
	l.is("carrier-a", StateCollecting)
	if r := l.e.Rules()[0]; !r.From.Equal(noon.Add(time.Minute)) {
		t.Errorf("evaluates from %v", r.From)
	}
	l.during(15*time.Second, calls)
	l.is("carrier-a", StateWithin)

	bad = 1 // 4 %
	l.during(time.Minute, calls)
	l.is("carrier-a", StatePending)
	l.is("carrier-b", StateWithin)
	l.tells("")
	l.during(75*time.Second, calls)
	l.is("carrier-a", StateFiring)
	l.tells("noc started carrier-a/warning 1")
	a := l.e.Alerts()[0]
	if a.Object != (Object{"trunk", "carrier-a", "customer-a"}) || a.Last.Value != 4 || a.Last.Calls != 100 || a.Last.Matching != 4 || *a.Threshold != 3 || a.Window != 60 || a.Direction != "above" || a.Unit != "%" || a.Basis != "ended" || a.Metric != "one_way" {
		t.Errorf("%+v, last %+v", a, a.Last)
	}
	if !a.ConditionSince.Before(a.StartedAt) || a.StartedAt.Sub(a.ConditionSince) != time.Minute {
		t.Errorf("since %v, started %v", a.ConditionSince, a.StartedAt)
	}

	bad = 5 // 20 %
	l.during(3*time.Minute, calls)
	l.tells("noc severity_changed carrier-a/critical 2")
	bad = 1
	l.during(3*time.Minute, calls)
	l.tells("noc severity_changed carrier-a/warning 3")
	l.is("carrier-a", StateFiring)
	bad = 0
	l.during(time.Minute, calls)
	l.tells("")
	l.during(time.Minute, calls)
	l.tells("noc ended carrier-a/warning 4")
	l.is("carrier-a", StateWithin)
	if len(l.e.Alerts()) != 0 {
		t.Error("it still fires")
	}
	l.during(15*time.Second, calls)
	if len(l.kept) != 1 {
		t.Fatalf("history: %+v", l.kept)
	}
	h := l.kept[0]
	if h.ID != a.ID || h.EndReason != EndRecovered || h.HighestSeverity != "critical" || h.Highest.Value != 20 || h.HighestLink == nil || len(h.Deliveries) != 4 || h.Last.Value != 0 {
		t.Errorf("%+v", h)
	}
}

// A type of rule, the calls with which its condition holds, and those with
// which it does not.
type scenario struct {
	name     string
	rule     definitions.AlertRule
	on, off  func(l *lab)
	object   string
	value    float64
	matching int64
}

func scenarios() []scenario {
	metric := func(name string, limit float64) definitions.AlertRule {
		return definitions.AlertRule{Type: definitions.AlertMetric, Parameters: definitions.AlertParameters{Metric: name}, Warning: &limit, MinimumCalls: 10}
	}
	good := func(l *lab) { l.ends(10, "carrier-a") }
	some := func(n int, change func(*writeq.CallRecord)) func(l *lab) {
		return func(l *lab) {
			l.ends(10-n, "carrier-a")
			l.ends(n, "carrier-a", change)
		}
	}
	begin := func(n int) func(l *lab) {
		return func(l *lab) {
			for range n {
				p := &quality.Presence{Node: "edge-a", TrunkIn: "carrier-a", Tenant: "customer-a", Destination: "mobile"}
				l.calls.Moved(nil, p)
				l.calls.Moved(p, nil)
			}
		}
	}
	stay := func(n int, finding bool) func(l *lab) {
		return func(l *lab) {
			had := 0
			l.calls.Present(func(m map[quality.Presence]int) {
				for p, k := range m {
					if p.Finding == finding || !finding {
						had += k
					}
				}
			})
			p := &quality.Presence{Node: "edge-a", TrunkIn: "carrier-a", Finding: finding}
			for ; had < n; had++ {
				l.calls.Moved(nil, p)
			}
			for ; had > n; had-- {
				l.calls.Moved(p, nil)
			}
		}
	}
	p := func(p definitions.AlertParameters) definitions.AlertParameters { return p }
	percentile := metric("srd", 2)
	percentile.Parameters.Percentile = 90
	return []scenario{
		{"asr", metric("asr", 60), some(5, code(503)), good, "carrier-a", 50, 5},
		{"ner", metric("ner", 90), some(2, code(503)), some(2, code(486)), "carrier-a", 80, 2},
		{"ser", metric("ser", 60), some(5, code(404)), good, "carrier-a", 50, 5},
		{"seer", metric("seer", 60), some(5, code(404)), some(5, code(486)), "carrier-a", 50, 5},
		{"ineffective", metric("ineffective", 10), some(2, code(504)), some(2, code(404)), "carrier-a", 20, 2},
		{"one_way", metric("one_way", 10), some(3, oneWay), good, "carrier-a", 30, 3},
		{"no_media", metric("no_media", 10), some(3, func(r *writeq.CallRecord) { r.MediaClass = new(writeq.MediaNone) }), good, "carrier-a", 30, 3},
		{"acd", metric("acd", 20), func(l *lab) {
			l.ends(10, "carrier-a", func(r *writeq.CallRecord) { r.DurationMS = new(int64(10_000)) })
		}, good, "carrier-a", 10, 10},
		{"loss", metric("loss", 1), some(4, func(r *writeq.CallRecord) { r.RTPFwd = &writeq.RTPTotals{Packets: 90, Lost: 10} }), good, "carrier-a", 4, 4},
		{"srd", percentile, some(3, func(r *writeq.CallRecord) { r.SetupMS = new(int64(5000)) }), good, "carrier-a", 5.392, 3},
		{"jitter", metric("jitter", 30), some(3, func(r *writeq.CallRecord) { r.RTPFwd.JitterUS = new(int64(80_000)) }), good, "carrier-a", 80, 3},
		{"mos", metric("mos_p50", 3.5), some(8, func(r *writeq.CallRecord) { r.MOSx100 = new(250) }), good, "carrier-a", 2.5, 8},
		{"codes", definitions.AlertRule{Type: definitions.AlertCodes, Parameters: p(definitions.AlertParameters{Codes: []string{"5xx", "404"}}), Critical: new(7.0)}, some(2, code(404)), good, "carrier-a", 8, 2},
		{"share of codes", definitions.AlertRule{Type: definitions.AlertCodes, Parameters: p(definitions.AlertParameters{Codes: []string{"5xx"}, Share: true}), Warning: new(5.0), MinimumCalls: 5}, some(1, code(503)), good, "carrier-a", 10, 1},
		{"findings", definitions.AlertRule{Type: definitions.AlertFindings, Parameters: p(definitions.AlertParameters{Finding: "media.loss", AtLeast: "warning"}), Warning: new(3.0)}, some(1, found("media.loss", 3)), some(5, found("media.loss", 2)), "carrier-a", 4, 1},
		{"attempts", definitions.AlertRule{Type: definitions.AlertAttempts, Parameters: p(definitions.AlertParameters{Direction: "above"}), Warning: new(30.0)}, begin(10), begin(5), "carrier-a", 40, 10},
		{"attempts below", definitions.AlertRule{Type: definitions.AlertAttempts, Parameters: p(definitions.AlertParameters{Direction: "below"}), Warning: new(30.0), Limits: definitions.AlertLimits{Trunks: []string{"carrier-a"}}}, func(*lab) {}, begin(9), "carrier-a", 0, 0},
		{"attempts by destination", definitions.AlertRule{Type: definitions.AlertAttempts, By: "destination", Parameters: p(definitions.AlertParameters{Direction: "above"}), Warning: new(30.0)}, begin(10), begin(5), "mobile", 40, 10},
		{"concurrency", definitions.AlertRule{Type: definitions.AlertConcurrency, By: "node", Parameters: p(definitions.AlertParameters{Direction: "above"}), Warning: new(8.0)}, stay(9, false), stay(8, false), "edge-a", 9, 9},
		{"media in progress", definitions.AlertRule{Type: definitions.AlertMediaInProgress, Warning: new(2.0)}, stay(3, true), stay(2, true), "carrier-a", 3, 3},
	}
}

// Every type starts after its duration, goes on, and ends after the other
// one, with its value and the calls behind it.
//
// Requirements: 009/FR-002, 009/FR-012, 009/FR-013
func TestTypes(t *testing.T) {
	for _, c := range scenarios() {
		t.Run(c.name, func(t *testing.T) {
			c.rule.For, c.rule.RecoverAfter = new(60), new(120)
			if c.rule.Type != definitions.AlertConcurrency && c.rule.Type != definitions.AlertMediaInProgress {
				c.rule.Window = 60
			}
			l := newLab(t, c.rule)
			l.during(4*time.Minute, func() { c.off(l) })
			l.is(c.object, StateWithin)
			l.tells("")
			l.during(2*time.Minute, func() { c.on(l) })
			_, v := l.state(c.object)
			// The slots of a window and the one that fills.
			each := v.Matching
			if c.name != "concurrency" && c.name != "media in progress" {
				each /= 4
			}
			near := v.Value > c.value*0.97-0.001 && v.Value < c.value*1.03+0.001
			if c.rule.Type == definitions.AlertAttempts || c.rule.Type == definitions.AlertCodes && !c.rule.Parameters.Share || c.rule.Type == definitions.AlertFindings {
				near = v.Value >= c.value && v.Value <= c.value*1.25
			}
			if !near || each != c.matching {
				t.Errorf("value %+v, want %v with %d calls behind it in each quarter of the window", v, c.value, c.matching)
			}
			l.during(30*time.Second, func() { c.on(l) })
			severity := "warning"
			if c.rule.Critical != nil {
				severity = "critical"
			}
			l.tells("noc started " + c.object + "/" + severity + " 1")
			l.during(105*time.Second, func() { c.off(l) })
			l.is(c.object, StateFiring)
			l.during(90*time.Second, func() { c.off(l) })
			l.tells("noc ended " + c.object + "/" + severity + " 2")
		})
	}
}

// Requirements: 009/FR-002
func TestEqualToThreshold(t *testing.T) {
	r := oneWayRule()
	r.Warning, r.Critical = new(4.0), nil
	l := newLab(t, r)
	l.during(10*time.Minute, func() {
		l.ends(24, "carrier-a")
		l.ends(1, "carrier-a", oneWay)
	})
	if s, v := l.state("carrier-a"); s != StateWithin || v.Value != 4 {
		t.Errorf("%s with %+v", s, v)
	}
	below := definitions.AlertRule{Type: definitions.AlertMetric, Parameters: definitions.AlertParameters{Metric: "asr"}, Warning: new(50.0), Window: 60, For: new(0), MinimumCalls: 1}
	l = newLab(t, below)
	l.during(5*time.Minute, func() {
		l.ends(5, "carrier-a")
		l.ends(5, "carrier-a", code(486))
	})
	l.is("carrier-a", StateWithin)
}

// Few calls say nothing: neither that the value is within the threshold nor
// that an alert recovered. After a time the alert ends without data.
//
// Requirements: 009/FR-012, 009/FR-015
func TestFewCalls(t *testing.T) {
	l := newLab(t, oneWayRule())
	l.during(3*time.Minute, func() { l.ends(1, "carrier-a", oneWay) })
	l.is("carrier-a", StateFewCalls)
	l.during(4*time.Minute, func() { l.ends(5, "carrier-a", oneWay) })
	l.tells("noc started carrier-a/critical 1")
	l.during(30*time.Minute, nil)
	l.tells("")
	if a := l.e.Alerts(); len(a) != 1 || !a[0].NotEvaluated || a[0].Last.Value != 100 {
		t.Fatalf("%+v", a)
	}
	l.during(2*time.Minute, nil)
	l.tells("noc ended carrier-a/critical 2")
	l.during(15*time.Second, nil)
	if l.kept[0].EndReason != EndWithoutData {
		t.Error(l.kept[0].EndReason)
	}

	// The duration begins again after few calls.
	r := oneWayRule()
	r.For = new(180)
	l = newLab(t, r)
	for range 4 {
		l.during(135*time.Second, func() { l.ends(5, "carrier-a", oneWay) })
		l.during(75*time.Second, nil)
	}
	l.tells("")
}

// Requirements: 009/FR-012, 009/FR-013, 009/FR-016
func TestChangedAndRemoved(t *testing.T) {
	fire := func(r definitions.AlertRule) *lab {
		l := newLab(t, r)
		l.during(4*time.Minute, func() { l.ends(5, "carrier-a", oneWay) })
		l.tells("noc started carrier-a/critical 1")
		return l
	}
	on := func(l *lab) func() { return func() { l.ends(5, "carrier-a", oneWay) } }

	// The name, the note and the destinations change nothing that is measured.
	r := oneWayRule()
	l := fire(r)
	id := l.e.Alerts()[0].ID
	r.Name, r.Note, r.Destinations = "Another name", "call the carrier", []string{"noc", "chat"}
	l.rules(r)
	l.during(30*time.Second, on(l))
	l.tells("chat started carrier-a/critical 1")
	if a := l.e.Alerts()[0]; a.ID != id || a.RuleName != "Another name" || a.Note != "call the carrier" {
		t.Errorf("%+v", a)
	}
	// One that is not of the rule any more hears only the end.
	r.Destinations = []string{"noc"}
	l.rules(r)
	l.during(30*time.Second, on(l))
	l.tells("")
	r.Critical = new(20.0)
	l.rules(r)
	l.during(15*time.Second, on(l))
	l.tells("noc ended carrier-a/critical 2, chat ended carrier-a/critical 2")
	if l.is("carrier-a", StatePending); len(l.e.Alerts()) != 0 { // the window is still good
		t.Error("two alerts")
	}
	l.during(75*time.Second, on(l))
	l.tells("noc started carrier-a/critical 1")
	if l.kept[0].EndReason != EndRuleChanged || l.e.Alerts()[0].ID == id {
		t.Errorf("%+v", l.kept[0])
	}

	// Disabled.
	l.rules()
	l.during(15*time.Second, on(l))
	l.tells("noc ended carrier-a/critical 2")

	// The trunk is gone: by its name in the rule, and without it.
	for _, named := range []bool{false, true} {
		r := oneWayRule()
		if named {
			r.Limits.Trunks = []string{"carrier-a"}
		}
		l := fire(r)
		d := *l.set.Document()
		d.Trunks = d.Trunks[1:]
		d.Tenants = nil
		l.set = definitions.Compile(&d)
		l.during(15*time.Second, nil)
		l.tells("noc ended carrier-a/critical 2")
		l.during(15*time.Second, nil)
		if l.kept[0].EndReason != EndObjectRemoved {
			t.Error(l.kept[0].EndReason)
		}
		if s := l.e.Rules()[0]; named && (s.State != StateNotEvaluated || s.Reason != ReasonMissingObject || strings.Join(s.Gone, "") != "carrier-a") {
			t.Errorf("%+v", s)
		}
	}

	// A revoked node.
	r = oneWayRule()
	r.By = "node"
	l = newLab(t, r)
	l.facts = &Facts{Nodes: []NodeFact{{ID: "edge-a"}}}
	l.during(4*time.Minute, on(l))
	l.tells("noc started edge-a/critical 1")
	l.facts = &Facts{Nodes: []NodeFact{{ID: "edge-a", Revoked: true}}}
	l.during(4*time.Minute, on(l))
	l.tells("noc ended edge-a/critical 2")
}

// A jump of the clock of the server neither shortens nor makes longer any
// duration.
//
// Requirements: 009/FR-012
func TestClockJumps(t *testing.T) {
	for _, jump := range []time.Duration{6 * time.Hour, -6 * time.Hour} {
		l := newLab(t)
		elapsed, wall := time.Duration(0), time.Duration(0)
		l.o.Elapsed = func() time.Duration { return elapsed }
		l.o.Clock = &skewed{l, &wall}
		l.rules(oneWayRule())
		l.start()
		step := func(d time.Duration) {
			for range int(d / (15 * time.Second)) {
				l.ends(5, "carrier-a", oneWay, func(r *writeq.CallRecord) {
					r.FirstAt, r.LastAt = r.FirstAt.Add(wall), r.LastAt.Add(wall)
				})
				l.clk.Advance(15 * time.Second)
				elapsed += 15 * time.Second
				l.look()
			}
		}
		step(90 * time.Second)
		l.is("carrier-a", StatePending)
		wall = jump
		step(15 * time.Second)
		l.tells("")
		step(15 * time.Second)
		l.tells("noc started carrier-a/critical 1")
	}
}

// Limits of each kind, with the two sides of a call.
//
// Requirements: 009/FR-003
func TestObjects(t *testing.T) {
	p := quality.Presence{Node: "edge-a", TrunkIn: "a", TrunkOut: "b", Tenant: "x", TenantOut: "y", Destination: "mobile"}
	alone := quality.Presence{Node: "edge-a"}
	same := quality.Presence{Node: "edge-a", TrunkIn: "a", TrunkOut: "a", Tenant: "x"}
	out := quality.Presence{Node: "edge-a", TrunkOut: "b"}
	for _, c := range []struct {
		by     string
		limits definitions.AlertLimits
		p      quality.Presence
		want   string
	}{
		{"trunk", definitions.AlertLimits{}, p, "a b"},
		{"trunk", definitions.AlertLimits{}, alone, "none"},
		{"trunk", definitions.AlertLimits{}, same, "a"},
		{"trunk", definitions.AlertLimits{}, out, "b"},
		{"trunk", definitions.AlertLimits{Trunks: []string{"b", "c"}}, p, "b"},
		{"trunk", definitions.AlertLimits{Trunks: []string{"b"}}, alone, ""},
		{"trunk", definitions.AlertLimits{Tenants: []string{"x"}}, p, "a"}, // the other one is of another tenant
		{"trunk", definitions.AlertLimits{Tenants: []string{"y"}, Trunks: []string{"a"}}, p, ""},
		{"trunk", definitions.AlertLimits{Nodes: []string{"edge-b"}}, p, ""},
		{"tenant", definitions.AlertLimits{}, p, "x y"},
		{"tenant", definitions.AlertLimits{}, same, "x"},
		{"tenant", definitions.AlertLimits{}, alone, ""},
		{"tenant", definitions.AlertLimits{Trunks: []string{"b"}}, p, "y"},
		{"node", definitions.AlertLimits{}, p, "edge-a"},
		{"node", definitions.AlertLimits{Trunks: []string{"b"}}, p, "edge-a"},
		{"node", definitions.AlertLimits{Trunks: []string{"c"}}, p, ""},
		{"destination", definitions.AlertLimits{Tenants: []string{"y"}}, p, "mobile"},
		{"destination", definitions.AlertLimits{}, alone, "none"},
		{"destination", definitions.AlertLimits{Destinations: []string{"mobile"}}, alone, ""},
		{"all", definitions.AlertLimits{Destinations: []string{"mobile"}}, p, "."},
		{"all", definitions.AlertLimits{Tenants: []string{"z"}}, p, ""},
	} {
		s := newSeries(&definitions.AlertRule{Type: definitions.AlertMetric, By: c.by, Limits: c.limits, Parameters: definitions.AlertParameters{Metric: "asr"}, Warning: new(1.0)}, 15*time.Second)
		got := strings.Join(s.objects(&c.p, nil), " ")
		if c.by == "all" && len(s.objects(&c.p, nil)) == 1 {
			got = "."
		}
		if got != c.want {
			t.Errorf("by %s with %+v: %q, want %q", c.by, c.limits, got, c.want)
		}
	}
}

// Beyond the limit, one alert says how many there are.
//
// Requirements: 009/FR-021
func TestLimitOfAlerts(t *testing.T) {
	r := oneWayRule()
	l := newLab(t)
	l.o.Settings.MaxPerRule = 2
	l.rules(r)
	l.start()
	list := []string{"carrier-a", "carrier-b", "carrier-c"}
	calls := func() {
		for _, n := range list {
			l.ends(5, n, oneWay)
		}
		for _, n := range []string{"carrier-a", "carrier-b", "carrier-c"} {
			l.ends(3, n)
		}
	}
	l.during(135*time.Second, calls)
	l.tells("noc started carrier-a/critical 1, noc started carrier-b/critical 1, noc started more/critical 1")
	if s := l.e.Rules()[0]; s.Active != 2 || s.Over != 1 {
		t.Errorf("%+v", s)
	}
	for _, a := range l.e.Alerts() {
		if a.More() && (a.Last.Value != 1 || a.Object.Kind != KindSystem) {
			t.Errorf("%+v", a)
		}
	}
	if len(l.events) != 1 || l.events[0].Subject != "rule 0" {
		t.Errorf("events: %+v", l.events)
	}
	list = []string{"carrier-c"}
	l.during(135*time.Second, calls)
	if got := l.told(); !strings.Contains(got, "ended carrier-a") || !strings.Contains(got, "ended more") || !strings.Contains(got, "started carrier-c") {
		t.Error(got)
	}
}

// A rule that does not fit in the memory says it, and takes none.
//
// Requirements: 009/FR-027
func TestMemory(t *testing.T) {
	l := newLab(t)
	l.o.Settings.MaxBytes = 1500
	l.rules(oneWayRule())
	l.start()
	l.during(2*time.Minute, func() {
		for _, n := range []string{"carrier-a", "carrier-b", "carrier-c"} {
			l.ends(5, n)
		}
	})
	if s := l.e.Rules()[0]; s.State != StateNotEvaluated || s.Reason != ReasonMemory {
		t.Fatalf("%+v", s)
	}
	if len(l.events) != 1 {
		t.Errorf("events: %+v", l.events)
	}
	if left := l.e.feed.budget.left; left != 1500 {
		t.Errorf("%d bytes are left", left)
	}
	l.o.Settings.MaxBytes = 1 << 20
	l.e.Configure(l.o.Settings)
	l.during(90*time.Second, func() { l.ends(5, "carrier-a") })
	l.is("carrier-a", StateWithin)
	l.rules()
	l.look()
	if left := l.e.feed.budget.left; left != 1<<20 {
		t.Errorf("%d bytes are left without rules", left)
	}
}

// Without enabled rules nothing listens to the calls.
//
// Requirements: 009/FR-001a, 009/FR-027
func TestNothingWithoutRules(t *testing.T) {
	l := newLab(t)
	if l.e.cancel != nil {
		t.Error("it listens")
	}
	l.rules(oneWayRule())
	l.look()
	if l.e.cancel == nil {
		t.Error("it does not listen")
	}
	l.rules(definitions.AlertRule{Type: definitions.AlertDiskSpace})
	l.look()
	if l.e.cancel != nil {
		t.Error("it listens for a rule about the disk")
	}
}

// Requirements: 009/FR-031
func TestReminders(t *testing.T) {
	r := oneWayRule()
	r.Reminder = 900
	l := newLab(t, r)
	on := func() { l.ends(5, "carrier-a", oneWay) }
	l.during(3*time.Minute, on)
	l.tells("noc started carrier-a/critical 1")
	l.during(14*time.Minute, on)
	l.tells("noc reminder carrier-a/critical 1")
	l.during(15*time.Minute, on)
	l.tells("noc reminder carrier-a/critical 1")
	// The interval goes on through a restart, and nobody is reminded of what
	// is silenced or has ended.
	l.during(10*time.Minute, on)
	l.start()
	l.during(4*time.Minute, on)
	l.tells("")
	l.during(time.Minute, on)
	l.tells("noc reminder carrier-a/critical 1")
	s := l.silence(Silence{Trunks: []string{"carrier-a"}, EndsAt: l.clk.Now().Add(20 * time.Minute)})
	l.during(19*time.Minute, on)
	l.tells("")
	if _, err := l.e.EndSilence(s.ID, s.CreatedBy, func(*Silence) error { return nil }, recorded); err != nil {
		t.Fatal(err)
	}
	l.during(time.Minute, on)
	l.tells("noc reminder carrier-a/critical 1")
	l.during(30*time.Minute, func() { l.ends(5, "carrier-a") })
	l.tells("noc ended carrier-a/critical 2")
}

// Requirements: 009/FR-002
func TestChangeBefore(t *testing.T) {
	r := definitions.AlertRule{
		Type: definitions.AlertChangeBefore, Parameters: definitions.AlertParameters{Metric: "asr", Direction: "below"}, Warning: new(-30.0), Window: 60, For: new(30), RecoverAfter: new(60), MinimumCalls: 10,
	}
	l := newLab(t, r)
	l.during(105*time.Second, func() { l.ends(10, "carrier-a") })
	l.is("carrier-a", StateCollecting) // two windows
	l.during(105*time.Second, func() { l.ends(10, "carrier-a") })
	l.is("carrier-a", StateWithin)
	l.during(75*time.Second, func() {
		l.ends(5, "carrier-a")
		l.ends(5, "carrier-a", code(503))
	})
	s, v := l.state("carrier-a")
	if s != StateFiring || v.Value > -40 || v.Value < -51 || *v.Usual < 80 || *v.Measured > 60 {
		t.Errorf("%s with %+v", s, v)
	}
	l.tells("noc started carrier-a/warning 1")

	// Attempts that fall to none are a change too.
	r.Parameters.Metric = definitions.AlertAttempts
	l = newLab(t, r)
	begin := func() {
		for range 10 {
			p := &quality.Presence{Node: "edge-a", TrunkIn: "carrier-a"}
			l.calls.Moved(nil, p)
			l.calls.Moved(p, nil)
		}
	}
	l.during(4*time.Minute, begin)
	l.is("carrier-a", StateWithin)
	l.during(75*time.Second, nil)
	l.tells("noc started carrier-a/warning 1")
}

// An attempt counts once, for each trunk and group when the call gets them,
// and not when its beginning was not observed.
//
// Requirements: 009/FR-001
func TestAttemptsOnce(t *testing.T) {
	l := newLab(t, definitions.AlertRule{Type: definitions.AlertAttempts, Parameters: definitions.AlertParameters{Direction: "above"}, Warning: new(100.0), Window: 60},
		definitions.AlertRule{Type: definitions.AlertAttempts, By: "all", Parameters: definitions.AlertParameters{Direction: "above"}, Warning: new(100.0), Window: 60})
	l.during(time.Minute, nil)
	one, two := &quality.Presence{Node: "edge-a", TrunkIn: "carrier-a"}, &quality.Presence{Node: "edge-a", TrunkIn: "carrier-a", TrunkOut: "carrier-b"}
	l.calls.Moved(nil, one)
	l.calls.Moved(one, two)
	l.calls.Moved(two, one)
	l.calls.Moved(one, two)
	l.calls.Moved(nil, &quality.Presence{Node: "edge-a", TrunkIn: "carrier-c", Partial: true})
	l.look()
	got := map[string]float64{}
	for i, r := range l.e.Rules() {
		for _, o := range r.Objects {
			got[string(rune('0'+i))+o.Object.Name] = o.Value.Value
		}
	}
	if got["0carrier-a"] != 1 || got["0carrier-b"] < 1 || got["0carrier-c"] != 0 || got["1"] != 1 {
		t.Errorf("%v", got)
	}
}
