// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// Requirements: 006/FR-021
func TestWeeksBefore(t *testing.T) {
	const layout = "2006-01-02 15:04 -0700"
	for _, c := range []struct {
		zone, at string
		weeks    int
		want     string // empty: the clock did not show it
	}{
		{"UTC", "2026-03-04 15:30 +0000", 1, "2026-02-25 15:30 +0000"},
		// Madrid changes on 2026-03-29 at 2:00 and on 2026-10-25 at 3:00.
		{"Europe/Madrid", "2026-04-01 15:30 +0200", 1, "2026-03-25 15:30 +0100"},
		{"Europe/Madrid", "2026-10-28 09:00 +0100", 1, "2026-10-21 09:00 +0200"},
		{"Europe/Madrid", "2026-10-28 09:00 +0100", 4, "2026-09-30 09:00 +0200"},
		{"Europe/Madrid", "2026-04-05 02:30 +0200", 1, ""},
		{"Europe/Madrid", "2026-11-01 02:30 +0100", 1, "2026-10-25 02:30 +0200"}, // twice: the first one
		{"Europe/Madrid", "2026-10-25 02:30 +0100", 1, "2026-10-18 02:30 +0200"},
		// New York changes on 2026-03-08 and on 2026-11-01, at 2:00.
		{"America/New_York", "2026-03-15 02:30 -0400", 1, ""},
		{"America/New_York", "2026-03-15 03:30 -0400", 1, "2026-03-08 03:30 -0400"},
		{"America/New_York", "2026-11-08 01:30 -0500", 1, "2026-11-01 01:30 -0400"},
		{"America/New_York", "2026-11-08 01:30 -0500", 2, "2026-10-25 01:30 -0400"},
	} {
		at, err := time.Parse(layout, c.at)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := weeksBefore(at, c.weeks, zone(t, c.zone))
		if text := got.In(zone(t, c.zone)).Format(layout); ok != (c.want != "") || ok && text != c.want {
			t.Errorf("%s, %d weeks before %s: %s %t, want %q", c.zone, c.weeks, c.at, text, ok, c.want)
		}
	}
}

// Requirements: 006/FR-021
func TestWindows(t *testing.T) {
	loc := zone(t, "Europe/Madrid")
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, loc) }
	steps := func(from time.Time, step time.Duration) []time.Time {
		return query.Steps(query.Range{From: from, To: from.AddDate(0, 0, 1)}, step, loc)
	}
	// The week before had no 2:00 to 3:00.
	list := windows(steps(day(4, 5), 30*time.Minute), 1, loc)
	if len(list) != 46 {
		t.Errorf("%d windows of a day of 23 hours", len(list))
	}
	for i, w := range list {
		if w.to.Sub(w.from) != 30*time.Minute || i > 0 && !w.from.Equal(list[i-1].to) {
			t.Errorf("window %d is %s to %s", i, w.from, w.to)
		}
	}
	// This day has 2:00 to 3:00 twice, and both are compared with the same.
	bounds := steps(day(10, 25), 30*time.Minute)
	list = windows(bounds, 1, loc)
	if len(bounds) != 51 || len(list) != 50 {
		t.Fatalf("%d windows of a day of 25 hours", len(list))
	}
	at := time.Date(2026, 10, 18, 2, 40, 0, 0, loc)
	var found []int
	within(list, at, func(step int) { found = append(found, step) })
	if len(found) != 2 || found[0] == found[1] {
		t.Errorf("2:40 of the week before is in the steps %v", found)
	}
	// A day is a day of the calendar.
	list = windows([]time.Time{day(11, 1), day(11, 2)}, 1, loc)
	if len(list) != 1 || list[0].to.Sub(list[0].from) != 25*time.Hour {
		t.Errorf("a day is compared with %+v", list)
	}
	n := 0
	for _, at := range []time.Time{list[0].from.Add(-time.Second), list[0].from, list[0].to.Add(-time.Second), list[0].to} {
		within(list, at, func(int) { n++ })
	}
	if n != 2 {
		t.Errorf("%d times of 2 are in the window", n)
	}
}

type unavailable struct{ *memory }

func (unavailable) ReadQuality(context.Context, storage.QualityRange, func(*writeq.QualityRow) error) error {
	return errors.New("no connection")
}

// Past gives an alert rule the stored values by name, and when anything was
// received, so that no calls and no collector are different.
//
// Requirements: 009/FR-015
func TestPast(t *testing.T) {
	v := newViewer(t, noon)
	for i := range 40 {
		c := call(answered(1000, 1000), through("a", "", ""), from("edge-a", noon.Add(5*time.Minute)))
		if i%4 == 0 {
			c = call(ended(503, false), through("b", "", ""), from("edge-b", noon.Add(5*time.Minute)))
		}
		v.Call(c)
	}
	v.pass(70 * time.Minute)
	past := func(q PastRequest) (map[string]int64, map[time.Time]bool) {
		t.Helper()
		q.From, q.To = noon.Add(-time.Hour), noon.Add(time.Hour)
		calls, running := map[string]int64{}, map[time.Time]bool{}
		if err := v.Past(t.Context(), q, func(at time.Time, name string, x *Values) {
			if at.Before(q.From) || !at.Before(q.To) {
				t.Errorf("a value of %s", at)
			}
			calls[name] += int64(x.Counts[Calls])
		}, func(at time.Time) { running[at] = true }); err != nil {
			t.Fatal(err)
		}
		return calls, running
	}
	for _, c := range []struct {
		name string
		q    PastRequest
		want map[string]int64
	}{
		{"by trunk", PastRequest{By: ByTrunk}, map[string]int64{"a": 30, "b": 10}},
		{"by trunk, in minutes", PastRequest{By: ByTrunk, Minutes: true}, map[string]int64{"a": 30, "b": 10}},
		{"one trunk", PastRequest{By: ByTrunk, Trunks: []string{"b"}}, map[string]int64{"b": 10}},
		{"by node", PastRequest{By: ByNode}, map[string]int64{"edge-a": 30, "edge-b": 10}},
		{"one node", PastRequest{By: ByNode, Nodes: []string{"edge-a"}}, map[string]int64{"edge-a": 30}},
	} {
		got, running := past(c.q)
		maps.DeleteFunc(got, func(_ string, n int64) bool { return n == 0 })
		if !maps.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		if len(running) == 0 {
			t.Errorf("%s: it never says that the collector was running", c.name)
		}
		for at := range running {
			if at.Before(noon.Add(-15 * time.Minute)) {
				t.Errorf("%s: the collector was running at %s", c.name, at)
			}
		}
	}

	v.o.Storage = unavailable{v.memory}
	if err := v.Past(t.Context(), PastRequest{By: ByTrunk, From: noon, To: noon.Add(time.Hour)}, func(time.Time, string, *Values) {}, func(time.Time) {}); err == nil {
		t.Error("the storage does not answer, and the past has no calls")
	}
}
