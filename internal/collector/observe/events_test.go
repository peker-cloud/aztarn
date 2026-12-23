// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package observe

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
)

// Requirements: 002/FR-010, 002/FR-022
func TestEventTypes(t *testing.T) {
	codes := map[EventType]string{
		EventClockOffset: "AZ-1170", EventClockStep: "AZ-1171", EventWriteQueueFull: "AZ-1161",
		EventCapReached: "AZ-1162", EventNodeReplaced: "AZ-1180", EventSinkFailing: "AZ-1160",
	}
	for typ, code := range codes {
		if got, err := ParseEventType(string(typ)); err != nil || got != typ || typ.Code().ID() != code {
			t.Errorf("%s: %v %s", typ, err, typ.Code().ID())
		}
	}
	if _, err := ParseEventType("alert"); err == nil {
		t.Error("unknown type accepted")
	}
}

// Requirements: 002/FR-022
func TestRingKeepsLast1000(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 22, 10, 0, 0, 0, time.FixedZone("", -3*3600)))
	l := NewEventLog(nil, clk, nil)
	if len(l.Recent(10)) != 0 {
		t.Fatal("not empty")
	}
	for i := range RingSize + 50 {
		l.Add(Event{Type: EventCapReached, Subject: "limits.active_calls", Value: float64(i)})
	}
	got := l.Recent(0)
	if len(got) != RingSize || got[0].Value != RingSize+49 || got[RingSize-1].Value != 50 {
		t.Errorf("len %d, newest %v, oldest %v", len(got), got[0].Value, got[len(got)-1].Value)
	}
	if at := got[0].At; at.Location() != time.UTC || at.Hour() != 13 {
		t.Errorf("at %v, want it in UTC", at)
	}
	if r := l.Recent(3); len(r) != 3 || r[2].Value != RingSize+47 {
		t.Errorf("recent 3: %+v", r)
	}
}

// Requirements: 002/FR-010, 002/FR-022
func TestOneLogLinePerTypePerMinute(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC))
	var buf bytes.Buffer
	reg := metrics.New()
	l := NewEventLog(slog.New(slog.NewJSONHandler(&buf, nil)), clk, reg)
	for range 5 {
		l.Add(Event{Type: EventClockOffset, Subject: "pbx-1", Value: 62, Threshold: 50, Unit: "ms"})
		clk.Advance(time.Second)
	}
	l.Add(Event{Type: EventClockStep, Subject: "pbx-1", Value: 80, Threshold: 50, Unit: "ms"})
	clk.Advance(time.Minute)
	l.Add(Event{Type: EventClockOffset, Subject: "pbx-1", Value: 63, Threshold: 50, Unit: "ms"})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("%d log lines:\n%s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], `"code":"AZ-1170"`) || !strings.Contains(lines[0], `"threshold":50`) || !strings.Contains(lines[2], `"not_logged_since_last":4`) {
		t.Errorf("lines:\n%s", buf.String())
	}
	if n := reg.Counter("collector_events_total", "clock_offset").Value(); n != 6 {
		t.Errorf("counted %d", n)
	}
}
