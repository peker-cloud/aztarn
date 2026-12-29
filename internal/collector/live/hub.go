// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package live

import (
	"fmt"
	"iter"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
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
// search API (contracts/live-events.md "Index row"). It never changes once it
// is in the index: a change of the call makes another one.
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
	Media    Media          `json:"media"`

	TrunkIn  string `json:"trunk_in"` // empty without one
	TrunkOut string `json:"trunk_out"`

	Tenant    string `json:"tenant"` // empty without one
	TenantOut string `json:"tenant_out"`

	Provisional []Provisional `json:"provisional"` // findings so far

	// The digits of both sides as the definitions write them, when they do.
	CallerDigits string `json:"-"`
	CalleeDigits string `json:"-"`

	// Rev counts the rows of the index: the later of two rows of a call
	// has the higher one.
	Rev uint64 `json:"-"`

	values atomic.Pointer[query.Values]
}

// Places are where the call was, for the limits of who asks.
func (r *IndexRow) Places() access.Places {
	return access.Places{Tenants: [2]string{r.Tenant, r.TenantOut}, Trunks: [2]string{r.TrunkIn, r.TrunkOut}, Nodes: r.NodeIDs}
}

// Media are the RTP totals of each direction, as a stored call has them.
type Media struct {
	FromCaller *Totals `json:"from_caller"` // nil while the direction is not known
	FromCallee *Totals `json:"from_callee"`
}

// Same tells whether both have the same totals.
func (m Media) Same(o Media) bool {
	return m.FromCaller.same(o.FromCaller) && m.FromCallee.same(o.FromCallee)
}

// Totals are those of the node that saw most of a direction.
type Totals struct {
	Packets uint64 `json:"packets"`
	Lost    uint64 `json:"lost"`
}

func (t *Totals) same(o *Totals) bool {
	return t == o || t != nil && o != nil && *t == *o
}

// Values are the row as the search language sees it. They are made once
// for every subscriber and query.
func (r *IndexRow) Values() *query.Values {
	if v := r.values.Load(); v != nil {
		return v
	}
	v := &query.Values{Call: r.CallUUID, From: query.NewParty(r.Caller), To: query.NewParty(r.Callee), CallID: &r.CallID, Nodes: r.NodeIDs, Partial: &r.Partial, State: new(string(r.State))}
	if r.CallerDigits != "" {
		v.From.Digits = &r.CallerDigits
	}
	if r.CalleeDigits != "" {
		v.To.Digits = &r.CalleeDigits
	}
	if r.TrunkIn != "" {
		v.TrunkIn = &r.TrunkIn
	}
	if r.TrunkOut != "" {
		v.TrunkOut = &r.TrunkOut
	}
	if r.Tenant != "" {
		v.Tenant = &r.Tenant
	}
	if r.TenantOut != "" {
		v.TenantOut = &r.TenantOut
	}
	if r.Src.IsValid() {
		v.Src = &r.Src
	}
	if r.Dst.IsValid() {
		v.Dst = &r.Dst
	}
	for i := range r.Provisional {
		p := &r.Provisional[i]
		if !slices.Contains(v.Findings, p.Rule) {
			v.Findings = append(v.Findings, p.Rule)
		}
		if n := slices.Index(query.Severities, p.Severity) + 1; n > 0 && p.SuppressedBy == "" && (v.Severity == nil || n > *v.Severity) {
			v.Severity = &n
		}
	}
	r.values.Store(v)
	return v
}

// Same tells whether a subscriber would see no difference between two rows
// of a call.
func (r *IndexRow) Same(o *IndexRow) bool {
	return r.State == o.State && r.Partial == o.Partial && r.Caller == o.Caller && r.Callee == o.Callee && r.FromURI == o.FromURI && r.ToURI == o.ToURI &&
		r.Src == o.Src && r.Dst == o.Dst && r.FirstAt.Equal(o.FirstAt) && r.Hops == o.Hops && r.Flows == o.Flows && r.Media.Same(o.Media) && slices.Equal(r.NodeIDs, o.NodeIDs) &&
		r.TrunkIn == o.TrunkIn && r.TrunkOut == o.TrunkOut && r.Tenant == o.Tenant && r.TenantOut == o.TenantOut && r.CallerDigits == o.CallerDigits && r.CalleeDigits == o.CalleeDigits &&
		slices.EqualFunc(r.Provisional, o.Provisional, Provisional.Same)
}

// matches tells whether somebody who asked q within a scope sees the row.
// Every row matches a nil query.
func (r *IndexRow) matches(q *query.Query, s *access.Scope) bool {
	return r != nil && s.Allows(r.Places()) && (q == nil || q.MatchWithin(r.Values(), s))
}

// HopSummary is one hop of a hop_added event.
type HopSummary struct {
	Seq         uint32    `json:"seq"`
	Node        string    `json:"node"`
	CorrectedAt time.Time `json:"corrected_at"`
	Line        string    `json:"line"`             // "INVITE sip:…" or "180 Ringing"
	Method      string    `json:"method,omitempty"` // of a request
	Status      int       `json:"status,omitempty"` // of a response
}

// Counters are those of the media of a call.
type Counters struct {
	Flows       int    `json:"flows"`
	Packets     uint64 `json:"packets"`
	Lost        uint64 `json:"lost"`
	RTCPReports int    `json:"rtcp_reports"`
}

