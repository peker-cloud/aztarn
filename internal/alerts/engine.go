// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
)

const (
	// MaxActive is how many alerts can fire at once.
	MaxActive = 2000
	// keepEnded is how long an alert that ended waits for its destinations.
	keepEnded = 24 * time.Hour
	// refreshState is how often the last values go to the disk when nothing
	// else changes.
	refreshState = 5 * time.Minute
)

// Calls is what tells the engine about calls: quality.Collector.
type Calls interface {
	Subscribe(o quality.Observer, begin func(calls map[quality.Presence]int)) (cancel func())
	Present(fn func(calls map[quality.Presence]int))
}

// Notice is a change that a destination has to know.
type Notice struct {
	Alert    Alert
	Change   int
	Event    string
	Previous string // severity that the destination knows, when it changes
}

// Notifier takes the changes to their destinations. Its methods return at
// once, and never call the engine.
type Notifier interface {
	// Has tells whether a destination is configured.
	Has(destination string) bool
	// Notify replaces what waits about an alert; nil takes it away.
	Notify(destination, alert string, n *Notice)
	// Drop takes away what waits about an alert, unless it was tried already:
	// then the destination may have got it, and Drop returns true.
	Drop(destination, alert string) (tried bool)
}

// Settings of the engine that can change while it runs.
type Settings struct {
	Interval   time.Duration
	MaxBytes   int64
	MaxPerRule int
}

// Options are what the engine needs.
type Options struct {
	Dir   string // Directory in the state directory
	Clock clock.Clock
	// Elapsed is a time that no change of the clock moves; nil: that of Clock.
	Elapsed func() time.Duration
	Write   func(dir, name string, data []byte) error // state.WriteAtomic
	Calls   Calls
	// Values returns what a search sees of a call that ended.
	Values      func(*writeq.CallRecord) *query.Values
	Definitions func() *definitions.Set
	Past        Past          // nil: there is none
	Facts       func() *Facts // of the collector; nil: none
	Notify      Notifier      // nil: nobody is told
	// Forms are those of the numbers in the search of a rule, as in every
	// search.
	Forms query.Forms
	// Allowed tells whether a destination can know of an alert; nil: always.
	Allowed func(destination string, a *Alert) bool
	// After is called after each evaluation. skipped are those that did not
	// happen because one took too long.
	After func(took time.Duration, skipped int)
	// Keep gets the alerts that ended and are complete, for the history. It
	// gets them again when it fails.
	Keep     func([]Alert) error
	Zone     *time.Location // of the weeks, for a rule without a schedule
	Event    func(observe.Event)
	Log      *slog.Logger
	Settings Settings
}

// Engine evaluates the rules and has their alerts.
type Engine struct {
	o     Options
	store store
	begin time.Time
	kick  chan struct{}
	// newPast: a rule needs previous weeks that were not read.
	newPast chan struct{}

	feed feed // has its own lock, which is taken last

	mu       sync.Mutex
	settings Settings
	set      *definitions.Set
	rules    []*rule
	pasts    map[string]*past
	alerts   map[string]*Alert // that fire, and that ended and wait
	silences []Silence
	active   int
	nodes    map[string]NodeFact
	facts    *Facts
	push     map[string]*Alert // of whose changes the destinations have to know
	remind   []*Alert
	ready    []Alert // for the history
	cancel   func()
	dirty    bool
	number   int64         // of the state
	saved    time.Duration // when it was written last
	at       time.Time     // of the last evaluation
	took     time.Duration

	writing sync.Mutex
	written int64

	silencing sync.Mutex // one change of the silences at a time
	watching  watchers
}

// feed has the numbers of the calls, and is told of them.
type feed struct {
	e      *Engine
	mu     sync.Mutex
	series []*series
	budget budget
}

