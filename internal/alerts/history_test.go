// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

type archive struct {
	*History
	t      *testing.T
	dir    string
	clk    *clock.Fake
	most   int64
	events []observe.Event
}

func newArchive(t testing.TB) *archive {
	a := &archive{dir: t.TempDir(), clk: clock.NewFake(noon), most: 1 << 30}
	a.History = NewHistory(HistoryOptions{
		Dir: a.dir, Clock: a.clk, Retention: func() time.Duration { return 90 * 24 * time.Hour }, MaxBytes: func() int64 { return a.most }, Event: func(e observe.Event) { a.events = append(a.events, e) },
	})
	return a
}

// gone is an alert that ended.
func gone(n int, at time.Time) Alert {
	v := Value{Value: 4.8, Unit: "%", Calls: 125, Matching: 6, At: at}
	return Alert{
		ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", n), Rule: "0011223344556677", RuleName: "one way", Type: definitions.AlertMetric, Metric: "one_way", Object: Object{definitions.ByTrunk, fmt.Sprintf("carrier-%d", n%3), "acme"},
		Threshold: new(3.0), Unit: "%", Direction: "above", Window: 300, Basis: definitions.BasisEnded, State: StateEnded, Severity: "warning", HighestSeverity: "critical", StartedAt: at.Add(-time.Hour), ConditionSince: at.Add(-65 * time.Minute),
		First: &v, Highest: &v, Last: &v, CallsFrom: at.Add(-2 * time.Hour), Link: Link{Kind: LinkSearch, Query: "trunk:carrier-0"}, HighestLink: &Link{Kind: LinkSearch}, Change: 3, EndedAt: &at, EndReason: EndRecovered,
		Silences: []string{"s1"}, Deliveries: []Delivery{{Destination: "noc", Change: 1, Event: EventStarted, At: at, Result: Failed, Attempts: 3, Error: "no route"}}, MoreDeliveries: 7, Destinations: []string{"noc"},
		Sent: map[string]Sent{"noc": {Change: 3}}, Measures: "x",
	}
}

func (a *archive) keep(list ...Alert) {
	if err := a.Keep(list); err != nil {
		a.t.Fatal(err)
	}
}

func ids(list []Alert) (out string) {
	for i := range list {
		out += " " + list[i].ID[34:]
	}
	return out
}

// Requirements: 009/FR-004
func TestHistory(t *testing.T) {
	a := newArchive(t)
	a.t = t
	day := noon.Add(-24 * time.Hour)
	a.keep(gone(1, day), gone(2, day.Add(time.Minute)), gone(3, noon.Add(-time.Hour)))
	a.keep(gone(4, noon.Add(-time.Minute)), gone(5, noon.Add(-time.Minute)))

	got, ok, err := a.Find(t.Context(), gone(2, day).ID)
	want := gone(2, day.Add(time.Minute))
	want.Sent, want.Measures = nil, ""
	x, _ := json.Marshal(got)
	y, _ := json.Marshal(want)
	if err != nil || !ok || string(x) != string(y) {
		t.Errorf("%v %v\n%s\n%s", ok, err, x, y)
	}
	for _, id := range []string{"", "x", gone(9, day).ID} {
		if _, ok, err := a.Find(t.Context(), id); ok || err != nil {
			t.Errorf("%q: %t %v", id, ok, err)
		}
	}

	r := HistoryRequest{From: noon.Add(-48 * time.Hour), To: noon, Limit: 2}
	list, more, err := a.Search(t.Context(), r)
	if ids(list) != " 05 04" || !more || err != nil {
		t.Errorf("%s %t %v", ids(list), more, err)
	}
	r.Before = &HistoryPlace{*list[1].EndedAt, list[1].ID}
	list, more, _ = a.Search(t.Context(), r)
	if ids(list) != " 03 02" || !more {
		t.Errorf("second page: %s %t", ids(list), more)
	}
	r.Before = &HistoryPlace{*list[1].EndedAt, list[1].ID}
	if list, more, _ = a.Search(t.Context(), r); ids(list) != " 01" || more {
		t.Errorf("third page: %s %t", ids(list), more)
	}
	// What a destination does not know of yet is there too, once.
	pending := gone(7, noon.Add(-time.Minute))
	for _, x := range []int{1, 3, 5} {
		var again Alert
		found, _, _ := a.Search(t.Context(), HistoryRequest{From: r.From, To: noon, Limit: 10})
		for _, y := range found {
			if y.ID == gone(x, day).ID {
				again = y
			}
		}
		w := HistoryRequest{From: r.From, To: noon, Limit: 10, Waiting: []Alert{again, pending, gone(8, noon.Add(time.Hour))}}
		if list, more, _ = a.Search(t.Context(), w); ids(list) != " 07 05 04 03 02 01" || more {
			t.Errorf("waiting: %s %t", ids(list), more)
		}
		w.Limit = 1
		if list, more, _ = a.Search(t.Context(), w); ids(list) != " 07" || !more {
			t.Errorf("the first page: %s %t", ids(list), more)
		}
	}
	f := Filter{Trunks: []string{"carrier-1"}}
	if list, _, _ = a.Search(t.Context(), HistoryRequest{From: r.From, To: noon, Limit: 10, Match: f.Match}); ids(list) != " 04 01" {
		t.Errorf("a trunk: %s", ids(list))
	}
	// The end is out of the range.
	if list, _, _ = a.Search(t.Context(), HistoryRequest{From: day.Add(time.Minute), To: noon.Add(-time.Hour), Limit: 10}); ids(list) != " 02" {
		t.Errorf("range: %s", ids(list))
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("too long"))
	if _, _, err = a.Search(ctx, r); err == nil || err.Error() != "too long" {
		t.Errorf("a search that is ended: %v", err)
	}
}

