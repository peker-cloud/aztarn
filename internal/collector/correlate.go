// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// correlator runs the correlation of legs beside the shards, which never
// wait for it. What it finds goes to the write queue after the call itself.
type correlator struct {
	rt     *Runtime
	engine *correlation.Engine
	queue  *correlation.Queue

	platforms platforms
	pairs     chan *correlation.Wait // to look for in the storage

	idsMu sync.Mutex
	ids   storage.Sequence

	// reviews keeps what reads a stored link and writes it again from doing so
	// beside a review.
	reviews sync.Mutex

	// aside are the values whose stored links have to be withdrawn.
	aside      chan correlation.Value
	pending    atomic.Pointer[int64] // links that wait for a review; nil until they are counted
	lastMemory time.Time             // when the limit of memory was told last
}

const (
	// maxAside bounds the values that wait for the storage.
	maxAside = 1024
	// repeatMemoryEvent is how often the limit of memory is told. The metric
	// counts each leg.
	repeatMemoryEvent = time.Hour
	// withdrawEvery is how long a withdrawal waits for the storage to work
	// again, and withdrawTries how many times.
	withdrawEvery = 10 * time.Second
	withdrawTries = 360
	// The links that wait for a review are counted pendingEvery, those found
	// in the last pendingFor.
	pendingEvery   = 5 * time.Minute
	pendingFor     = 24 * time.Hour
	pendingTimeout = 10 * time.Second
)

func (rt *Runtime) newCorrelator() *correlator {
	cfg := rt.Config().Correlation
	c := &correlator{rt: rt, aside: make(chan correlation.Value, maxAside), pairs: make(chan *correlation.Wait, correlation.MaxGiven)}
	c.platforms.c = c
	took := rt.Metrics.Histogram("collector_correlation_seconds")
	c.engine = correlation.NewEngine(correlation.Options{
		Settings: rt.Definitions.Current().Correlation(), Window: cfg.Window.D(), MaxBytes: int64(cfg.MaxBytes),
		Count: func(name string, labels ...string) { rt.Metrics.Counter(name, labels...).Inc() },
		Took:  func(d time.Duration) { took.Observe(d.Seconds()) },
	})
	c.queue = correlation.NewQueue(c.engine, rt.Clock, cfg.Queue)
	rt.Definitions.Watch(func(*definitions.Set) { c.set() })
	return c
}

// set applies the definitions and the configuration in effect.
func (c *correlator) set() {
	cfg := c.rt.Config().Correlation
	c.engine.Set(c.rt.Definitions.Current().Correlation(), cfg.Window.D(), int64(cfg.MaxBytes))
	if !cfg.Enabled {
		c.engine.Reset()
	}
	c.platforms.set()
}

// Summary implements assembly.Correlator.
func (c *correlator) Summary(s assembly.Summary) {
	cfg := c.rt.Config()
	if !cfg.Correlation.Enabled {
		return
	}
	day, _ := DayRule(cfg).DayOf(time.Unix(0, s.Leg.Start).UTC(), s.At)
	s.Leg.Day = int32(day)
	c.queue.Send(&s.Leg)
}

// Outcomes says what each method did with a call until now.
func (c *correlator) Outcomes(id assembly.UUID) []correlation.Outcome {
	if !c.rt.Config().Correlation.Enabled {
		out := make([]correlation.Outcome, len(correlation.Methods))
		for i, m := range correlation.Methods {
			out[i] = correlation.Outcome{Method: m, Result: correlation.NotEvaluated, Reason: correlation.Disabled}
		}
		return out
	}
	return c.engine.Outcomes(correlation.ID(id))
}

// run compares until Close; what it does with the storage ends with ctx.
func (c *correlator) run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { c.withdrawals(ctx) })
	wg.Go(func() { c.countPending(ctx) })
	wg.Go(func() { c.platforms.run(ctx) })
	wg.Go(func() { c.searchPairs(ctx) })
	c.queue.Run(c.changed)
	c.gauges()
	wg.Wait()
}

func (c *correlator) gauges() {
	s := c.engine.Stats()
	c.rt.Metrics.Gauge("collector_correlation_legs").Set(float64(s.Legs))
	c.rt.Metrics.Gauge("collector_correlation_bytes").Set(float64(s.Bytes))
	c.rt.Metrics.Gauge("collector_correlation_values_set_aside").Set(float64(s.SetAside))
	c.platforms.gauges(c.rt.Clock.Now())
}

