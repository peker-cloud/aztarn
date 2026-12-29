// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"maps"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// never is the time of what did not happen.
const never = time.Duration(-1)

// rule is an enabled rule that is evaluated.
type rule struct {
	order    []string // names of the objects of the last time, sorted
	def      *definitions.AlertRule
	measures string
	shown    definitions.AlertValue // what the thresholds are compared with
	levels   []level
	schedule schedule
	series   *series // nil for the state of Aztarn
	past     *past   // of the types that compare with previous weeks

	began    time.Duration // when it was enabled, or its schedule began
	objects  map[string]*status
	state    string // of all of it, when it is not evaluated; otherwise empty
	reason   string
	gone     []string // names that do not exist
	from     time.Time
	next     time.Time // when its schedule changes
	weeks    int       // with data, of those that it compares with
	over     int       // objects beyond the limit of alerts
	more     *Alert    // that says so
	counters map[string]*counter
	active   int // alerts, without more
}

// status is that of a rule for one object.
type status struct {
	name   string
	tenant string
	state  string
	value  *Value
	since  time.Time // of the state

	above  [2]time.Duration // since when each level is crossed, or never
	under  [2]time.Duration // since when it is not
	enough time.Duration    // when the value was known last
	alert  *Alert
	seen   bool // in this evaluation
}

func newRule(def *definitions.AlertRule, at time.Duration) *rule {
	r := &rule{def: def, measures: def.Measures(), levels: levelsOf(def), schedule: newSchedule(def.Schedule), began: at, objects: map[string]*status{}, counters: map[string]*counter{}}
	r.shown, _ = def.Threshold()
	return r
}

// status returns that of an object.
func (r *rule) status(name string, at time.Duration) *status {
	st := r.objects[name]
	if st == nil {
		st = &status{name: name, enough: at}
		st.forget()
		r.objects[name] = st
	}
	return st
}

// forget begins the durations again.
func (st *status) forget() {
	st.above, st.under = [2]time.Duration{never, never}, [2]time.Duration{never, never}
}

func (st *status) is(state string, now time.Time) {
	if st.state != state {
		st.state, st.since = state, now.UTC()
	}
}

// level is that of its alert, from 1; 0 without one.
func (r *rule) level(st *status) int {
	if st.alert == nil {
		return 0
	}
	return max(1+slices.IndexFunc(r.levels, func(l level) bool { return l.severity == st.alert.Severity }), 1)
}

// wanted is the level that an object has after a reading: it goes up when a
// threshold was crossed for long enough, and down when it was not
// (contracts/rules.md, Evaluation).
func (r *rule) wanted(st *status, rd *reading, at time.Duration) int {
	now := r.level(st)
	if !rd.known {
		st.forget()
		return now
	}
	st.enough = at
	wait, recover := r.def.ForTime(), r.def.RecoverTime()
	if rd.expires {
		wait, recover = 0, 0
	}
	since := func(from *time.Duration, holds bool) bool {
		if !holds {
			*from = never
		} else if *from == never {
			*from = at
		}
		return holds
	}
	up := 0
	for i := range r.levels {
		if since(&st.above[i], rd.crosses[i]) && at-st.above[i] >= wait {
			up = i + 1
		}
	}
	for i := range r.levels {
		since(&st.under[i], !rd.crosses[i])
	}
	if up > now {
		return up
	}
	for now > 0 && st.under[now-1] != never && at-st.under[now-1] >= recover {
		now--
	}
	return now
}

// silentAfter is how long an alert waits for a value before it ends (R-07).
func (r *rule) silentAfter() time.Duration { return max(30*time.Minute, 2*r.def.WindowTime()) }

// evaluate looks at one rule.
func (e *Engine) evaluate(r *rule, now time.Time, at time.Duration) {
	r.state, r.reason, r.gone, r.from, r.over = "", "", nil, time.Time{}, 0
	works, next := r.schedule.at(now)
	if r.next = next; !works {
		r.state, r.began = StateOutsideSchedule, at
		for _, st := range r.objects {
			e.end(st.alert, EndOutsideSchedule, now)
		}
		clear(r.objects)
		clear(r.counters)
		e.limit(r, now)
		return
	}
	var gone bool
	if r.gone, gone = r.missing(e.set, e.nodes); gone {
		r.state, r.reason = StateNotEvaluated, ReasonMissingObject
		for _, st := range r.objects {
			e.end(st.alert, EndObjectRemoved, now)
		}
		clear(r.objects)
		e.limit(r, now)
		return
	}
	var list []reading
	if r.series == nil {
		list = e.conditions(r, now, at)
	} else {
		list = e.calls(r, now, at)
	}
	if r.state != "" { // not now: nothing is known, and nothing ends
		for _, st := range r.objects {
			st.forget()
			st.enough = at
			st.is(r.state, now)
			if a := st.alert; a != nil {
				if a.NotEvaluated = true; r.state == StateNotApplicable && e.facts != nil || !exists(e.set, e.nodes, a.Object.Kind, a.Object.Name) {
					e.end(a, EndObjectRemoved, now)
					st.alert = nil
				}
			}
		}
		r.sweep()
		return
	}
	for i := range list {
		rd := &list[i]
		st := r.status(rd.name, at)
		st.seen, st.value = true, rd.value
		st.tenant = e.tenant(r.kind(), rd.name)
		e.look(r, st, rd, now, at)
	}
	for name, st := range r.objects {
		if st.seen {
			st.seen = false
			continue
		}
		// It is not one of the rule's any more: a revoked node, or something of
		// Aztarn that is not configured.
		e.end(st.alert, EndObjectRemoved, now)
		delete(r.objects, name)
	}
	e.limit(r, now)
}

