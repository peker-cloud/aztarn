// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// States of a destination.
const (
	StateUnknown = "unknown" // nothing was sent
	StateAnswers = "answers"
	StateSilent  = "silent"
	StateRefuses = "refuses" // it answers, and did not want the last message
)

// Status is how a destination is.
type Status struct {
	Name    string
	State   string
	Since   time.Time
	Error   string // the last one, without secrets
	ErrorAt time.Time
	Queued  int
	Dropped uint64
}

// item is a notice that waits.
type item struct {
	n     alerts.Notice
	tried int
}

// destination has the queue and the goroutine of one destination. Nothing that
// one does delays another.
type destination struct {
	name    string
	sender  Sender
	running bool // it gets the periodic signal
	h       *Hub
	clk     clock.Clock
	wake    chan struct{}
	stop    context.CancelFunc
	done    chan struct{}

	mu     sync.Mutex
	queue  []string // IDs of alerts, the oldest first
	items  map[string]*item
	flying map[string]*item // in the message that is being sent
	state  string
	since  time.Time
	text   string
	textAt time.Time
	// missed: the engine knows of changes that are not in the queue.
	missed  bool
	full    bool // it was told
	dropped uint64
	gen     uint64 // of the calls of the engine
	now     bool   // somebody saw it answer: do not wait
	// asked are the alerts that it could have got while it was silent: the
	// engine knows.
	asked map[string]bool
}

func newDestination(h *Hub, name string, s Sender, running bool) *destination {
	return &destination{
		name: name, sender: s, running: running, h: h, clk: h.o.Clock, wake: make(chan struct{}, 1), done: make(chan struct{}),
		asked: map[string]bool{}, items: map[string]*item{}, flying: map[string]*item{}, state: StateUnknown, since: h.o.Clock.Now(), missed: true,
	}
}

func (d *destination) awake() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// notify puts a change in the queue, instead of the one that waits.
func (d *destination) notify(alert string, n *alerts.Notice) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gen++
	if d.state == StateSilent {
		return // it gets the present state when it answers
	}
	if n == nil {
		if it := d.items[alert]; it != nil && it.tried == 0 {
			d.remove(alert)
		}
		return
	}
	if n.Event == alerts.EventReminder {
		if _, ok := d.sender.(Reminded); !ok || d.items[alert] != nil || d.flying[alert] != nil {
			return // it is about to hear something newer
		}
	}
	d.put(alert, n)
}

func (d *destination) put(alert string, n *alerts.Notice) {
	if f := d.flying[alert]; f != nil && f.n.Change >= n.Change {
		return
	}
	if it := d.items[alert]; it != nil {
		if n.Change >= it.n.Change {
			it.n = *n
		}
		return
	}
	if len(d.items) >= MaxQueue {
		d.dropped++
		d.missed = true
		d.h.o.dropped(d.name)
		if !d.full {
			d.full = true
			d.h.o.Event(observe.Event{Type: observe.EventAlertsDropped, Subject: d.name, Unit: "items", Value: MaxQueue, Threshold: MaxQueue})
		}
		return
	}
	d.items[alert] = &item{n: *n}
	d.queue = append(d.queue, alert)
	d.awake()
}

func (d *destination) remove(alert string) {
	delete(d.items, alert)
	d.queue = slices.DeleteFunc(d.queue, func(id string) bool { return id == alert })
}

// drop implements alerts.Notifier.Drop.
func (d *destination) drop(alert string) (tried bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gen++
	if d.flying[alert] != nil {
		return true
	}
	it := d.items[alert]
	if it == nil {
		return false
	}
	if it.tried > 0 {
		return true
	}
	d.remove(alert)
	return false
}

func (d *destination) status() Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	return Status{Name: d.name, State: d.state, Since: d.since, Error: d.text, ErrorAt: d.textAt, Queued: len(d.items), Dropped: d.dropped}
}

// load asks the engine for what the destination does not know, unless the
// engine says something else meanwhile.
func (d *destination) load() {
	for {
		d.mu.Lock()
		gen := d.gen
		d.missed = false
		d.mu.Unlock()
		list := d.h.engine.Present(d.name)
		d.mu.Lock()
		if d.gen == gen {
			for i := range list {
				d.put(list[i].Alert.ID, &list[i])
			}
			d.mu.Unlock()
			return
		}
		d.mu.Unlock()
	}
}