// The server lost its power in the middle of a line, and before it knew that
// another one was written.
//
// Requirements: 009/FR-004
func TestHistoryWithACutLine(t *testing.T) {
	a := newArchive(t)
	a.t = t
	a.keep(gone(1, noon), gone(2, noon.Add(time.Minute)))
	path := filepath.Join(a.dir, "history-2026-12-29.jsonl")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b[:len(b)-30], 0o600); err != nil {
		t.Fatal(err)
	}
	a.keep(gone(1, noon), gone(3, noon.Add(2*time.Minute)))
	list, more, err := a.Search(t.Context(), HistoryRequest{From: noon, To: noon.Add(time.Hour), Limit: 10})
	if ids(list) != " 03 01" || more || err != nil {
		t.Errorf("%s %t %v", ids(list), more, err)
	}
}

// Requirements: 009/FR-004, 009/FR-027
func TestHistoryIsDeleted(t *testing.T) {
	a := newArchive(t)
	a.t = t
	for i := range 5 {
		a.keep(gone(i, noon.Add(time.Duration(i-100)*24*time.Hour)))
		a.keep(gone(i, noon.Add(time.Duration(i-4)*24*time.Hour)))
	}
	a.Clean()
	files, _ := a.files()
	if len(files) != 5 || len(a.events) != 0 {
		t.Fatalf("by age: %d files, %d events", len(files), len(a.events))
	}
	a.most = files[0].size * 7 / 2
	a.keep(gone(9, noon))
	files, _ = a.files()
	if len(files) != 2 || len(a.events) != 1 {
		t.Fatalf("by size: %d files, %d events", len(files), len(a.events))
	}
	if e := a.events[0]; e.Type != observe.EventAlertHistoryDeleted || e.Subject != "2026-12-25/2026-12-27" || e.Threshold != float64(a.most) || e.Value <= 0 {
		t.Errorf("%+v", e)
	}
}

// Requirements: 009/FR-004
func FuzzHistory(f *testing.F) {
	x := gone(1, noon)
	b, _ := json.Marshal(&x)
	f.Add(b)
	f.Add(b[:len(b)-10])
	f.Add(append(append(append([]byte{}, b...), '\n'), b...))
	f.Add([]byte(`{"id":"1","severity":"info","ended_at":"2026-12-29T12:00:00Z"}`))
	f.Add([]byte("\n\n\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		a := newArchive(t)
		a.t = t
		if err := os.WriteFile(filepath.Join(a.dir, "history-2026-12-29.jsonl"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		r := HistoryRequest{From: noon.Add(-time.Hour), To: noon.Add(time.Hour), Limit: 1}
		list, _, err := a.Search(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		for i := range list {
			if list[i].EndedAt.Before(r.From) || list[i].Rank() == 0 {
				t.Errorf("%+v", list[i])
			}
			_ = list[i].Link.Path()
		}
		// What is written after it can be read.
		a.keep(gone(7, noon.Add(30*time.Minute)))
		if _, ok, err := a.Find(t.Context(), gone(7, noon).ID); !ok || err != nil {
			t.Errorf("%t %v", ok, err)
		}
	})
}
