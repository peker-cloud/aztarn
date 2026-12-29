// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// engine is a small one: it knows the last change of each alert, and what each
// destination got.
type engine struct {
	t       *testing.T
	hub     *Hub
	mu      sync.Mutex
	order   []string
	alerts  map[string]alerts.Notice
	got     map[string]int // by destination and alert, the change
	results []string
	all     []alerts.Delivery
}

func (e *engine) Result(list []alerts.Delivery) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, d := range list {
		e.all = append(e.all, d)
		e.results = append(e.results, fmt.Sprintf("%s %s %d %s", d.Destination, d.Alert, d.Change, d.Result))
		if d.Result != alerts.Failed {
			e.got[d.Destination+d.Alert] = max(d.Change, e.got[d.Destination+d.Alert])
		}
	}
}

func (e *engine) Present(to string) (out []alerts.Notice) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range e.order {
		if n := e.alerts[id]; e.got[to+id] < n.Change {
			out = append(out, n)
		}
	}
	return out
}

// change makes one, and tells the destinations.
func (e *engine) change(id, event string, to ...string) {
	e.mu.Lock()
	n, ok := e.alerts[id]
	if !ok {
		e.order = append(e.order, id)
	}
	n = alerts.Notice{Alert: alerts.Alert{ID: id, Severity: "warning"}, Change: n.Change + 1, Event: event}
	e.alerts[id] = n
	e.mu.Unlock()
	for _, d := range to {
		e.hub.Notify(d, id, &n)
	}
}

func (e *engine) told() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := strings.Join(e.results, ", ")
	e.results = nil
	return out
}

// target is a destination of test.
type target struct {
	mu    sync.Mutex
	takes time.Duration
	err   error
	each  func(*Message) error
	got   []string
	at    []time.Time
	ids   []string
	sizes []int
	ended bool
}

func (s *target) Send(ctx context.Context, m *Message) error {
	s.mu.Lock()
	takes, err, each := s.takes, s.err, s.each
	s.at, s.ids, s.sizes = append(s.at, time.Now()), append(s.ids, m.ID), append(s.sizes, len(m.Notices))
	s.mu.Unlock()
	select {
	case <-time.After(takes):
	case <-ctx.Done():
		return ctx.Err()
	}
	if each != nil {
		err = each(m)
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.Kind != KindAlerts {
		s.got = append(s.got, m.Kind)
	}
	for _, n := range m.Notices {
		s.got = append(s.got, fmt.Sprintf("%s %d %s", n.Alert.ID, n.Change, n.Event))
	}
	return nil
}

func (s *target) Close() { s.ended = true }

func (s *target) set(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
}

func (s *target) heard() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := strings.Join(s.got, ", ")
	s.got = nil
	return out
}

type reminded struct{ *target }

func (reminded) TakesReminders() {}

type rig struct {
	*engine
	events []observe.Event
	counts map[string]int
}

// inTime runs a test with a simulated time.
func inTime(t *testing.T, list map[string]Sender, fn func(r *rig)) {
	synctest.Test(t, func(t *testing.T) {
		r := &rig{engine: &engine{t: t, alerts: map[string]alerts.Notice{}, got: map[string]int{}}, counts: map[string]int{}}
		var mu sync.Mutex
		r.hub = New(Options{
			Clock:     clock.Real(),
			Event:     func(e observe.Event) { mu.Lock(); r.events = append(r.events, e); mu.Unlock() },
			Delivered: func(to, what string) { mu.Lock(); r.counts[to+" "+what]++; mu.Unlock() },
			Dropped:   func(to string) { mu.Lock(); r.counts[to+" dropped"]++; mu.Unlock() },
		})
		r.hub.Attach(r.engine)
		r.hub.Configure(specs(list))
		synctest.Wait()
		fn(r)
		r.hub.Close()
	})
}