// New reads the state of the disk and returns the engine, which does nothing
// until Evaluate or Run.
func New(o Options) *Engine {
	if o.Event == nil {
		o.Event = func(observe.Event) {}
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Zone == nil {
		o.Zone = time.UTC
	}
	e := &Engine{
		o: o, store: store{dir: o.Dir, write: o.Write}, begin: o.Clock.Now(), kick: make(chan struct{}, 1), newPast: make(chan struct{}, 1), settings: o.Settings,
		pasts: map[string]*past{}, alerts: map[string]*Alert{}, push: map[string]*Alert{},
	}
	e.feed.e, e.feed.budget.left = e, o.Settings.MaxBytes
	st, kept, err := e.store.load(e.begin)
	if err != nil {
		o.Event(observe.Event{Type: observe.EventAlertStateUnreadable, Subject: kept, Unit: "items", Detail: err.Error()})
	}
	for _, a := range st.Alerts {
		e.alerts[a.ID] = a
	}
	e.silences = st.Silences
	return e
}

// clock returns the time, and how long the engine has been there whatever the
// clock of the server does.
func (e *Engine) clock() (now time.Time, at time.Duration) {
	now = e.o.Clock.Now()
	if e.o.Elapsed != nil {
		return now, e.o.Elapsed()
	}
	return now, now.Sub(e.begin)
}

// Run evaluates until the context ends.
func (e *Engine) Run(ctx context.Context) {
	var wg sync.WaitGroup
	if e.o.Past != nil {
		wg.Go(func() { e.readPast(ctx) })
	}
	defer wg.Wait()
	e.Evaluate()
	e.mu.Lock()
	every := e.settings.Interval
	e.mu.Unlock()
	tick := e.o.Clock.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			e.mu.Lock()
			if e.cancel != nil {
				e.cancel()
				e.cancel = nil
			}
			e.dirty = true
			e.mu.Unlock()
			e.commit()
			return
		case <-tick.C():
		case <-e.kick:
		}
		e.Evaluate()
		e.mu.Lock()
		if now := e.settings.Interval; now != every {
			every = now
			tick.Reset(every)
		}
		e.mu.Unlock()
	}
}

// Changed makes the engine look at the definitions, settings and silences now
// instead of at the next evaluation.
func (e *Engine) Changed() {
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// Configure changes the settings.
func (e *Engine) Configure(s Settings) {
	e.mu.Lock()
	if s != e.settings {
		e.feed.mu.Lock()
		e.feed.budget.left += s.MaxBytes - e.settings.MaxBytes
		e.feed.mu.Unlock()
		if s.Interval != e.settings.Interval {
			e.set = nil // the slots have another width
		}
		e.settings = s
	}
	e.mu.Unlock()
	e.Changed()
}

// Evaluate looks at every rule once. What changed is on the disk before
// anybody is told.
func (e *Engine) Evaluate() {
	e.mu.Lock()
	now, at := e.clock()
	begin := time.Now()
	e.facts, e.nodes = nil, nil
	if e.o.Facts != nil {
		e.facts = e.o.Facts()
	}
	if e.facts != nil {
		e.nodes = make(map[string]NodeFact, len(e.facts.Nodes))
		for _, n := range e.facts.Nodes {
			e.nodes[n.ID] = n
		}
	}
	if set := e.o.Definitions(); set != e.set {
		e.use(set, now, at)
	}
	e.feed.mu.Lock()
	for _, s := range e.feed.series {
		s.advance(at, &e.feed.budget)
	}
	for _, r := range e.rules {
		was := r.reason
		e.evaluate(r, now, at)
		if r.reason == ReasonMemory && was != ReasonMemory {
			e.o.Event(observe.Event{Type: observe.EventAlertRuleMemory, Subject: r.def.Name, Value: float64(e.settings.MaxBytes), Threshold: float64(e.settings.MaxBytes), Unit: "bytes"})
		}
	}
	e.feed.mu.Unlock()
	e.quiet(now)
	e.reminders(now)
	e.finish(now)
	if e.active > 0 && at-e.saved >= refreshState {
		e.dirty = true
	}
	e.at, e.took = now, time.Since(begin)
	took, every := e.took, e.settings.Interval
	e.mu.Unlock()
	e.commit()
	if e.o.After != nil {
		e.o.After(took, int(took/every))
	}
}

// use takes other definitions. A rule whose measures are the same goes on.
func (e *Engine) use(set *definitions.Set, now time.Time, at time.Duration) {
	old := map[string]*rule{}
	for _, r := range e.rules {
		old[r.def.ID] = r
	}
	first := e.set == nil && len(e.rules) == 0
	e.set, e.rules = set, nil
	list := set.Document().Alerts.Rules
	have := map[string]*series{}
	for _, s := range e.feed.series {
		have[s.key] = s
	}
	var needed []*series
	pasts := map[string]*past{}
	for i := range list {
		def := &list[i]
		if !def.Enabled {
			continue
		}
		r := old[def.ID]
		if r != nil && r.measures == def.Measures() {
			if !slices.Equal(r.def.Destinations, def.Destinations) {
				for _, a := range e.alerts {
					if a.Rule == def.ID && !a.Ended() {
						e.push[a.ID] = a
					}
				}
			}
			r.def, r.schedule = def, newSchedule(def.Schedule)
		} else {
			r = newRule(def, at)
		}
		r.series = nil
		if s := newSeries(def, e.settings.Interval); s != nil {
			if x := have[s.key]; x != nil {
				s = x
			} else {
				s.began = at
				have[s.key] = s
			}
			if !slices.Contains(needed, s) {
				needed = append(needed, s)
			}
			if s.plain != nil {
				s.query = s.plain.WithForms(e.o.Forms)
			}
			r.series = s
		}
		if r.past = nil; definitions.TypeOf(def.Type).Weeks {
			p := newPast(def, e.o.Zone)
			if x := e.pasts[p.key]; x != nil {
				p = x
			}
			if x := pasts[p.key]; x != nil {
				p = x
			}
			pasts[p.key], r.past = p, p
		}
		e.rules = append(e.rules, r)
	}
	e.pasts, e.active = pasts, 0
	for _, p := range pasts {
		if p.quarter.IsZero() {
			select {
			case e.newPast <- struct{}{}:
			default:
			}
		}
	}
	for _, r := range e.rules {
		r.active = 0
	}
	for _, a := range e.alerts {
		if a.Ended() || a.More() {
			continue
		}
		e.active++
		for _, r := range e.rules {
			if r.def.ID == a.Rule {
				r.active++
			}
		}
	}
	// Alerts whose rule is not the same any more end; those of the disk find
	// theirs.
	for _, a := range e.alerts {
		if a.Ended() {
			if first {
				e.push[a.ID] = a // its destinations may not know
			}
			continue
		}
		i := slices.IndexFunc(e.rules, func(r *rule) bool { return r.def.ID == a.Rule })
		if i < 0 || e.rules[i].measures != a.Measures {
			e.end(a, EndRuleChanged, now)
			continue
		}
		r := e.rules[i]
		if first {
			e.push[a.ID] = a
		}
		if a.More() {
			r.more = a
			continue
		}
		if st := r.status(a.Object.Name, at); st.alert != a {
			st.alert, st.tenant, a.NotEvaluated = a, a.Object.Tenant, true
		}
	}
	e.feed.use(needed)
}

// use changes the series. The calls in progress are counted again, in the
// same moment in which the notices of changes begin to come.
func (f *feed) use(list []*series) {
	e := f.e
	change := func(calls map[quality.Presence]int) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, s := range f.series {
			if !slices.Contains(list, s) {
				s.release(&f.budget)
			}
		}
		f.series = list
		for _, s := range list {
			if s.now == nil {
				continue
			}
			clear(s.now)
			for p, n := range calls {
				s.moved(&p, int64(n))
			}
		}
	}
	switch {
	case len(list) == 0 || e.o.Calls == nil:
		if e.cancel != nil {
			e.cancel()
			e.cancel = nil
		}
		change(nil)
	case e.cancel == nil:
		e.cancel = e.o.Calls.Subscribe(f, change)
	default:
		e.o.Calls.Present(change)
	}
}