func (e *Engine) tenant(kind, name string) string { return tenantOf(e.set, kind, name) }

// tenantOf returns that of a trunk or node.
func tenantOf(set *definitions.Set, kind, name string) (tenant string) {
	switch kind {
	case definitions.ByTrunk:
		tenant, _ = set.TenantsOf(name, "", "")
	case definitions.ByNode:
		tenant, _ = set.TenantsOf("", "", name)
	}
	return tenant
}

// sweep forgets the objects without an alert.
func (r *rule) sweep() {
	for name, st := range r.objects {
		if st.alert == nil {
			delete(r.objects, name)
		}
	}
}

// look applies a reading to an object.
func (e *Engine) look(r *rule, st *status, rd *reading, now time.Time, at time.Duration) {
	a := st.alert
	if a != nil && !exists(e.set, e.nodes, a.Object.Kind, a.Object.Name) {
		e.end(a, EndObjectRemoved, now)
		st.alert = nil
		st.forget()
		return
	}
	was := r.level(st)
	want := r.wanted(st, rd, at)
	switch {
	case a == nil && want > 0:
		if !e.room(r) {
			r.over++
			break
		}
		l := r.levels[want-1]
		since := now
		if st.above[want-1] != never {
			since = now.Add(st.above[want-1] - at)
		}
		a = &Alert{
			ID: newID(), Rule: r.def.ID, Type: r.def.Type, Object: Object{Kind: r.kind(), Name: st.name, Tenant: st.tenant},
			State: StateFiring, Severity: l.severity, HighestSeverity: l.severity, StartedAt: now.UTC(), ConditionSince: since.UTC(), RemindedAt: now.UTC(), Change: 1, Measures: r.measures,
		}
		st.alert = a
		e.alerts[a.ID] = a
		r.active++
		e.active++
		e.changed(a)
	case a != nil && want == 0:
		reason := EndRecovered
		if rd.expires {
			reason = EndExpired
		}
		e.measured(r, a, rd, now, at)
		e.end(a, reason, now)
		st.alert = nil
	case a != nil && !rd.known && at-st.enough >= r.silentAfter():
		e.end(a, EndWithoutData, now)
		st.alert = nil
	case a != nil && want != was:
		a.Severity = r.levels[want-1].severity
		if a.Rank() > Rank(a.HighestSeverity) {
			a.HighestSeverity = a.Severity
		}
		a.Change++
		e.changed(a)
	}
	if a = st.alert; a != nil {
		e.describe(r, a)
		a.NotEvaluated = !rd.known
		if rd.known {
			e.measured(r, a, rd, now, at)
		}
	}
	switch {
	case a != nil:
		st.is(StateFiring, now)
	case !rd.known:
		st.is(StateFewCalls, now)
	case st.above[0] != never || st.above[1] != never:
		st.is(StatePending, now)
	default:
		st.is(StateWithin, now)
	}
}

// kind is that of the objects of the rule.
func (r *rule) kind() string {
	if r.series != nil {
		return r.def.Division()
	}
	if definitions.TypeOf(r.def.Type).Nodes {
		return definitions.ByNode
	}
	return KindSystem
}

// describe writes in an alert how its rule is now.
func (e *Engine) describe(r *rule, a *Alert) {
	a.RuleName, a.Note, a.Basis, a.Unit = r.def.Name, r.def.Note, r.def.Basis(), r.shown.Unit
	a.Metric = ""
	if m, ok := r.def.Measured(); ok {
		a.Metric = m.Name
	}
	a.Direction = ""
	t := definitions.TypeOf(r.def.Type)
	switch {
	case t.Value:
		if a.Direction = definitions.AlertAbove; r.shown.Under {
			a.Direction = definitions.AlertBelow
		}
	case t.Limit != "":
		limit := r.def.LimitInUse()
		a.Threshold, a.Unit = &limit, t.Unit
		if a.Direction = definitions.AlertAbove; t.Limit == "below" || t.Limit == "within" {
			a.Direction = definitions.AlertBelow
		}
	}
	a.Window = 0
	if a.Basis == definitions.BasisEnded || a.Basis == definitions.BasisStarted || t.Window {
		a.Window = int(r.def.WindowTime() / time.Second)
	}
	if i := slices.IndexFunc(r.levels, func(l level) bool { return l.severity == a.Severity }); i >= 0 && r.levels[i].threshold != nil {
		a.Threshold = r.levels[i].threshold
	}
}

