// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

var now = time.Date(2026, 12, 23, 15, 30, 0, 123456789, time.UTC)

// Requirements: 004/FR-003
func TestRange(t *testing.T) {
	const z = time.RFC3339Nano
	const zone = "America/New_York" // changed its clocks on 2026-03-08 and 2026-11-01
	for _, c := range []struct {
		in       RangeText
		from, to string
	}{
		{RangeText{}, "2026-12-23T14:30:00.123456Z", "2026-12-23T15:30:00.123456Z"},
		{RangeText{Last: "15m"}, "2026-12-23T15:15:00.123456Z", "2026-12-23T15:30:00.123456Z"},
		{RangeText{Last: "7d"}, "2026-12-16T15:30:00.123456Z", "2026-12-23T15:30:00.123456Z"},
		{RangeText{From: "2026-12-23T00:00:00Z"}, "2026-12-23T00:00:00Z", "2026-12-23T15:30:00.123456Z"},
		{RangeText{To: "2026-12-23T10:00:00Z"}, "2026-12-23T09:00:00Z", "2026-12-23T10:00:00Z"},
		{RangeText{From: "2026-12-01T10:00:00-03:00", To: "2026-12-01T10:00:00.5Z", Zone: zone}, "", ""}, // reversed
		{RangeText{From: "2026-12-01T10:00:00+03:00", To: "2026-12-01T10:00:00.5Z", Zone: zone}, "2026-12-01T07:00:00Z", "2026-12-01T10:00:00.5Z"},
		{RangeText{From: "2026-12-01T10:00", To: "2026-12-01 11:00"}, "2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z"},
		{RangeText{From: "2026-12-01", To: "2026-12-02", Zone: zone}, "2026-12-01T05:00:00Z", "2026-12-02T05:00:00Z"},

		// Days of 23 and 25 hours.
		{RangeText{From: "2026-03-08", To: "2026-03-09", Zone: zone}, "2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z"},
		{RangeText{From: "2026-11-01", To: "2026-11-02", Zone: zone}, "2026-11-01T04:00:00Z", "2026-11-02T05:00:00Z"},
		// 01:30 happens twice on that day: the first one counts.
		{RangeText{From: "2026-11-01T01:30:00", To: "2026-11-01T03:00:00", Zone: zone}, "2026-11-01T05:30:00Z", "2026-11-01T08:00:00Z"},
		// 02:30 never happens on this one.
		{RangeText{From: "2026-03-08T02:30:00", To: "2026-03-08T05:00:00", Zone: zone}, "", ""},
		// A zone that skipped a whole day.
		{RangeText{From: "2011-12-30", To: "2012-01-01", Zone: "Pacific/Apia"}, "", ""},

		{RangeText{Last: "1h", From: "2026-12-01"}, "", ""},
		{RangeText{Last: "0h"}, "", ""},
		{RangeText{Last: "1.5h"}, "", ""},
		{RangeText{Last: "h"}, "", ""},
		{RangeText{Last: "99999999999d"}, "", ""},
		{RangeText{Zone: "Mars/Base"}, "", ""},
		{RangeText{Zone: "Local"}, "", ""},
		{RangeText{Zone: "../etc/passwd"}, "", ""},
		{RangeText{From: "yesterday"}, "", ""},
		{RangeText{From: "2026-13-01"}, "", ""},
		{RangeText{From: "0001-01-01"}, "", ""},
		{RangeText{From: "2026-12-23T00:00:00Z", To: "2026-12-23T00:00:00Z"}, "", ""},
	} {
		r, err := c.in.parse(now, time.Hour)
		if c.from == "" {
			if err == nil || err.Code != errcode.SearchRangeInvalid {
				t.Errorf("%+v gives %v, %v", c.in, r, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%+v: %v", c.in, err)
			continue
		}
		if f, to := r.From.Format(z), r.To.Format(z); f != c.from || to != c.to {
			t.Errorf("%+v:\n%s to %s\nwant %s to %s", c.in, f, to, c.from, c.to)
		}
	}
}

// Requirements: 004/FR-005
func TestRangeMaximum(t *testing.T) {
	const week = 7 * 24 * time.Hour
	long := Range{now.Add(-week - time.Microsecond), now}
	for s, ok := range map[string]bool{
		"": false, "code:500": false, "from:1144*": false,
		"from:1144448888": true, "callid:x": true, "from:1 OR to:2": true, "from:1 OR to:2*": false, "(from:1 OR to:2*) callid:x": true,
	} {
		q, err := Parse(s, Calls)
		if err != nil {
			t.Fatal(err)
		}
		if err := long.Check(q, week); (err == nil) != ok {
			t.Errorf("%q over more than the maximum: %v", s, err)
		} else if err != nil && err.Error() != "AZ-1305: the time range is longer than the maximum of 7d" {
			t.Errorf("message: %v", err)
		}
		if err := (Range{now.Add(-week), now}).Check(q, week); err != nil {
			t.Errorf("%q over the maximum: %v", s, err)
		}
	}
	for d, want := range map[time.Duration]string{week: "7d", 36 * time.Hour: "36h", 90 * time.Minute: "1h30m", time.Minute: "1m"} {
		if got := Days(d); got != want {
			t.Errorf("Days(%v) = %s, want %s", d, got, want)
		}
	}
}
