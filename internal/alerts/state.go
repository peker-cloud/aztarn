// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"cmp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
)

// RuleState is how a rule is now.
type RuleState struct {
	Rule   string // ID
	State  string // the highest of its objects, or of the rule itself
	Reason string // why it is not evaluated
	// From is when a rule that is collecting evaluates; Next, when its
	// schedule begins or ends.
	From, Next time.Time
	Gone       []string // names of its limits that do not exist
	Weeks      int      // with data, of those that it compares with
	Active     int      // alerts
	Over       int      // objects beyond the limit of alerts
	Objects    []ObjectState
}

// ObjectState is how a rule is for one object.
type ObjectState struct {
	Object Object
	State  string
	Since  time.Time
	Value  *Value
	Alert  string // ID
}

// stateOrder is the one in which the states of the objects of a rule say how
// the rule is.
var stateOrder = []string{StateFiring, StateSilenced, StatePending, StateNotEvaluated, StateWithin, StateFewCalls, StateCollecting}

// Rules returns the state of every rule of the definitions, in their order.
func (e *Engine) Rules() []RuleState {
	set := e.o.Definitions()
	e.mu.Lock()
	defer e.mu.Unlock()
	list := set.Document().Alerts.Rules
	out := make([]RuleState, len(list))
	for i := range list {
		out[i] = e.state(&list[i])
	}
	return out
}

// Watching tells whether calls are being counted for some rule.
func (e *Engine) Watching() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cancel != nil
}

// watchers are those who are told that something can have changed.
type watchers struct {
	mu  sync.Mutex
	all map[chan struct{}]bool
}

func (w *watchers) tell() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for c := range w.all {
		select {
		case c <- struct{}{}:
		default: // it has not looked yet
		}
	}
}

// Watch tells after every evaluation, and after a change of the silences,
// until stop is called. The first time is at once.
func (e *Engine) Watch() (wake <-chan struct{}, stop func()) {
	w, c := &e.watching, make(chan struct{}, 1)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.all == nil {
		w.all = map[chan struct{}]bool{}
	}
	w.all[c] = true
	c <- struct{}{}
	return c, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.all, c)
	}
}

// Counts are for the metrics.
type Counts struct {
	Rules  map[string]int    // by state
	Alerts map[[2]string]int // by severity, and `true` or `false` when silenced
	Bytes  int64
}

// Counts counts the rules and alerts.
func (e *Engine) Counts() Counts {
	out := Counts{Rules: map[string]int{}, Alerts: map[[2]string]int{}}
	for _, r := range e.Rules() {
		out.Rules[r.State]++
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.alerts {
		if !a.Ended() {
			out.Alerts[[2]string{a.Severity, strconv.FormatBool(a.State == StateSilenced)}]++
		}
	}
	e.feed.mu.Lock()
	out.Bytes = e.settings.MaxBytes - e.feed.budget.left
	e.feed.mu.Unlock()
	for _, p := range e.pasts {
		out.Bytes += p.bytes
	}
	return out
}

func (e *Engine) state(def *definitions.AlertRule) RuleState {
	out := RuleState{Rule: def.ID, State: StateDisabled}
	if !def.Enabled {
		return out
	}
	i := slices.IndexFunc(e.rules, func(r *rule) bool { return r.def.ID == def.ID })
	if i < 0 || e.rules[i].measures != def.Measures() {
		out.State = StateCollecting // it was enabled just now
		return out
	}
	r := e.rules[i]
	out.State, out.Reason, out.From, out.Next, out.Gone, out.Weeks, out.Active, out.Over = r.state, r.reason, r.from, r.next, slices.Clone(r.gone), r.weeks, r.active, r.over
	best := len(stateOrder)
	for _, st := range r.objects {
		o := ObjectState{Object: Object{Kind: r.kind(), Name: st.name, Tenant: st.tenant}, State: st.state, Since: st.since}
		if st.value != nil {
			v := *st.value
			o.Value = &v
		}
		if st.alert != nil {
			o.Alert, o.State = st.alert.ID, st.alert.State
		}
		out.Objects = append(out.Objects, o)
		if n := slices.Index(stateOrder, o.State); n >= 0 {
			best = min(best, n)
		}
	}
	slices.SortFunc(out.Objects, func(a, b ObjectState) int { return cmp.Compare(a.Object.Name, b.Object.Name) })
	if out.State == "" {
		if out.State = StateFewCalls; best < len(stateOrder) { // nobody called
			out.State = stateOrder[best]
		}
	}
	return out
}

// Silences lists them, the latest first.
func (e *Engine) Silences() []Silence {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := slices.Clone(e.silences)
	slices.SortStableFunc(out, func(a, b Silence) int { return b.StartsAt.Compare(a.StartsAt) })
	return out
}