func specs(list map[string]Sender) (out []Spec) {
	for name, s := range list {
		out = append(out, Spec{Name: name, Key: name, New: func() Sender { return s }, Running: name == "signal"})
	}
	return out
}

func (r *rig) after(d time.Duration) {
	time.Sleep(d) //aztarn:allow-sleep the clock of synctest
	synctest.Wait()
}

func (r *rig) state(name string) Status {
	for _, s := range r.hub.Status() {
		if s.Name == name {
			return s
		}
	}
	return Status{}
}

func want(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: %q, want %q", what, got, want)
	}
}

// Requirements: 009/FR-008
func TestInOrder(t *testing.T) {
	s := &target{}
	inTime(t, map[string]Sender{"noc": s}, func(r *rig) {
		want(t, "state", r.state("noc").State, StateUnknown)
		r.change("a", alerts.EventStarted, "noc")
		r.after(0)
		r.change("b", alerts.EventStarted, "noc")
		r.change("a", alerts.EventEnded, "noc")
		r.after(0)
		want(t, "heard", s.heard(), "a 1 started, b 1 started, a 2 ended")
		want(t, "results", r.told(), "noc a 1 delivered, noc b 1 delivered, noc a 2 delivered")
		want(t, "state", r.state("noc").State, StateAnswers)
		if r.counts["noc delivered"] != 3 {
			t.Errorf("%v", r.counts)
		}
	})
	if !s.ended {
		t.Error("the sender was not closed")
	}
}

// A newer change replaces the one that waits, also while a message is on its
// way.
//
// Requirements: 009/FR-008
func TestNewerReplaces(t *testing.T) {
	s := &target{takes: 5 * time.Second}
	inTime(t, map[string]Sender{"noc": s}, func(r *rig) {
		r.change("a", alerts.EventStarted, "noc")
		r.after(time.Second)
		for range 5 {
			r.change("a", alerts.EventSeverityChanged, "noc")
			r.change("b", alerts.EventStarted, "noc")
		}
		r.hub.Notify("noc", "a", &alerts.Notice{Alert: alerts.Alert{ID: "a"}, Change: 1, Event: alerts.EventStarted}) // the same again
		r.after(20 * time.Second)
		want(t, "heard", s.heard(), "a 1 started, a 6 severity_changed, b 5 started")
	})
}

// What nobody has to hear any more is not sent, unless it was tried.
//
// Requirements: 009/FR-008
func TestDrop(t *testing.T) {
	s := &target{takes: 5 * time.Second}
	inTime(t, map[string]Sender{"noc": s}, func(r *rig) {
		r.change("a", alerts.EventStarted, "noc")
		r.after(time.Second)
		r.change("b", alerts.EventStarted, "noc")
		if !r.hub.Drop("noc", "a") || r.hub.Drop("noc", "b") || r.hub.Drop("noc", "b") || r.hub.Drop("other", "b") {
			t.Error("a was tried, and b was not")
		}
		r.after(20 * time.Second)
		want(t, "heard", s.heard(), "a 1 started")
		s.set(func() { s.takes, s.err = 0, errors.New("no") })
		r.change("c", alerts.EventStarted, "noc")
		r.after(0)
		if !r.hub.Drop("noc", "c") {
			t.Error("c was tried")
		}
	})
}

