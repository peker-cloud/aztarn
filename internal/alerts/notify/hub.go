// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// Engine is what the destinations ask: alerts.Engine.
type Engine interface {
	Result(list []alerts.Delivery)
	Present(destination string) []alerts.Notice
}

// Options are what a Hub needs.
type Options struct {
	Clock clock.Clock
	Event func(observe.Event)
	// Delivered and Dropped count, for the metrics; nil: nobody does.
	Delivered func(destination, result string)
	Dropped   func(destination string)
}

func (o *Options) dropped(to string) {
	if o.Dropped != nil {
		o.Dropped(to)
	}
}

// Spec is one destination of the configuration.
type Spec struct {
	Name    string
	Key     string // the same while nothing about it changes
	Running bool
	// New makes its Sender.
	New func() Sender
}

// Hub has the destinations. It implements alerts.Notifier.
type Hub struct {
	o      Options
	engine Engine
	ctx    context.Context
	cancel context.CancelFunc

	mu   sync.RWMutex
	list map[string]*destination
	keys map[string]string

	tests struct {
		sync.Mutex
		busy bool
		at   []time.Time // of those of the last minute
	}
}

// New returns a hub without destinations.
func New(o Options) *Hub {
	if o.Event == nil {
		o.Event = func(observe.Event) {}
	}
	h := &Hub{o: o, list: map[string]*destination{}, keys: map[string]string{}}
	h.ctx, h.cancel = context.WithCancel(context.Background())
	return h
}

// Attach gives the engine, before Configure.
func (h *Hub) Attach(e Engine) { h.engine = e }

// Configure changes the destinations. Those that are the same go on.
func (h *Hub) Configure(list []Spec) {
	var old, begin []*destination
	h.mu.Lock()
	for name, d := range h.list {
		if i := slices.IndexFunc(list, func(s Spec) bool { return s.Name == name }); i < 0 || list[i].Key != h.keys[name] {
			old = append(old, d)
			delete(h.list, name)
			delete(h.keys, name)
		}
	}
	for _, s := range list {
		if h.list[s.Name] == nil {
			d := newDestination(h, s.Name, s.New(), s.Running)
			h.list[s.Name], h.keys[s.Name] = d, s.Key
			begin = append(begin, d)
		}
	}
	h.mu.Unlock()
	for _, d := range begin {
		var ctx context.Context
		ctx, d.stop = context.WithCancel(h.ctx)
		go d.run(ctx)
	}
	for _, d := range old {
		d.stop()
	}
	for _, d := range old {
		<-d.done
	}
}

// Close stops every destination. What was not sent is in the state of the
// engine.
func (h *Hub) Close() {
	h.cancel()
	h.Configure(nil)
}

func (h *Hub) get(name string) *destination {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.list[name]
}

// Has implements alerts.Notifier.
func (h *Hub) Has(name string) bool { return h.get(name) != nil }

// Notify implements alerts.Notifier.
func (h *Hub) Notify(name, alert string, n *alerts.Notice) {
	if d := h.get(name); d != nil {
		d.notify(alert, n)
	}
}

// Drop implements alerts.Notifier.
func (h *Hub) Drop(name, alert string) bool {
	d := h.get(name)
	return d != nil && d.drop(alert)
}

func (h *Hub) result(list []alerts.Delivery) {
	if h.o.Delivered != nil {
		for i := range list {
			h.o.Delivered(list[i].Destination, list[i].Result)
		}
	}
	h.engine.Result(list)
}

// Status lists the destinations by name.
func (h *Hub) Status() (out []Status) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, d := range h.list {
		out = append(out, d.status())
	}
	slices.SortFunc(out, func(a, b Status) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// testsPerMinute bounds the tests, of all destinations (data-model.md Bounds).
const testsPerMinute = 10

// begin takes the place of a test: one goes at a time.
func (h *Hub) begin() bool {
	now := h.o.Clock.Now()
	h.tests.Lock()
	defer h.tests.Unlock()
	h.tests.at = slices.DeleteFunc(h.tests.at, func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	if h.tests.busy || len(h.tests.at) >= testsPerMinute {
		return false
	}
	h.tests.busy, h.tests.at = true, append(h.tests.at, now)
	return true
}

func (h *Hub) end() {
	h.tests.Lock()
	h.tests.busy = false
	h.tests.Unlock()
}

// Tested is the result of a test.
type Tested struct {
	Delivered bool
	Error     string
	Took      time.Duration
}

// Test sends one now, beside the queue. Its error is AZ-1805 without such a
// destination and AZ-1809 when it has to wait; one that does not arrive is a
// result. Nothing is sent when record, which writes who asked, fails.
func (h *Hub) Test(ctx context.Context, name string, record func() error) (out Tested, err error) {
	d := h.get(name)
	if d == nil {
		return Tested{}, errcode.New(errcode.AlertNotFound)
	}
	if !h.begin() {
		return Tested{}, errcode.New(errcode.AlertBusy)
	}
	defer h.end()
	if err := record(); err != nil {
		return Tested{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	from := time.Now()
	m := &Message{Kind: KindTest, At: h.o.Clock.Now().UTC()}
	m.ID = idOf(name, m.Kind, m.At, nil)
	err = d.sender.Send(ctx, m)
	out.Took = time.Since(from)
	if err != nil {
		out.Error = Printable(err.Error())
		return out, nil
	}
	out.Delivered = true
	d.mu.Lock()
	if d.state == StateUnknown {
		d.become(StateAnswers)
	}
	d.now = true // one that was silent is tried now
	d.mu.Unlock()
	d.awake()
	return out, nil
}
