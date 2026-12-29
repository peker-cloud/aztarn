// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package live

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
)

var t0 = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

func now() time.Time { return t0 }

func row(uuid, node string) *IndexRow {
	return &IndexRow{CallUUID: uuid, CallID: uuid + "@example.com", State: Trying, NodeIDs: []string{node}, FirstAt: t0}
}

// Requirements: 002/FR-018
func TestEventTypeEnum(t *testing.T) {
	for _, s := range []string{"call_started", "hop_added", "counters_updated", "call_closed", "call_linked", "gap"} {
		if _, err := ParseEventType(s); err != nil {
			t.Error(err)
		}
	}
	if _, err := ParseEventType("alert"); err == nil {
		t.Error("unknown type accepted")
	}
}

func parse(t *testing.T, text string) *query.Query {
	t.Helper()
	q, err := query.Parse(text, query.Live)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func only(t *testing.T, nodes ...string) access.Scope {
	t.Helper()
	s, err := access.Nodes(nodes...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Requirements: 002/FR-018, 004/FR-015, 004/FR-035
func TestQueryAndScopeInHub(t *testing.T) {
	h := NewHub(10, 16, NewIndex(1), nil, now)
	onlyA, _ := h.Subscribe(parse(t, "node:node-a"), access.Everything())
	scoped, _ := h.Subscribe(nil, only(t, "node-b"))
	nothing, _ := h.Subscribe(nil, access.Scope{})
	h.Publish(&Event{Type: CallStarted, CallUUID: "c1", Row: row("c1", "node-a")})
	h.Publish(&Event{Type: CallStarted, CallUUID: "c2", Row: row("c2", "node-b")})
	if got := drain(onlyA); len(got) != 1 || got[0].CallUUID != "c1" {
		t.Errorf("query: %v", ids(got))
	}
	if got := drain(scoped); len(got) != 1 || got[0].CallUUID != "c2" {
		t.Errorf("scope: %v", ids(got))
	}
	if got := drain(nothing); len(got) != 0 {
		t.Errorf("the empty scope: %v", ids(got))
	}
}

// Whoever may not see one of the legs does not know of the link.
//
// Requirements: 007/FR-027
func TestLinkOnlyWithinScope(t *testing.T) {
	h := NewHub(10, 16, NewIndex(1), nil, now)
	both, _ := h.Subscribe(nil, only(t, "node-a", "node-b"))
	one, _ := h.Subscribe(nil, only(t, "node-a"))
	other, _ := h.Subscribe(parse(t, "node:node-b"), access.Everything())
	r := row("c1", "node-a")
	h.Publish(&Event{Type: CallLinked, CallUUID: "c1", Row: r, Prev: r, Linked: &Linked{Other: "c2", Method: "header", State: "automatic", Places: access.Places{Nodes: []string{"node-b"}}}})
	if got := drain(both); len(got) != 1 || got[0].Linked.Other != "c2" || got[0].Left {
		t.Errorf("both nodes: %v", ids(got))
	}
	if got := drain(one); len(got) != 0 {
		t.Errorf("one node: %v", ids(got))
	}
	if got := drain(other); len(got) != 0 {
		t.Errorf("another query: %v", ids(got))
	}
}

// A call begins to match, changes, stops matching and closes; and a node
// that arrives later brings it into a scope.
//
// Requirements: 004/FR-015, 004/FR-035
func TestCallThatBeginsAndStopsMatching(t *testing.T) {
	h := NewHub(10, 16, NewIndex(1), nil, now)
	early, _ := h.Subscribe(parse(t, "state:early"), access.Everything())
	late, _ := h.Subscribe(nil, only(t, "node-b"))
	var prev *IndexRow
	step := func(typ EventType, state State, nodes ...string) {
		r := row("c", "")
		r.State, r.NodeIDs = state, nodes
		h.Publish(&Event{Type: typ, CallUUID: "c", Row: r, Prev: prev})
		prev = r
	}
	step(CallStarted, Trying, "node-a")
	step(HopAdded, Early, "node-a")
	step(HopAdded, Early, "node-a", "node-b")
	step(HopAdded, Confirmed, "node-a", "node-b")
	step(HopAdded, Terminating, "node-a", "node-b")
	step(CallClosed, Closed, "node-a", "node-b")
	what := func(s *Subscription) string {
		var out []string
		for _, d := range drain(s) {
			out = append(out, string(d.Row.State)+map[bool]string{true: " left"}[d.Left])
		}
		return strings.Join(out, ", ")
	}
	if got := what(early); got != "early, early, confirmed left" {
		t.Errorf("state:early got %s", got)
	}
	if got := what(late); got != "early, confirmed, terminating, closed" {
		t.Errorf("node-b got %s", got)
	}

	// A call that closes while it matches is told, though its last row has
	// another state.
	prev = nil
	step(CallStarted, Early, "node-a")
	step(CallClosed, Closed, "node-a")
	if got := what(early); got != "early, closed" {
		t.Errorf("closed: %s", got)
	}
}

// Requirements: 004/FR-015
func TestEventIsEncodedOnce(t *testing.T) {
	h := NewHub(10, 16, NewIndex(1), nil, now)
	a, _ := h.Subscribe(nil, access.Everything())
	b, _ := h.Subscribe(nil, access.Everything())
	h.Publish(&Event{Type: CallStarted, CallUUID: "c", Row: row("c", "node-a")})
	n := 0
	for _, s := range []*Subscription{a, b} {
		if got := (<-s.C).Encoded(func(e *Event) []byte { n++; return []byte(e.CallUUID) }); string(got) != "c" {
			t.Errorf("%s", got)
		}
	}
	if n != 1 || h.Seq() != 1 {
		t.Errorf("encoded %d times, %d events", n, h.Seq())
	}
}

// Requirements: 002/FR-018
func TestSlowSubscriberGetsGap(t *testing.T) {
	reg := metrics.New()
	h := NewHub(10, 4, NewIndex(1), reg, now)
	s, _ := h.Subscribe(nil, access.Everything())
	for i := range 10 {
		h.Publish(&Event{Type: HopAdded, CallUUID: string(rune('a' + i)), Row: row("c", "node-a"), CaptureNS: t0.Add(-time.Second).UnixNano()})
	}
	got := drain(s)
	var lost uint64
	delivered := 0
	for _, e := range got {
		if e.Type == Gap {
			lost += e.Lost
		} else {
			delivered++
		}
	}
	if delivered != 4 || lost != 0 {
		t.Fatalf("a full ring keeps the newest events: %v", ids(got))
	}
	// After the reader catches up, the next event is preceded by a gap.
	h.Publish(&Event{Type: HopAdded, CallUUID: "z", Row: row("z", "node-a")})
	after := drain(s)
	for _, e := range after {
		if e.Type == Gap {
			lost += e.Lost
		}
	}
	if after[len(after)-1].CallUUID != "z" || int(lost)+delivered != 10 {
		t.Errorf("lost %d delivered %d, after %v", lost, delivered, after)
	}
	// A reader that does not wait for the next event asks.
	for range 6 {
		h.Publish(&Event{Type: HopAdded, CallUUID: "y", Row: row("y", "node-a")})
	}
	if n := s.Lost(); n != 2 || s.Lost() != 0 {
		t.Errorf("%d lost", n)
	}
	if q := reg.Histogram("collector_live_event_delay_seconds").Quantile(0.5); q != 1 {
		t.Errorf("delay p50 %v", q)
	}
}

// Requirements: 002/FR-018
func TestSubscriberLimit(t *testing.T) {
	h := NewHub(2, 4, NewIndex(1), metrics.New(), now)
	a, _ := h.Subscribe(nil, access.Everything())
	if _, err := h.Subscribe(nil, access.Everything()); err != nil {
		t.Fatal(err)
	}
	_, err := h.Subscribe(nil, access.Everything())
	if e, ok := errors.AsType[*errcode.Error](err); !ok || e.Code != errcode.CollectorLiveSubsLimit {
		t.Fatalf("third subscriber: %v", err)
	}
	a.Close()
	a.Close() // twice is harmless
	if _, ok := <-a.C; ok {
		t.Error("channel not closed")
	}
	if _, err := h.Subscribe(nil, access.Everything()); err != nil || h.Subscribers() != 2 {
		t.Errorf("after close: %v %d", err, h.Subscribers())
	}
	h.Publish(&Event{Type: CallClosed}) // no panic on a closed subscriber
}

func drain(s *Subscription) []Delivery {
	var out []Delivery
	for {
		select {
		case e := <-s.C:
			out = append(out, e)
		default:
			return out
		}
	}
}

func ids(es []Delivery) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.CallUUID
	}
	return out
}