// After three failures it is silent, the intervals grow, and when it answers
// it gets the present state once.
//
// Requirements: 009/FR-008
func TestSilentDestination(t *testing.T) {
	s, other := &target{err: errors.New("no route")}, &target{}
	inTime(t, map[string]Sender{"noc": s, "chat": other}, func(r *rig) {
		r.change("a", alerts.EventStarted, "noc", "chat")
		r.after(time.Hour)
		var gaps []string
		for i := 1; i < len(s.at); i++ {
			gaps = append(gaps, s.at[i].Sub(s.at[i-1]).String())
		}
		want(t, "intervals", strings.Join(gaps[:10], " "), "1s 2s 5s 10s 20s 40s 1m20s 2m40s 5m0s 5m0s")
		if len(slices.Compact(slices.Clone(s.ids))) != 1 {
			t.Errorf("identifiers: %q", s.ids)
		}
		want(t, "results", r.told(), "chat a 1 delivered, noc a 1 failed")
		if d := r.all[1]; d.Attempts != 3 || d.Error != "no route" {
			t.Errorf("%+v", d)
		}
		if st := r.state("noc"); st.State != StateSilent || st.Error != "no route" || st.Queued != 0 || time.Since(st.Since) < 59*time.Minute {
			t.Errorf("%+v", st)
		}
		// 1,000 changes meanwhile: the other one has them at once.
		for i := range 500 {
			r.change(fmt.Sprintf("x%03d", i), alerts.EventStarted, "noc", "chat")
		}
		for i := range 499 {
			r.change(fmt.Sprintf("x%03d", i), alerts.EventEnded, "noc", "chat")
		}
		r.change("a", alerts.EventEnded, "noc", "chat")
		r.after(0)
		if got := strings.Count(other.heard(), ","); got < 500 {
			t.Errorf("the other one heard %d", got+1)
		}
		s.set(func() { s.err, s.sizes = nil, nil })
		r.after(5 * time.Minute)
		heard := strings.Split(s.heard(), ", ")
		if len(heard) != 501 || heard[0] != "a 2 ended" || heard[500] != "x499 1 started" || slices.Max(s.sizes) != MaxBatch {
			t.Errorf("%d heard, from %q to %q, in %v", len(heard), heard[0], heard[len(heard)-1], s.sizes)
		}
		want(t, "state", r.state("noc").State, StateAnswers)
		if len(r.events) != 2 || r.events[0].Subject != "noc" || r.events[1].Detail != "answers again" {
			t.Errorf("%+v", r.events)
		}
	})
}

// Requirements: 009/FR-008
func TestSlowDoesNotDelay(t *testing.T) {
	slow, quick := &target{takes: time.Hour}, &target{}
	inTime(t, map[string]Sender{"slow": slow, "quick": quick}, func(r *rig) {
		for i := range 1000 {
			r.change(fmt.Sprint(i), alerts.EventStarted, "slow", "quick")
		}
		r.after(0)
		if n := strings.Count(quick.heard(), "started"); n != 1000 {
			t.Errorf("%d heard", n)
		}
		r.after(Timeout*3 + 3*time.Second)
		if st := r.state("slow"); st.State != StateSilent {
			t.Errorf("%+v", st)
		}
	})
}

// Requirements: 009/FR-008, 009/FR-027
func TestQueueIsBounded(t *testing.T) {
	s := &target{takes: 9 * time.Second}
	inTime(t, map[string]Sender{"noc": s}, func(r *rig) {
		for i := range MaxQueue + 200 {
			r.change(fmt.Sprintf("%04d", i), alerts.EventStarted, "noc")
		}
		r.after(time.Second)
		if st := r.state("noc"); st.Queued != MaxQueue || st.Dropped != 200 {
			t.Errorf("%+v", st)
		}
		if len(r.events) != 1 || r.events[0].Type != observe.EventAlertsDropped || r.counts["noc dropped"] != 200 {
			t.Errorf("%+v %v", r.events, r.counts)
		}
		// They come when there is room.
		r.after(5 * time.Minute)
		if n := strings.Count(s.heard(), "started"); n != MaxQueue+200 {
			t.Errorf("%d heard", n)
		}
	})
}