// measured writes a value in an alert, with the link to what is behind it.
func (e *Engine) measured(r *rule, a *Alert, rd *reading, now time.Time, at time.Duration) {
	if rd.value == nil {
		a.Link = conditionLink(a)
		return
	}
	v := *rd.value
	a.Last = &v
	if r.series == nil {
		a.Link = conditionLink(a)
	} else {
		i := max(r.level(&status{alert: a})-1, 0)
		// The link has the calls that the number of the value counts.
		for j := range r.levels {
			if rd.crosses[j] {
				i = j
			}
		}
		calls, _ := behind(r.def, r.levels[i].threshold)
		t := times{now: now}
		if r.series.basis != definitions.BasisNow {
			t = r.series.times(a.Object.Name, at, now)
		}
		a.Link = linkOf(r.def, a.Object, calls, t)
		a.CallsFrom = time.Time{}
		if !t.first.IsZero() {
			a.CallsFrom = t.first.UTC()
		}
	}
	if a.First == nil {
		a.First = &v
	}
	further := a.Highest == nil || v.Value > a.Highest.Value
	if a.Highest != nil && a.Direction == definitions.AlertBelow {
		further = v.Value < a.Highest.Value
	}
	if further {
		l := a.Link
		a.Highest, a.HighestLink = &v, &l
	}
}

// room tells whether the rule can have another alert.
func (e *Engine) room(r *rule) bool { return r.active < e.settings.MaxPerRule && e.active < MaxActive }

// limit keeps the alert that says how many are beyond the limit.
func (e *Engine) limit(r *rule, now time.Time) {
	switch {
	case r.over > 0:
		if r.more == nil {
			severity := r.levels[len(r.levels)-1].severity
			r.more = &Alert{
				ID: newID(), Rule: r.def.ID, Type: r.def.Type, Object: Object{Kind: KindSystem, Name: ObjectMore}, State: StateFiring, Severity: severity, HighestSeverity: severity,
				StartedAt: now.UTC(), ConditionSince: now.UTC(), RemindedAt: now.UTC(), Change: 1, Measures: r.measures, Link: Link{Kind: LinkState},
			}
			e.alerts[r.more.ID] = r.more
			e.changed(r.more)
			e.o.Event(observe.Event{Type: observe.EventAlertsLimit, Subject: r.def.Name, Value: float64(r.active + r.over), Threshold: float64(e.settings.MaxPerRule), Unit: "items"})
		}
		v := &Value{Value: float64(r.over), At: now.UTC()}
		r.more.RuleName, r.more.Note, r.more.Last = r.def.Name, r.def.Note, v
		if r.more.First == nil {
			r.more.First = v
		}
		if r.more.Highest == nil || v.Value > r.more.Highest.Value {
			r.more.Highest = v
		}
	case r.more != nil:
		e.end(r.more, EndRecovered, now)
		r.more = nil
	}
}

// calls reads the objects of a rule about calls. When it cannot be evaluated,
// it says why in the rule.
func (e *Engine) calls(r *rule, now time.Time, at time.Duration) []reading {
	s := r.series
	if s.memory {
		r.state, r.reason = StateNotEvaluated, ReasonMemory
		return nil
	}
	if s.basis != definitions.BasisNow {
		if from := max(s.began+time.Duration(s.shape.parts)*s.window, r.began); at < from {
			r.state, r.from = StateCollecting, now.Add(from-at).UTC()
			return nil
		}
	}
	var usual func(string) (float64, int64)
	var known map[string]bool
	if r.past != nil {
		var state, reason string
		if usual, known, r.weeks, state, reason = r.past.usual(now, e.settings.MaxBytes); state != "" {
			r.state, r.reason = state, reason
			return nil
		}
		if _, least := r.def.Parameters.WeeksInUse(); r.weeks < least {
			r.state, r.reason = StateNotEvaluated, ReasonWeeks
			return nil
		}
	}
	names := r.names(e.set, e.nodes, known)
	// Which ones start when there is not room for all has to be always the
	// same. They are seldom others than the last time.
	if len(r.order) != len(names) || slices.ContainsFunc(r.order, func(n string) bool { return !names[n] }) {
		r.order = slices.Sorted(maps.Keys(names))
	}
	out := make([]reading, 0, len(names))
	for _, name := range r.order {
		if name == quality.None && r.def.Type == definitions.AlertNoCalls {
			continue
		}
		out = append(out, r.read(name, usual, now))
	}
	return out
}
