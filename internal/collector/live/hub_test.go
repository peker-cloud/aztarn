// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package live

import (
	"errors"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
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

// Requirements: 002/FR-018
func TestFilterAndScopeInHub(t *testing.T) {
	h := NewHub(10, 16, NewIndex(1), nil, now)
	onlyA, _ := h.Subscribe(Filter{NodeIDs: []string{"node-a"}}, nil)
	scoped, _ := h.Subscribe(Filter{}, func(e *Event) bool { return e.CallUUID != "secret" })
	h.Publish(Event{Type: CallStarted, CallUUID: "c1", Row: row("c1", "node-a")})
	h.Publish(Event{Type: CallStarted, CallUUID: "c2", Row: row("c2", "node-b")})
	h.Publish(Event{Type: CallStarted, CallUUID: "secret", Row: row("secret", "node-a")})
	if got := drain(onlyA); len(got) != 2 || got[0].CallUUID != "c1" || got[1].CallUUID != "secret" {
		t.Errorf("node filter: %v", ids(got))
	}
	if got := drain(scoped); len(got) != 2 || got[1].CallUUID != "c2" {
		t.Errorf("scope: %v", ids(got))
	}
}

// Requirements: 002/FR-018
func TestSlowSubscriberGetsGap(t *testing.T) {
	reg := metrics.New()
	h := NewHub(10, 4, NewIndex(1), reg, now)
	s, _ := h.Subscribe(Filter{}, nil)
	for i := range 10 {
		h.Publish(Event{Type: HopAdded, CallUUID: string(rune('a' + i)), CaptureNS: t0.Add(-time.Second).UnixNano()})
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
	if len(got) > 4 || lost == 0 {
		t.Fatalf("events %v", got)
	}
	// After the reader catches up, the next event is preceded by a gap.
	h.Publish(Event{Type: HopAdded, CallUUID: "z"})
	after := drain(s)
	for _, e := range after {
		if e.Type == Gap {
			lost += e.Lost
		}
	}
	if after[len(after)-1].CallUUID != "z" || int(lost)+delivered != 10 {
		t.Errorf("lost %d delivered %d, after %v", lost, delivered, after)
	}
	if q := reg.Histogram("collector_live_event_delay_seconds").Quantile(0.5); q != 1 {
		t.Errorf("delay p50 %v", q)
	}
}

// Requirements: 002/FR-018
func TestSubscriberLimit(t *testing.T) {
	h := NewHub(2, 4, NewIndex(1), metrics.New(), now)
	a, _ := h.Subscribe(Filter{}, nil)
	if _, err := h.Subscribe(Filter{}, nil); err != nil {
		t.Fatal(err)
	}
	_, err := h.Subscribe(Filter{}, nil)
	if e, ok := errors.AsType[*errcode.Error](err); !ok || e.Code != errcode.CollectorLiveSubsLimit {
		t.Fatalf("third subscriber: %v", err)
	}
	a.Close()
	a.Close() // twice is harmless
	if _, ok := <-a.C; ok {
		t.Error("channel not closed")
	}
	if _, err := h.Subscribe(Filter{}, nil); err != nil || h.Subscribers() != 2 {
		t.Errorf("after close: %v %d", err, h.Subscribers())
	}
	h.Publish(Event{Type: CallClosed}) // no panic on a closed subscriber
}

func drain(s *Subscription) []Event {
	var out []Event
	for {
		select {
		case e := <-s.C:
			out = append(out, e)
		default:
			return out
		}
	}
}

func ids(es []Event) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.CallUUID
	}
	return out
}