// run sends until the context ends.
func (d *destination) run(ctx context.Context) {
	defer close(d.done)
	defer d.sender.Close()
	periodic, _ := d.sender.(Periodic)
	var (
		failures int
		wait     time.Duration // after the last failure
		retry    time.Time
		next     = d.clk.Now() // of what is periodic
		regular  = periodic != nil || d.running
	)
	for ctx.Err() == nil {
		now := d.clk.Now()
		d.mu.Lock()
		silent, soon := d.state == StateSilent, d.now
		d.now = false
		missed := d.missed && !silent && len(d.items) == 0
		d.mu.Unlock()
		if failures > 0 && !soon && now.Before(retry) {
			d.sleep(ctx, retry.Sub(now))
			continue
		}
		if missed {
			d.load()
		}
		batch := d.take(silent)
		due := regular && (silent || !now.Before(next))
		if len(batch) == 0 && !due {
			if silent {
				d.forget()
				failures = 0
				continue
			}
			d.mu.Lock()
			if len(d.items) == 0 {
				d.full = false
			}
			d.mu.Unlock()
			left := time.Duration(-1)
			if regular {
				left = next.Sub(now)
			}
			d.sleep(ctx, left)
			continue
		}
		err := d.send(ctx, batch, failures+1)
		if due && (err == nil || len(batch) == 0 || outcome(err) == alerts.Refused) {
			next = now.Add(Every)
			if again := d.period(ctx, periodic); again != nil && outcome(again) == alerts.Failed {
				err, next = again, now // with the next attempt
			} else if err == nil {
				err = again
			}
		}
		if ctx.Err() != nil {
			if err == nil {
				batch = nil
			}
			d.stopped(batch) // it is not a failure of the destination
			return
		}
		if err == nil || outcome(err) == alerts.Refused {
			failures = 0
			d.answered(err)
			continue
		}
		failures++
		wait = after(failures)
		retry = d.clk.Now().Add(wait)
		d.failed(err, batch, failures)
	}
	d.stopped(nil)
}

// errStopped is of an attempt that a stop of the collector cut.
var errStopped = errors.New("the collector stopped before the answer")

// stopped tells the engine what could have arrived without an answer, for the
// next start.
func (d *destination) stopped(batch []flight) {
	d.mu.Lock()
	var results []alerts.Delivery
	add := func(id string, it *item, n *alerts.Notice) {
		if it.tried > 0 && !d.asked[id] {
			d.asked[id] = true
			results = append(results, d.delivery(n, alerts.Failed, it.tried, errStopped))
		}
	}
	for i := range batch {
		add(batch[i].alert, batch[i].it, &batch[i].n)
	}
	for _, id := range d.queue {
		add(id, d.items[id], &d.items[id].n)
	}
	d.mu.Unlock()
	if len(results) > 0 {
		d.h.result(results)
	}
}

// after returns how long to wait after some failures: 1 s, 2 s, and then from
// 5 s to 5 min.
func after(failures int) time.Duration {
	if failures < Attempts {
		return firstWait << (failures - 1)
	}
	return min(leastWait<<min(failures-Attempts, 10), mostWait)
}

func (d *destination) sleep(ctx context.Context, left time.Duration) {
	var c <-chan time.Time
	if left >= 0 {
		t := d.clk.NewTimer(left)
		defer t.Stop()
		c = t.C()
	}
	select {
	case <-ctx.Done():
	case <-d.wake:
	case <-c:
	}
}

// flight is a notice of the message that is being sent.
type flight struct {
	alert string
	it    *item
	n     alerts.Notice // as it was sent
}

