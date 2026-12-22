// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
)

var rule = DayRule{MaxDuration: 24 * time.Hour, CloseGrace: 32 * time.Second, LateWindow: 5 * time.Minute}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t
}

// Requirements: 003/FR-010, 003/FR-025
func TestDayOf(t *testing.T) {
	for _, c := range []struct{ name, start, closed, day, reason string }{
		{"same day", "2026-12-22T10:00:00Z", "2026-12-22T10:05:00Z", "2026-12-22", ""},
		{"last microsecond", "2026-12-22T23:59:59.999999Z", "2026-12-23T00:10:00Z", "2026-12-22", ""},
		{"crosses midnight", "2026-12-21T23:50:00Z", "2026-12-22T00:10:00Z", "2026-12-21", ""},
		{"first instant", "2026-12-22T00:00:00Z", "2026-12-22T00:01:00Z", "2026-12-22", ""},
		{"local evening is the next UTC day", "2026-12-21T22:30:00-03:00", "2026-12-21T22:40:00-03:00", "2026-12-22", ""},
		// Clocks change on 2026-03-29 in Europe: the UTC day does not.
		{"before the change", "2026-03-29T01:59:59+01:00", "2026-03-29T03:10:00+02:00", "2026-03-29", ""},
		{"after the change", "2026-03-30T01:30:00+02:00", "2026-03-30T01:40:00+02:00", "2026-03-29", ""},
		{"node one hour ahead at midnight", "2026-12-23T00:30:00Z", "2026-12-22T23:40:00Z", "2026-12-23", ""},
		{"implausible future", "2026-12-24T00:00:00Z", "2026-12-22T10:00:00Z", "2026-12-22", RedirectImplausible},
		{"far future", "2150-01-01T00:00:00Z", "2026-12-22T10:00:00Z", "2026-12-22", RedirectImplausible},
		{"clock never set", "1970-01-01T00:00:10Z", "2026-12-22T10:00:00Z", "2026-12-22", RedirectComplete},
		{"before 1970", "1960-05-01T00:00:00Z", "2026-12-22T10:00:00Z", "2026-12-22", RedirectComplete},
		{"a complete day", "2026-12-20T23:00:00Z", "2026-12-22T10:00:00Z", "2026-12-22", RedirectComplete},
	} {
		day, reason := rule.DayOf(at(c.start), at(c.closed))
		if day.String() != c.day || reason != c.reason {
			t.Errorf("%s: %s %q, want %s %q", c.name, day, reason, c.day, c.reason)
		}
	}
	if day, reason := rule.DayOf(time.Time{}, at("2026-12-22T10:00:00Z")); day.String() != "2026-12-22" || reason != RedirectImplausible {
		t.Errorf("unknown start: %s %q", day, reason)
	}
}

// Requirements: 003/FR-010
func TestCompleteAtItsLimit(t *testing.T) {
	d, _ := ParseDate("2026-12-20")
	limit := at("2026-12-22T01:05:32Z") // day end + 24 h + 32 s + 5 min + 1 h
	if got := rule.CompleteAt(d); !got.Equal(limit) {
		t.Fatalf("complete at %s", got)
	}
	clk := clock.NewFake(limit.Add(-time.Nanosecond))
	start := at("2026-12-20T12:00:00Z")
	if day, reason := rule.DayOf(start, clk.Now()); rule.Complete(d, clk.Now()) || day != d || reason != "" {
		t.Errorf("complete before its limit: %s %q", day, reason)
	}
	clk.Advance(time.Nanosecond)
	if day, reason := rule.DayOf(start, clk.Now()); !rule.Complete(d, clk.Now()) || day != d.Add(2) || reason != RedirectComplete {
		t.Errorf("not complete at its limit: %s %q", day, reason)
	}
}

// Requirements: 003/FR-010
func TestDate(t *testing.T) {
	for _, s := range []string{"2026-12-22", "2000-02-29", "1969-12-31", "2150-01-01"} {
		d, err := ParseDate(s)
		if err != nil || d.String() != s || DateOf(d.Time()) != d || DateOf(d.Add(1).Time().Add(-1)) != d {
			t.Errorf("%s: %s %v", s, d, err)
		}
	}
	for _, s := range []string{"", "2026-13-01", "22-12-2026", "2026-12-22T00:00:00Z"} {
		if _, err := ParseDate(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
	var none Date
	if !none.IsZero() || none.String() != "" || !DateOf(time.Time{}).IsZero() {
		t.Error("the zero day is not unknown")
	}
	type doc struct{ A, B Date }
	d, _ := ParseDate("2026-12-22")
	b, err := json.Marshal(doc{A: d})
	if err != nil || string(b) != `{"A":"2026-12-22","B":""}` {
		t.Errorf("%s %v", b, err)
	}
	var back doc
	if err := json.Unmarshal(b, &back); err != nil || back != (doc{A: d}) {
		t.Errorf("%v %v", back, err)
	}
	if json.Unmarshal([]byte(`{"A":"soon"}`), &back) == nil {
		t.Error("text accepted as a day")
	}
}

// Requirements: 003/FR-010
func TestDayState(t *testing.T) {
	d, _ := ParseDate("2026-12-20")
	day := func(s DayState) Day { return Day{Type: TypeCall, Day: d, State: s, Origin: OriginLive} }
	for _, c := range []struct {
		d    Day
		now  string
		want DayState
	}{
		{day(DayPrepared), "2026-12-19T23:59:59Z", DayPrepared},
		{day(DayPrepared), "2026-12-20T00:00:00Z", DayOpen},
		{day(DayPrepared), "2026-12-22T01:05:31Z", DayOpen},
		{day(DayPrepared), "2026-12-22T01:05:32Z", DayComplete},
		{day(DayFrozen), "2026-12-22T01:05:32Z", DayFrozen},
		{day(DayDropped), "2027-02-01T00:00:00Z", DayDropped},
	} {
		if got := rule.State(c.d, at(c.now)); got != c.want {
			t.Errorf("%s at %s: %s, want %s", c.d.State, c.now, got, c.want)
		}
	}
}

// Requirements: 003/FR-028
func TestRangesAreValidated(t *testing.T) {
	from, to := at("2026-12-22T00:00:00Z"), at("2026-12-23T00:00:00Z")
	for _, c := range []struct {
		q  CallRange
		ok bool
	}{
		{CallRange{From: from, To: to, Limit: 1}, true},
		{CallRange{From: from, To: to, Limit: MaxList}, true},
		{CallRange{From: from, To: to}, false},
		{CallRange{From: from, To: to, Limit: MaxList + 1}, false},
		{CallRange{From: to, To: from, Limit: 1}, false},
	} {
		if err := c.q.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.q, err)
		}
	}
	if (AggregateRange{Type: TypeMinute, From: from, To: to, Limit: 1}).Validate() != nil ||
		(AggregateRange{Type: TypeCall, From: from, To: to, Limit: 1}).Validate() == nil {
		t.Error("aggregate types not checked")
	}
}