// status is what the commands, the API and the pages show.
func (c *correlator) status() statusview.CorrelationStatus {
	s, cfg := c.engine.Stats(), c.rt.Config().Correlation
	out := statusview.CorrelationStatus{
		Enabled: cfg.Enabled, Legs: s.Legs, MemoryBytes: s.Bytes, MaxBytes: int64(cfg.MaxBytes), Queue: c.queue.Len(),
		Links: map[string]uint64{}, Pending: c.pending.Load(), SetAside: s.SetAside, Sources: c.platforms.status(),
	}
	for _, m := range correlation.Methods {
		if n := c.rt.Metrics.Counter("collector_links_total", string(m)).Value(); n > 0 {
			out.Links[string(m)] = n
		}
	}
	return out
}

// countPending counts the probable links that nobody reviewed, apart from
// who asks for the state: the storage could be slow.
func (c *correlator) countPending(ctx context.Context) {
	if c.rt.store == nil {
		return
	}
	for {
		now := c.rt.Clock.Now()
		n, err := c.rt.store.CountLinks(ctx, storage.LinkRange{From: now.Add(-pendingFor), To: now.Add(time.Minute), State: string(correlation.Automatic)}, pendingTimeout)
		if err == nil {
			c.pending.Store(&n)
			c.rt.Metrics.Gauge("collector_links_pending").Set(float64(n))
		} else if ctx.Err() == nil {
			c.rt.Log.Debug("links that wait for a review not counted", "error", err)
		}
		t := c.rt.Clock.NewTimer(pendingEvery)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C():
		}
	}
}

// ValuesSetAside implements api.Collector.
func (rt *Runtime) ValuesSetAside() []correlation.Value { return rt.correlator.engine.SetAside() }

// CorrelationStatus implements api.Collector.
func (rt *Runtime) CorrelationStatus() statusview.CorrelationStatus { return rt.correlator.status() }

func (c *correlator) changed(list []correlation.Change) {
	now := c.rt.Clock.Now()
	for i := range list {
		x := &list[i]
		switch x.Kind {
		case correlation.Row:
			r := c.row(&x.Link, x.Side, now)
			// Somebody could have reviewed it since, with an earlier identifier.
			if l, ok := c.engine.Reviewed(x.Link.A.ID, x.Link.B.ID); ok && l.State != x.Link.State {
				id := r.ID
				r = c.row(&l, x.Side, now)
				r.ID = id
			}
			c.rt.Queue.Push(r)
		case correlation.SetAside:
			// Neither the value nor a number: this goes to the log.
			c.rt.Events.Add(observe.Event{Type: observe.EventValueSetAside, Subject: x.Value.Name, Value: 1, Unit: "items", Reason: x.Value.Reason})
			select {
			case c.aside <- x.Value:
			default:
				c.rt.Metrics.Counter("collector_correlation_dropped_total", "withdrawal").Inc()
			}
		case correlation.Memory:
			if c.lastMemory.IsZero() || now.Sub(c.lastMemory) >= repeatMemoryEvent {
				c.lastMemory = now
				limit := float64(c.rt.Config().Correlation.MaxBytes)
				c.rt.Events.Add(observe.Event{Type: observe.EventCorrelationMemory, Subject: "correlation.max_bytes", Value: limit, Threshold: limit, Unit: "bytes"})
			}
		case correlation.Found, correlation.Gone:
			c.tell(x)
		}
	}
}

// tell says a new or withdrawn link to whoever follows one of its legs. What
// is stored is read when a call is opened.
func (c *correlator) tell(x *correlation.Change) {
	l := &x.Link
	for i, r := range []correlation.Ref{l.A, l.B} {
		row, _, ok := c.rt.Index.Find(r.ID.String())
		if !ok || len(x.Places[1-i].Nodes) == 0 {
			continue
		}
		c.rt.Hub.Publish(&live.Event{Type: live.CallLinked, CallUUID: row.CallUUID, NodeIDs: row.NodeIDs, Trunk: row.TrunkIn, Row: row, Prev: row, Linked: &live.Linked{
			Other: l.Other(r.ID).ID.String(), Method: string(l.Method()), Kind: l.Method().Kind(), Confidence: l.Confidence, State: string(l.State), Places: x.Places[1-i],
		}})
	}
}

