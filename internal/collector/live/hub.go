// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package live

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// EventType is data-model.md `Live event.type`.
type EventType string

// Live event types (contracts/live-events.md).
const (
	CallStarted     EventType = "call_started"
	HopAdded        EventType = "hop_added"
	CountersUpdated EventType = "counters_updated"
	CallClosed      EventType = "call_closed"
	CallLinked      EventType = "call_linked"
	Gap             EventType = "gap"
)

// EventTypes lists every type.
var EventTypes = []EventType{CallStarted, HopAdded, CountersUpdated, CallClosed, CallLinked, Gap}

// ParseEventType accepts only the values of data-model.md.
func ParseEventType(s string) (EventType, error) {
	for _, t := range EventTypes {
		if string(t) == s {
			return t, nil
		}
	}
	return "", fmt.Errorf("%q is not a live event type", s)
}

// State is data-model.md `Active call.state`.
type State string

// Call states.
const (
	Trying      State = "trying"
	Early       State = "early"
	Confirmed   State = "confirmed"
	Terminating State = "terminating"
	Failed      State = "failed"
	Closed      State = "closed"
)

// IndexRow is a live index entry; its field names are those of the 004
// search API (contracts/live-events.md "Index row").
type IndexRow struct {
	CallUUID string         `json:"call_uuid"`
	CallID   string         `json:"call_id"`
	State    State          `json:"state"`
	Partial  bool           `json:"partial"`
	Caller   string         `json:"caller"`
	Callee   string         `json:"callee"`
	FromURI  string         `json:"from_uri"`
	ToURI    string         `json:"to_uri"`
	NodeIDs  []string       `json:"node_ids"`
	Src      netip.AddrPort `json:"src"`
	Dst      netip.AddrPort `json:"dst"`
	FirstAt  time.Time      `json:"first_at"`
	Hops     int            `json:"hops"`
	Flows    int            `json:"flows"`
}

// HopSummary is one hop of a hop_added event.
type HopSummary struct {
	Seq         uint32    `json:"seq"`
	Node        string    `json:"node"`
	CorrectedAt time.Time `json:"corrected_at"`
	Line        string    `json:"line"` // "INVITE sip:…" or "180 Ringing"
}

// Event is one live event.
type Event struct {
	Type     EventType      `json:"type"`
	CallUUID string         `json:"call_uuid,omitempty"`
	NodeIDs  []string       `json:"node_ids,omitempty"`
	Trunk    string         `json:"trunk"` // filled by 006/008 mapping; empty in 002
	Row      *IndexRow      `json:"row,omitempty"`
	Hops     []HopSummary   `json:"hops,omitempty"`
	Counters map[string]any `json:"counters,omitempty"`
	Reason   string         `json:"reason,omitempty"` // call_closed
	Lost     uint64         `json:"lost,omitempty"`   // gap
	At       time.Time      `json:"at"`
	// CaptureNS is the capture time (collector clock) of the newest data in
	// the event, for collector_live_event_delay_seconds.
	CaptureNS int64 `json:"-"`
}

// Filter selects calls (contracts/live-events.md).
type Filter struct {
	Text    string
	NodeIDs []string
	Addr    netip.Prefix
	States  []State
	Partial *bool
}

