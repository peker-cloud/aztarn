// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// noon is a Tuesday.
var noon = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

// lab runs an engine with a simulated clock and real statistics.
type lab struct {
	t       *testing.T
	clk     *clock.Fake
	calls   *quality.Collector
	doc     definitions.Document
	set     *definitions.Set
	facts   *Facts
	past    Past
	o       Options
	e       *Engine
	has     []string // destinations
	sent    []string // what they were told, one line each
	last    map[string]*Notice
	kept    []Alert
	events  []observe.Event
	auto    bool // each notice is delivered at once
	uuid    byte
	answers []Delivery
	trying  bool // the destinations are sending what they got
}

func newLab(t *testing.T, rules ...definitions.AlertRule) *lab {
	l := &lab{t: t, clk: clock.NewFake(noon), has: []string{"noc", "chat"}, auto: true, last: map[string]*Notice{}}
	l.calls = quality.NewCollector(quality.Options{Push: func(writeq.Record) {}, Clock: l.clk})
	l.doc.Format = definitions.Format
	for _, n := range []string{"carrier-a", "carrier-b", "carrier-c"} {
		l.doc.Trunks = append(l.doc.Trunks, definitions.Trunk{Name: n, Matches: []definitions.Match{{Network: "192.0.2.0/24"}}})
	}
	l.doc.Tenants = []definitions.Tenant{{Name: "customer-a", Trunks: []string{"carrier-a"}}}
	l.doc.Destinations = []definitions.Destination{{Name: "mobile", Prefixes: []string{"15"}}}
	l.rules(rules...)
	l.o = Options{
		Dir: t.TempDir(), Clock: l.clk, Write: state.WriteAtomic, Calls: l.calls, Values: storage.QueryValues, Definitions: func() *definitions.Set { return l.set },
		Facts: func() *Facts { return l.facts }, Notify: l, Keep: func(a []Alert) error { l.kept = append(l.kept, a...); return nil },
		Event: func(e observe.Event) { l.events = append(l.events, e) }, Settings: Settings{Interval: 15 * time.Second, MaxBytes: 64 << 20, MaxPerRule: 100},
	}
	l.start()
	return l
}

func (l *lab) start() {
	l.o.Past = l.past
	l.e = New(l.o)
	l.look()
}

// look evaluates, and then the destinations answer.
func (l *lab) look() {
	l.e.Evaluate()
	for len(l.answers) > 0 {
		list := l.answers
		l.answers = nil
		l.e.Result(list)
	}
}

// Drop implements Notifier.
func (l *lab) Drop(to, alert string) bool {
	delete(l.last, to+alert)
	return l.trying
}

// rules changes them. IDs come from the names.
func (l *lab) rules(rules ...definitions.AlertRule) {
	l.t.Helper()
	d := l.doc
	d.Alerts.Rules = slices.Clone(rules)
	for i := range d.Alerts.Rules {
		r := &d.Alerts.Rules[i]
		r.Enabled = true
		if r.Name == "" {
			r.Name = fmt.Sprintf("rule %d", i)
		}
		if r.ID == "" {
			r.ID = fmt.Sprintf("%016x", i+1)
		}
		if r.Destinations == nil {
			r.Destinations = []string{"noc"}
		}
	}
	if err := definitions.Validate(&d); err != nil {
		l.t.Fatal(err)
	}
	l.set = definitions.Compile(&d)
}

func (l *lab) Has(d string) bool { return slices.Contains(l.has, d) }

func (l *lab) Notify(to, alert string, n *Notice) {
	if n == nil {
		delete(l.last, to+alert)
		return
	}
	l.last[to+alert] = n
	l.sent = append(l.sent, fmt.Sprintf("%s %s %s/%s %d", to, n.Event, n.Alert.Object.Name, n.Alert.Severity, n.Change))
	if l.auto {
		l.answers = append(l.answers, Delivery{Alert: alert, Severity: n.Alert.Severity, Destination: to, Change: n.Change, Event: n.Event, At: l.clk.Now(), Result: Delivered, Attempts: 1})
	}
}

// told returns what was sent since the last time.
func (l *lab) told() string {
	out := strings.Join(l.sent, ", ")
	l.sent = nil
	return out
}

func (l *lab) tells(want string) {
	l.t.Helper()
	if got := l.told(); got != want {
		l.t.Fatalf("at %s: told %q, want %q", l.clk.Now().Format("15:04:05"), got, want)
	}
}

// during goes on for a time; every 15 seconds fn makes calls and the rules
// are evaluated.
func (l *lab) during(d time.Duration, fn func()) {
	for range int(d / (15 * time.Second)) {
		if fn != nil {
			fn()
		}
		l.clk.Advance(15 * time.Second)
		l.look()
	}
}

// record is a call that ended now, answered after one second.
func (l *lab) record(trunk string, change ...func(*writeq.CallRecord)) *writeq.CallRecord {
	l.uuid++
	at := l.clk.Now()
	r := &writeq.CallRecord{
		UUID: writeq.UUID{l.uuid}, CallID: "call", CloseReason: "bye", FirstAt: at.Add(-31 * time.Second), LastAt: at, Nodes: []string{"edge-a"}, CountNode: new("edge-a"),
		AnswerAt: new(at.Add(-30 * time.Second)), SetupMS: new(int64(1000)), DurationMS: new(int64(30_000)), FinalStatus: new(200), MediaClass: new(writeq.MediaBoth),
		RTPFwd: &writeq.RTPTotals{Packets: 100, JitterUS: new(int64(2000))}, MOSx100: new(430), AnalysisRef: new("standard@1"), FindingRules: []string{},
	}
	if trunk != "" {
		r.Trunk = &trunk
	}
	for _, f := range change {
		f(r)
	}
	return r
}

// ends ends n calls.
func (l *lab) ends(n int, trunk string, change ...func(*writeq.CallRecord)) {
	for range n {
		l.calls.Call(l.record(trunk, change...))
	}
}

func oneWay(r *writeq.CallRecord) { r.MediaClass = new(writeq.MediaOneWay) }

func code(n int) func(*writeq.CallRecord) {
	return func(r *writeq.CallRecord) {
		r.AnswerAt, r.DurationMS, r.MediaClass, r.FinalStatus, r.CloseReason, r.MOSx100, r.RTPFwd = nil, nil, nil, &n, "failure_response", nil, nil
	}
}

func found(rule string, severity writeq.Severity) func(*writeq.CallRecord) {
	return func(r *writeq.CallRecord) {
		r.FindingRules, r.FindingSeverity = []string{rule}, &severity
		r.Findings = []writeq.Finding{{Rule: rule, Severity: severity}}
	}
}

// state returns that of the only object of the first rule, or of the rule.
func (l *lab) state(object string) (string, *Value) {
	r := l.e.Rules()[0]
	for _, o := range r.Objects {
		if o.Object.Name == object {
			return o.State, o.Value
		}
	}
	return r.State, nil
}

func (l *lab) is(object, want string) {
	l.t.Helper()
	if got, v := l.state(object); got != want {
		l.t.Fatalf("at %s: %q is %s (%+v), want %s", l.clk.Now().Format("15:04:05"), object, got, v, want)
	}
}

// oneWayRule is the first template, with a short window.
func oneWayRule() definitions.AlertRule {
	return definitions.AlertRule{
		Type: definitions.AlertMetric, Parameters: definitions.AlertParameters{Metric: "one_way"}, Window: 60, For: new(60), RecoverAfter: new(60), MinimumCalls: 10,
		Warning: new(3.0), Critical: new(10.0),
	}
}