// take picks the notices of the next message. One that was silent is asked
// with those of the present state.
func (d *destination) take(silent bool) (out []flight) {
	var list []alerts.Notice
	if silent {
		list = d.h.engine.Present(d.name)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if silent {
		for i := range list[:min(len(list), MaxBatch)] {
			it := &item{n: list[i], tried: Attempts}
			d.flying[list[i].Alert.ID] = it
			out = append(out, flight{list[i].Alert.ID, it, list[i]})
		}
		return out
	}
	for _, id := range d.queue[:min(len(d.queue), MaxBatch)] {
		it := d.items[id]
		it.tried++
		d.flying[id] = &item{n: it.n, tried: it.tried}
		out = append(out, flight{id, it, it.n})
	}
	return out
}

func (d *destination) send(ctx context.Context, batch []flight, attempt int) error {
	if len(batch) == 0 {
		return nil
	}
	m := &Message{Kind: KindAlerts, At: d.clk.Now().UTC(), Notices: make([]alerts.Notice, len(batch))}
	for i := range batch {
		m.Notices[i] = batch[i].n
	}
	m.ID = idOf(d.name, m.Kind, m.At, m.Notices)
	one, cancel := context.WithTimeout(ctx, Timeout)
	err := d.sender.Send(one, m)
	cancel()
	var each Each
	split := errors.As(err, &each) && len(each) == len(batch)
	var results []alerts.Delivery
	var worst error
	d.mu.Lock()
	clear(d.flying)
	for i, f := range batch {
		e := err
		if split {
			e = each[i]
		}
		if e != nil && (worst == nil || outcome(worst) == alerts.Refused) {
			worst = e
		}
		what := outcome(e)
		if what == alerts.Failed {
			continue // it waits, or the state changes to silent
		}
		if it := d.items[f.alert]; it == f.it {
			if it.n.Change == f.n.Change && it.n.Event == f.n.Event {
				d.remove(f.alert)
			} else {
				it.tried = 0 // another change came meanwhile
			}
		}
		results = append(results, d.delivery(&f.n, what, attempt, e))
	}
	d.mu.Unlock()
	if ctx.Err() == nil && len(results) > 0 {
		d.h.result(results)
	}
	return worst
}

func (d *destination) delivery(n *alerts.Notice, what string, attempts int, err error) alerts.Delivery {
	out := alerts.Delivery{Alert: n.Alert.ID, Severity: n.Alert.Severity, Destination: d.name, Change: n.Change, Event: n.Event, At: d.clk.Now().UTC(), Result: what, Attempts: attempts}
	if err != nil {
		out.Error = Printable(err.Error())
	}
	return out
}

func (d *destination) period(ctx context.Context, p Periodic) (err error) {
	one, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	if d.running {
		m := &Message{Kind: KindRunning, At: d.clk.Now().UTC()}
		m.ID = idOf(d.name, m.Kind, m.At, nil)
		err = d.sender.Send(one, m)
	}
	if p != nil && err == nil {
		err = p.Period(one)
	}
	return err
}

func (d *destination) become(state string) (was string) {
	if was = d.state; was != state {
		d.state, d.since = state, d.clk.Now()
	}
	return was
}

// answered: the destination took the message, or did not want it.
func (d *destination) answered(err error) {
	d.mu.Lock()
	state := StateAnswers
	if err != nil {
		state, d.text, d.textAt = StateRefuses, Printable(err.Error()), d.clk.Now()
	}
	was := d.become(state)
	clear(d.asked)
	if was == StateSilent {
		d.missed = true
		d.awake()
	}
	d.mu.Unlock()
	if was == StateSilent {
		d.h.o.Event(observe.Event{Type: observe.EventAlertDestination, Subject: d.name, Unit: "items", Detail: "answers again"})
	}
}

// failed: it did not answer. After some attempts it is silent, and its queue
// is not needed.
func (d *destination) failed(err error, batch []flight, failures int) {
	text := Printable(err.Error())
	d.mu.Lock()
	d.text, d.textAt = text, d.clk.Now()
	was := d.state
	if failures >= Attempts {
		d.become(StateSilent)
		clear(d.items)
		d.queue, d.missed = nil, true
	}
	var results []alerts.Delivery
	if failures >= Attempts {
		for i := range batch {
			if f := &batch[i]; !d.asked[f.alert] {
				d.asked[f.alert] = true
				results = append(results, d.delivery(&f.n, alerts.Failed, f.it.tried, err))
			}
		}
	}
	d.mu.Unlock()
	if failures == Attempts && was != StateSilent {
		d.h.o.Event(observe.Event{Type: observe.EventAlertDestination, Subject: d.name, Value: float64(failures), Threshold: Attempts, Unit: "items", Detail: "does not answer: " + text})
	}
	if len(results) > 0 {
		d.h.result(results)
	}
}

// forget: it was silent, and there is nothing to ask it with any more.
func (d *destination) forget() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.become(StateUnknown)
	d.missed = true
	d.gen++
}