// Linked is a link of the call with another one, as it is now.
type Linked struct {
	Other      string        `json:"other"`      // call_uuid
	Method     string        `json:"method"`     // the most certain that found it
	Kind       string        `json:"kind"`       // deterministic or probable
	Confidence int           `json:"confidence"` // percent; 0 when it is not probable
	State      string        `json:"state"`      // automatic, confirmed, rejected or withdrawn
	Places     access.Places `json:"-"`          // of the other call
}

// Event is one live event. Every subscriber shares it, so nobody changes it.
type Event struct {
	Type     EventType    `json:"type"`
	CallUUID string       `json:"call_uuid,omitempty"`
	NodeIDs  []string     `json:"node_ids,omitempty"`
	Trunk    string       `json:"trunk"` // the incoming one; empty without it
	Row      *IndexRow    `json:"row,omitempty"`
	Hops     []HopSummary `json:"hops,omitempty"`
	Counters *Counters    `json:"counters,omitempty"`
	Reason   string       `json:"reason,omitempty"` // call_closed
	Linked   *Linked      `json:"linked,omitempty"` // call_linked
	Lost     uint64       `json:"lost,omitempty"`   // gap
	At       time.Time    `json:"at"`
	// CaptureNS is the capture time (collector clock) of the newest data in
	// the event, for collector_live_event_delay_seconds.
	CaptureNS int64 `json:"-"`
	// Prev is the row before the change; nil for a new call.
	Prev *IndexRow `json:"-"`
	// Seq counts the events of the hub.
	Seq uint64 `json:"-"`

	encode  sync.Once
	encoded []byte
}

// Encoded returns what make returns for the event. It runs once, however
// many subscribers send the event.
func (e *Event) Encoded(make func(*Event) []byte) []byte {
	e.encode.Do(func() { e.encoded = make(e) })
	return e.encoded
}

// Delivery is an event as one subscriber gets it.
type Delivery struct {
	*Event
	// Left: the call goes on, but its new row no longer matches.
	Left bool
}

// Subscription receives the events of one subscriber.
type Subscription struct {
	C <-chan Delivery

	c      chan Delivery
	query  *query.Query
	scope  access.Scope
	groups []*query.Legs // of the query
	hub    *Hub
	mu     sync.Mutex
	lost   uint64
	closed bool

	groupMu sync.Mutex // while groups are looked at again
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
	seq     atomic.Uint64
	legs    Legs // nil without them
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

// Subscribe adds a subscriber to the calls that q finds within a scope, or to
// all of them when q is nil (AZ-1163 beyond the limit).
func (h *Hub) Subscribe(q *query.Query, s access.Scope) (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) >= h.max {
		return nil, errcode.New(errcode.CollectorLiveSubsLimit, h.max)
	}
	c := make(chan Delivery, h.ring)
	sub := &Subscription{C: c, c: c, query: q, scope: s, hub: h}
	if q != nil {
		sub.groups = q.Legs()
	}
	h.subs[sub] = struct{}{}
	for _, l := range sub.groups { // a link can have come since the query was resolved
		now, _ := h.reached(l, false)
		l.Set(now)
	}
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

// Seq returns the number of the latest event.
func (h *Hub) Seq() uint64 { return h.seq.Load() }

// Publish delivers e to every subscriber whose query and scope accept the
// row of the call after the change or before it: with only the row before,
// the call left (research 004 R-15). It never blocks: a full ring loses its oldest event, and the subscriber
// receives a gap event with the number lost once there is room, or asks for
// it with Lost.
func (h *Hub) Publish(e *Event) {
	if e.At.IsZero() {
		e.At = h.nowFunc()
	}
	if h.reg != nil && e.CaptureNS > 0 {
		h.reg.Histogram("collector_live_event_delay_seconds").Observe(e.At.Sub(time.Unix(0, e.CaptureNS)).Seconds())
	}
	e.Seq = h.seq.Add(1)
	h.mu.RLock()
	defer h.mu.RUnlock()
	for s := range h.subs {
		if e.Linked != nil && len(s.groups) > 0 {
			h.follow(s, e)
		}
		if e.Linked != nil && !s.scope.Allows(e.Linked.Places) {
			continue // who may not see the other leg does not know of the link
		}
		is := e.Row.matches(s.query, &s.scope)
		if is || e.Prev.matches(s.query, &s.scope) {
			s.deliver(Delivery{Event: e, Left: !is && e.Type != CallClosed})
		}
	}
}

func (s *Subscription) deliver(e Delivery) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || cap(s.c) == 0 {
		return
	}
	// A gap takes a place only when it costs no other event.
	if s.lost > 0 && len(s.c)+2 <= cap(s.c) {
		s.c <- Delivery{Event: &Event{Type: Gap, Lost: s.lost, At: e.At}}
		s.lost = 0
	}
	for {
		select {
		case s.c <- e:
			return
		default:
		}
		select {
		case old := <-s.c:
			if old.Type == Gap {
				s.lost += old.Lost
			} else {
				s.lost++
			}
		default: // the reader took it
		}
	}
}

// Lost returns how many events the subscriber lost and was not told about
// with a gap event. They came before those that wait in C.
func (s *Subscription) Lost() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.lost
	s.lost = 0
	return n
}

// Query answers a live query from the index (limit ≤ MaxRows).
func (h *Hub) Query(q *query.Query, s access.Scope, limit int) ([]*IndexRow, bool) {
	return h.index.Query(q, s, limit)
}

// Rows is Index.Rows.
func (h *Hub) Rows(s access.Scope) iter.Seq[*IndexRow] { return h.index.Rows(s) }

// Current returns every active call that matches, the newest first.
func (h *Hub) Current(q *query.Query, s access.Scope) []*IndexRow { return h.index.current(q, s) }