// Requirements: 009/FR-008
func TestRefused(t *testing.T) {
	s := &target{err: Refusal{Text: "400: unknown\nfield"}}
	inTime(t, map[string]Sender{"noc": s}, func(r *rig) {
		r.change("a", alerts.EventStarted, "noc")
		r.after(time.Hour)
		want(t, "results", r.told(), "noc a 1 refused")
		if st := r.state("noc"); st.State != StateRefuses || st.Error != "400: unknown field" || len(s.at) != 1 {
			t.Errorf("%+v, %d attempts", st, len(s.at))
		}
		// One of several.
		s.set(func() {
			s.err, s.each = nil, func(m *Message) error {
				out := make(Each, len(m.Notices))
				for i, n := range m.Notices {
					switch n.Alert.ID {
					case "b":
						out[i] = Refusal{Text: "no"}
					case "c":
						out[i] = errors.New("later")
					}
				}
				return out
			}
		})
		for _, id := range []string{"b", "c", "d"} {
			r.change(id, alerts.EventStarted, "noc")
		}
		r.after(time.Minute)
		if got := r.told(); got != "noc b 1 refused, noc d 1 delivered, noc c 1 failed" {
			t.Errorf("%q", got)
		}
	})
}

// Requirements: 009/FR-008, 009/FR-016
func TestConfigure(t *testing.T) {
	a, b, c := &target{}, &target{takes: time.Hour}, &target{}
	inTime(t, map[string]Sender{"a": a, "b": b}, func(r *rig) {
		r.change("x", alerts.EventStarted, "a", "b", "c")
		r.after(time.Second)
		list := specs(map[string]Sender{"a": &target{}, "b": c, "c": &target{}})
		for i := range list {
			if list[i].Name == "b" {
				list[i].Key = "another address"
			}
		}
		r.hub.Configure(list)
		r.after(time.Second)
		if a.ended || !b.ended || !r.hub.Has("c") {
			t.Error("the one that is the same goes on, and the others do not")
		}
		want(t, "the new one hears", c.heard(), "x 1 started")
		want(t, "results", strings.ReplaceAll(r.told(), "c x 1 delivered, b x 1 delivered", "b x 1 delivered, c x 1 delivered"), "a x 1 delivered, b x 1 failed, b x 1 delivered, c x 1 delivered")
		if _, err := r.hub.Test(r.t.Context(), "gone", recorded); !errcode.Is(err, errcode.AlertNotFound) || len(r.hub.Status()) != 3 {
			t.Error("a destination that does not exist")
		}
	})
}

// A test goes beside the queue, and one that was silent is tried after it.
//
// Requirements: 009/FR-019
func TestTest(t *testing.T) {
	s := &target{err: errors.New("no")}
	inTime(t, map[string]Sender{"noc": s}, func(r *rig) {
		if got, err := r.hub.Test(r.t.Context(), "noc", recorded); err != nil || got.Delivered || got.Error != "no" {
			t.Errorf("%+v", got)
		}
		r.change("a", alerts.EventStarted, "noc")
		r.after(20 * time.Minute)
		r.told()
		s.set(func() { s.err = nil })
		if got, _ := r.hub.Test(r.t.Context(), "noc", recorded); !got.Delivered {
			t.Errorf("%+v", got)
		}
		r.after(0)
		want(t, "heard", s.heard(), "test, a 1 started")

		no := errors.New("no record")
		if _, err := r.hub.Test(r.t.Context(), "noc", func() error { return no }); !errors.Is(err, no) || s.heard() != "" {
			t.Errorf("without a record: %v", err)
		}
		for range testsPerMinute - 2 {
			_, _ = r.hub.Test(r.t.Context(), "noc", recorded)
		}
		if _, err := r.hub.Test(r.t.Context(), "noc", recorded); !errcode.Is(err, errcode.AlertBusy) {
			t.Errorf("too many: %v", err)
		}
		r.after(time.Minute)
		if _, err := r.hub.Test(r.t.Context(), "noc", func() error {
			if _, err := r.hub.Test(r.t.Context(), "noc", recorded); !errcode.Is(err, errcode.AlertBusy) {
				t.Errorf("two at a time: %v", err)
			}
			return nil
		}); err != nil {
			t.Error(err)
		}
	})
}

func recorded() error { return nil }