// Ended implements quality.Observer.
func (f *feed) Ended(r *writeq.CallRecord, v *quality.Values) {
	now, at := f.e.clock()
	p := placeOf(r)
	var values *query.Values
	get := func() *query.Values {
		if values == nil {
			values = f.e.o.Values(r)
		}
		return values
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.series {
		s.ended(r, &p, v, get, at, now, &f.budget)
	}
}

// Moved implements quality.Observer.
func (f *feed) Moved(before, after *quality.Presence) {
	now, at := f.e.clock()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.series {
		s.started(before, after, at, now, &f.budget)
		s.moved(before, -1)
		s.moved(after, 1)
	}
}

// changed marks an alert whose destinations have to be told.
func (e *Engine) changed(a *Alert) { e.push[a.ID], e.dirty = a, true }

// end ends an alert, if there is one.
func (e *Engine) end(a *Alert, reason string, now time.Time) {
	if a == nil || a.Ended() {
		return
	}
	for _, r := range e.rules {
		if r.def.ID != a.Rule {
			continue
		}
		a.Destinations = slices.Clone(r.def.Destinations)
		if !a.More() {
			r.active--
		}
	}
	if !a.More() {
		e.active--
	}
	at := now.UTC()
	a.State, a.EndedAt, a.EndReason, a.NotEvaluated = StateEnded, &at, reason, false
	a.Change++
	e.changed(a)
}

// quiet finds the silence of each alert.
func (e *Engine) quiet(now time.Time) {
	n := len(e.silences)
	e.silences = slices.DeleteFunc(e.silences, func(s Silence) bool {
		over := s.EndsAt
		if s.EndedAt != nil {
			over = *s.EndedAt
		}
		return s.Over(now) && now.Sub(over) > keepSilence
	})
	e.dirty = e.dirty || n != len(e.silences)
	var active []*Silence
	for i := range e.silences {
		if e.silences[i].Active(now) {
			active = append(active, &e.silences[i])
		}
	}
	for _, a := range e.alerts {
		if a.Ended() {
			continue
		}
		id, state := "", StateFiring
		for _, s := range active {
			if s.Covers(a) {
				id, state = s.ID, StateSilenced
				break
			}
		}
		if a.Silence != id {
			if a.Silence = id; id != "" && !slices.Contains(a.Silences, id) && len(a.Silences) < MaxSilencesOfAlert {
				a.Silences = append(a.Silences, id)
			}
			e.dirty = true
		}
		if a.State != state {
			a.State = state
			e.changed(a)
		}
	}
}

// reminders finds the alerts of which somebody wants to hear again.
func (e *Engine) reminders(now time.Time) {
	e.remind = e.remind[:0]
	for _, r := range e.rules {
		every := time.Duration(r.def.Reminder) * time.Second
		if every == 0 {
			continue
		}
		for _, a := range e.alerts {
			if a.Rule == r.def.ID && a.State == StateFiring && now.Sub(a.RemindedAt) >= every {
				a.RemindedAt, e.dirty = now.UTC(), true
				e.remind = append(e.remind, a)
			}
		}
	}
}

// destinations of an alert: those of its rule.
func (e *Engine) destinations(a *Alert) []string {
	if a.Ended() {
		return a.Destinations
	}
	for _, r := range e.rules {
		if r.def.ID == a.Rule {
			return r.def.Destinations
		}
	}
	return nil
}

// targets are the destinations that can have something to hear of an alert:
// also one that knows of it and is not of the rule any more.
func (e *Engine) targets(a *Alert) []string {
	out := slices.Clone(e.destinations(a))
	for _, d := range slices.Sorted(maps.Keys(a.Sent)) {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return slices.DeleteFunc(out, func(d string) bool {
		return e.o.Notify == nil || !e.o.Notify.Has(d) || e.o.Allowed != nil && !e.o.Allowed(d, a) ||
			a.Type == definitions.AlertDestinationSilent && a.Object.Name == d // it would not hear it
	})
}

// Knows tells whether a destination has, or could have, got the alert.
func (s Sent) Knows() bool { return s.Severity != "" || s.Result == Failed && s.Attempts > 0 }

// notice is what a destination does not know yet of an alert, or nil. It only
// depends on the present state, so that a destination that was silent gets
// that, and not every change that it missed.
func (e *Engine) notice(a *Alert, to string) *Notice {
	s := a.Sent[to]
	n := &Notice{Change: a.Change, Previous: s.Severity}
	switch {
	case s.Change >= a.Change:
		return nil
	case a.Ended():
		if a.EndReason == EndRestored || !s.Knows() && !e.o.Notify.Drop(to, a.ID) {
			return nil
		}
		n.Event = EventEnded
	case a.State == StateSilenced || !slices.Contains(e.destinations(a), to):
		return nil
	case s.Severity == "":
		n.Event = EventStarted
	case s.Severity == a.Severity:
		return nil
	default:
		n.Event = EventSeverityChanged
	}
	n.Alert = a.Clone()
	return n
}

// finish gives the alerts that ended, and that nobody waits for, to the
// history.
func (e *Engine) finish(now time.Time) {
	for id, a := range e.alerts {
		if !a.Ended() {
			continue
		}
		waits := now.Sub(*a.EndedAt) < keepEnded && slices.ContainsFunc(e.targets(a), func(d string) bool { return e.notice(a, d) != nil })
		if !waits {
			e.ready = append(e.ready, a.Clone())
			delete(e.alerts, id)
			e.dirty = true
		}
	}
}

// maxReady bounds the alerts that wait for the history while it cannot be
// written.
const maxReady = 5000

// commit writes the state, if it changed, and then tells the destinations.
func (e *Engine) commit() (err error) {
	e.mu.Lock()
	var data []byte
	number := e.number
	if e.dirty {
		st := saved{Alerts: slices.SortedFunc(maps.Values(e.alerts), byStart), Silences: e.silences, Format: stateFormat}
		data, _ = json.Marshal(&st) // it has nothing that cannot be written
		e.number++
		number = e.number
		_, e.saved = e.clock()
		e.dirty = false
	}
	ready := e.ready
	e.ready = nil
	e.mu.Unlock()

	if len(ready) > 0 && e.o.Keep != nil {
		slices.SortFunc(ready, func(a, b Alert) int { return a.EndedAt.Compare(*b.EndedAt) })
		// Before it leaves the state: a line twice is better than none.
		if err := e.o.Keep(ready); err != nil {
			e.o.Log.Error("the history of the alerts was not written", "alerts", len(ready), "error", err)
			e.mu.Lock()
			e.ready = append(ready, e.ready...)
			e.ready = e.ready[max(len(e.ready)-maxReady, 0):]
			e.mu.Unlock()
		}
	}
	if data != nil {
		e.writing.Lock()
		if number > e.written { // a newer one was not written meanwhile
			if err = e.store.save(data); err != nil {
				e.o.Log.Error("the state of the alerts was not written", "file", filepath.Join(e.o.Dir, FileState), "error", err)
				e.mu.Lock()
				e.dirty = true
				e.mu.Unlock()
			} else {
				e.written = number
			}
		}
		e.writing.Unlock()
	}
	e.tell()
	e.watching.tell()
	return err
}

// tell gives the changes to the destinations. The engine stays locked, so that
// what they get is in order.
func (e *Engine) tell() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range slices.SortedFunc(maps.Values(e.push), byStart) {
		for _, to := range e.targets(a) {
			e.o.Notify.Notify(to, a.ID, e.notice(a, to))
		}
	}
	clear(e.push)
	for _, a := range e.remind {
		for _, to := range e.targets(a) {
			if a.Sent[to].Severity != "" && e.notice(a, to) == nil && slices.Contains(e.destinations(a), to) {
				e.o.Notify.Notify(to, a.ID, &Notice{Alert: a.Clone(), Change: a.Change, Event: EventReminder})
			}
		}
	}
	e.remind = e.remind[:0]
}

// byStart orders alerts by their start, and then by their names, with the one
// that says how many more there are at the end.
func byStart(a, b *Alert) int {
	last := func(a *Alert) int {
		if a.More() {
			return 1
		}
		return 0
	}
	return cmp.Or(a.StartedAt.Compare(b.StartedAt), cmp.Compare(last(a), last(b)), cmp.Compare(a.RuleName, b.RuleName), cmp.Compare(a.Object.Name, b.Object.Name), cmp.Compare(a.ID, b.ID))
}

// Result writes what happened with notifications. A result goes to the disk
// with the next evaluation.
func (e *Engine) Result(list []Delivery) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, d := range list {
		a := e.alerts[d.Alert]
		if a == nil {
			continue
		}
		a.delivered(d)
		e.dirty = true
		if d.Result == Failed {
			continue // the destination asks for the present state when it answers
		}
		if n := e.notice(a, d.Destination); n != nil && slices.Contains(e.targets(a), d.Destination) {
			e.o.Notify.Notify(d.Destination, a.ID, n)
		}
	}
}