// Match reports whether a row passes the filter.
func (f *Filter) Match(r *IndexRow) bool {
	if r == nil {
		return f.Text == "" && len(f.NodeIDs) == 0 && !f.Addr.IsValid() && len(f.States) == 0 && f.Partial == nil
	}
	if f.Text != "" {
		t := strings.ToLower(f.Text)
		found := false
		for _, s := range [...]string{r.CallID, r.Caller, r.Callee, r.FromURI, r.ToURI} {
			if strings.Contains(strings.ToLower(s), t) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if len(f.NodeIDs) > 0 && !slices.ContainsFunc(r.NodeIDs, func(n string) bool { return slices.Contains(f.NodeIDs, n) }) {
		return false
	}
	if f.Addr.IsValid() && !f.Addr.Contains(r.Src.Addr()) && !f.Addr.Contains(r.Dst.Addr()) {
		return false
	}
	if len(f.States) > 0 && !slices.Contains(f.States, r.State) {
		return false
	}
	if f.Partial != nil && *f.Partial != r.Partial {
		return false
	}
	return true
}

// Scope is supplied by 008 and evaluated in the hub, so out-of-scope
// calls never leave it.
type Scope func(e *Event) bool

// Subscription receives the events of one subscriber.
type Subscription struct {
	C <-chan Event

	c      chan Event
	filter Filter
	scope  Scope
	hub    *Hub
	mu     sync.Mutex
	lost   uint64
	closed bool
}

// Close ends the subscription.
func (s *Subscription) Close() { s.hub.remove(s) }

// Hub fans live events out to subscribers with bounded rings (R-12).
type Hub struct {
	mu      sync.RWMutex
	subs    map[*Subscription]struct{}
	max     int
	ring    int
	index   *Index
	reg     *metrics.Registry
	nowFunc func() time.Time
}

// NewHub returns a hub for at most maxSubs subscribers with rings of ring
// events. index answers Query; reg may be nil.
func NewHub(maxSubs, ring int, index *Index, reg *metrics.Registry, now func() time.Time) *Hub {
	return &Hub{subs: map[*Subscription]struct{}{}, max: maxSubs, ring: ring, index: index, reg: reg, nowFunc: now}
}

// SetLimits applies new limits (SIGHUP); existing rings keep their size.
func (h *Hub) SetLimits(maxSubs, ring int) {
	h.mu.Lock()
	h.max, h.ring = maxSubs, ring
	h.mu.Unlock()
}

// Subscribe adds a subscriber (AZ-1163 beyond the limit).
func (h *Hub) Subscribe(f Filter, s Scope) (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) >= h.max {
		return nil, errcode.New(errcode.CollectorLiveSubsLimit, h.max)
	}
	c := make(chan Event, h.ring)
	sub := &Subscription{C: c, c: c, filter: f, scope: s, hub: h}
	h.subs[sub] = struct{}{}
	h.gauge()
	return sub, nil
}

func (h *Hub) remove(s *Subscription) {
	h.mu.Lock()
	if _, ok := h.subs[s]; ok {
		delete(h.subs, s)
		s.mu.Lock()
		s.closed = true
		close(s.c)
		s.mu.Unlock()
	}
	h.gauge()
	h.mu.Unlock()
}

func (h *Hub) gauge() {
	if h.reg != nil {
		h.reg.Gauge("collector_live_subscribers").Set(float64(len(h.subs)))
	}
}

// Subscribers returns the number of subscribers.
func (h *Hub) Subscribers() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs)
}

// Publish delivers e to every subscriber whose filter and scope accept it.
// It never blocks: a full ring loses its oldest event, and the subscriber
// receives a gap event with the number lost before its next event.
func (h *Hub) Publish(e Event) {
	if e.At.IsZero() {
		e.At = h.nowFunc()
	}
	if h.reg != nil && e.CaptureNS > 0 {
		h.reg.Histogram("collector_live_event_delay_seconds").Observe(e.At.Sub(time.Unix(0, e.CaptureNS)).Seconds())
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for s := range h.subs {
		if !s.filter.Match(e.Row) || (s.scope != nil && !s.scope(&e)) {
			continue
		}
		s.deliver(e)
	}
}

func (s *Subscription) deliver(e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if s.lost > 0 {
		lost := s.lost
		s.lost = 0
		if !s.push(Event{Type: Gap, Lost: lost, At: e.At}) {
			s.lost += lost
		}
	}
	if !s.push(e) {
		s.lost++
	}
}

// push sends e, dropping the oldest event when the ring is full. It
// returns false only when e itself could not be placed.
func (s *Subscription) push(e Event) bool {
	select {
	case s.c <- e:
		return true
	default:
	}
	select {
	case old := <-s.c:
		if old.Type == Gap {
			s.lost += old.Lost
		} else {
			s.lost++
		}
	default:
	}
	select {
	case s.c <- e:
		return true
	default:
		return false
	}
}

// Query answers a live query from the index (limit ≤ MaxRows).
func (h *Hub) Query(f Filter, s Scope, limit int) ([]IndexRow, bool) {
	return h.index.Query(f, s, limit)
}