// nextID returns an identifier over every one before it, also those of the
// links that a person reviewed.
func (c *correlator) nextID(now time.Time) writeq.UUID {
	c.idsMu.Lock()
	defer c.idsMu.Unlock()
	return c.ids.Next(now)
}

func callRef(r correlation.Ref) storage.CallRef {
	return storage.CallRef{UUID: writeq.UUID(r.ID), Day: storage.Date(r.Day)}
}

// row is a side of a link as it is stored.
func (c *correlator) row(l *correlation.Link, side int, now time.Time) *storage.Link {
	a, b := l.A, l.B
	if side == 1 {
		a, b = b, a
	}
	out := &storage.Link{
		ID: c.nextID(now), Call: callRef(a), Other: callRef(b), First: side == 0, Method: string(l.Method()), Kind: l.Method().Kind(),
		Confidence: l.Confidence, Transfer: l.Transfer, State: string(l.State), Evidence: l.EvidenceJSON(), FoundAt: l.FoundAt, At: now,
	}
	if r := l.Review; r != nil {
		out.ByID, out.ByName, out.Note, out.At = r.ByID, r.ByName, r.Note, r.At
	}
	return out
}

// ReviewLink implements api.Collector: it stores a link with the state that a
// person gave it. l is what they saw, and evidence that the memory has now
// counts over it.
func (rt *Runtime) ReviewLink(ctx context.Context, l correlation.Link) error {
	c := rt.correlator
	if rt.store == nil {
		return storage.ErrUnavailable
	}
	c.reviews.Lock()
	defer c.reviews.Unlock()
	before, known := c.engine.Reviewed(l.A.ID, l.B.ID)
	if known {
		// First the memory: a row that it says from now on has the review, and
		// one that it said before has a lower identifier.
		c.engine.Review(l.A.ID, l.B.ID, l.State, l.Review)
		l.Evidence, l.Confidence = before.Evidence, before.Confidence
	}
	now := rt.Clock.Now()
	_, err := rt.store.AddLinks(ctx, []storage.Link{*c.row(&l, 0, now), *c.row(&l, 1, now)})
	if err != nil && known {
		c.engine.Review(l.A.ID, l.B.ID, before.State, before.Review)
	}
	return err
}

var errNotWritten = errors.New("the storage is not writing")

// withdrawals takes back the links of values that were set aside, when only
// the storage has them.
func (c *correlator) withdrawals(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case v := <-c.aside:
			for n := 0; c.rt.store != nil && n < withdrawTries; n++ {
				err := c.withdraw(ctx, &v)
				if err == nil || errors.Is(err, context.Canceled) {
					break
				}
				if n == 0 {
					c.rt.Log.Warn("links of a header value not withdrawn yet", "header", v.Name, "error", err)
				}
				t := c.rt.Clock.NewTimer(withdrawEvery)
				select {
				case <-ctx.Done():
				case <-t.C():
				}
				t.Stop()
			}
		}
	}
}

// withdraw reads the links of the first leg of a value, to which all of them
// go.
func (c *correlator) withdraw(ctx context.Context, v *correlation.Value) error {
	if v.First.ID == (correlation.ID{}) {
		return nil
	}
	if c.rt.Queue.Failing() {
		return errNotWritten // some of the links may still wait there
	}
	c.reviews.Lock()
	defer c.reviews.Unlock()
	first := callRef(v.First)
	found, err := c.rt.store.Links(ctx, []storage.CallRef{first}, 0)
	if err != nil {
		return err
	}
	now := c.rt.Clock.Now()
	for _, l := range found[first.UUID] {
		var ev []correlation.Evidence
		if json.Unmarshal(l.Evidence, &ev) != nil || len(ev) != 1 || ev[0].Method != correlation.ByHeader || ev[0].Name != v.Name || ev[0].Value != v.Text ||
			l.State != string(correlation.Automatic) || c.engine.Known(correlation.ID(l.Call.UUID), correlation.ID(l.Other.UUID)) {
			continue
		}
		l.State = string(correlation.Withdrawn)
		ev[0].Withdrawn = correlation.SharedValue
		l.Evidence = (&correlation.Link{Evidence: ev}).EvidenceJSON()
		c.push(l, now)
		c.rt.Metrics.Counter("collector_links_withdrawn_total", string(correlation.ByHeader)).Inc()
	}
	return nil
}