// Save writes what the destinations told after the last evaluation, when
// nothing else will.
func (e *Engine) Save() error { return e.commit() }

// Present lists what a destination does not know yet, in the order in which
// the alerts started.
func (e *Engine) Present(to string) (out []Notice) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range slices.SortedFunc(maps.Values(e.alerts), byStart) {
		if slices.Contains(e.targets(a), to) {
			if n := e.notice(a, to); n != nil {
				out = append(out, *n)
			}
		}
	}
	return out
}

// Known lists the alerts that fire and that a destination knows, for the ones
// that have to be told again and again.
func (e *Engine) Known(to string) (out []Alert) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range slices.SortedFunc(maps.Values(e.alerts), byStart) {
		if s := a.Sent[to]; !a.Ended() && s.Severity != "" && slices.Contains(e.targets(a), to) {
			x := a.Clone()
			x.Severity = s.Severity // the change goes on its own
			out = append(out, x)
		}
	}
	return out
}

// Alerts lists those that fire, also the silenced ones, the latest first.
func (e *Engine) Alerts() []Alert {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Alert, 0, len(e.alerts))
	for _, a := range slices.SortedFunc(maps.Values(e.alerts), byStart) {
		if !a.Ended() {
			out = append(out, a.Clone())
		}
	}
	slices.Reverse(out)
	return out
}

// Ended lists those that ended and are not in the history yet, because a
// destination does not know it.
func (e *Engine) Ended() (out []Alert) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.alerts {
		if a.Ended() {
			out = append(out, a.Clone())
		}
	}
	for i := range e.ready {
		out = append(out, e.ready[i].Clone())
	}
	return out
}

// Alert returns one that fires, or that ended and is not in the history yet.
func (e *Engine) Alert(id string) (Alert, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if a := e.alerts[id]; a != nil {
		return a.Clone(), true
	}
	return Alert{}, false
}

// Evaluated says when the rules were evaluated last, and how long it took.
func (e *Engine) Evaluated() (at time.Time, took time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.at, e.took
}
