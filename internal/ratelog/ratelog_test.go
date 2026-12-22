// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ratelog

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
)

func lines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for l := range strings.Lines(buf.String()) {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	buf.Reset()
	return out
}

// Requirements: 001/FR-030
func TestRateLimitPerKey(t *testing.T) {
	var buf bytes.Buffer
	clk := clock.NewFake(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))
	h := New(slog.NewJSONHandler(&buf, nil), clk)
	log := slog.New(h).With("component", "capture")

	for i := range 25 {
		log.Warn("interface down", "attempt", i)
		if i%5 == 0 {
			log.Info("other message")
		}
	}
	got := lines(t, &buf)
	var down, other int
	for _, l := range got {
		switch l["msg"] {
		case "interface down":
			down++
			if l["component"] != "capture" {
				t.Errorf("attributes lost: %v", l)
			}
		case "other message":
			other++
		}
	}
	if down != PerWindow || other != 5 {
		t.Errorf("passed %d and %d records, want %d and 5", down, other, PerWindow)
	}

	// The next record after the window logs the summary first.
	clk.Advance(Window)
	log.Warn("interface down", "attempt", 99)
	got = lines(t, &buf)
	if len(got) != 2 || got[0]["msg"] != SummaryMessage || got[0]["key"] != "interface down" || got[0]["suppressed"] != float64(15) || got[1]["attempt"] != float64(99) {
		t.Fatalf("after the window: %v", got)
	}
	if got[0]["level"] != "WARN" {
		t.Errorf("summary level %v", got[0]["level"])
	}
}

// Requirements: 001/FR-030
func TestFlushReportsEndedBursts(t *testing.T) {
	var buf bytes.Buffer
	clk := clock.NewFake(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))
	h := New(slog.NewJSONHandler(&buf, nil), clk)
	log := slog.New(h)
	for range 12 {
		log.Error("queue full")
	}
	buf.Reset()
	if err := h.Flush(context.Background()); err != nil || buf.Len() != 0 {
		t.Fatalf("flush inside the window wrote %q (%v)", buf.String(), err)
	}
	clk.Advance(61 * time.Second)
	if err := h.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := lines(t, &buf)
	if len(got) != 1 || got[0]["suppressed"] != float64(2) || got[0]["level"] != "ERROR" {
		t.Errorf("flush: %v", got)
	}
	// The key starts a new window.
	log.Error("queue full")
	if got := lines(t, &buf); len(got) != 1 || got[0]["msg"] != "queue full" {
		t.Errorf("after flush: %v", got)
	}
}
