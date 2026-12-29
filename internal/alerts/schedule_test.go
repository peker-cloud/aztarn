// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
)

func hours(zone, from, to string, days ...string) definitions.AlertSchedule {
	return definitions.AlertSchedule{Days: days, From: from, To: to, Zone: zone}
}

// Requirements: 009/FR-030
func TestSchedule(t *testing.T) {
	all := definitions.Weekdays
	work := hours("UTC", "08:00", "18:00", "mon", "tue", "wed", "thu", "fri")
	night := hours("UTC", "22:00", "06:00", "sat")
	for _, c := range []struct {
		name string
		list []definitions.AlertSchedule
		at   string
		want bool
		next string
	}{
		{"none", nil, "2026-12-29T03:00:00Z", true, ""},
		{"inside", []definitions.AlertSchedule{work}, "2026-12-29T08:00:00Z", true, "2026-12-29T18:00:00Z"},
		{"its end is outside", []definitions.AlertSchedule{work}, "2026-12-29T18:00:00Z", false, "2026-12-30T08:00:00Z"},
		{"before it", []definitions.AlertSchedule{work}, "2026-12-29T07:59:59Z", false, "2026-12-29T08:00:00Z"},
		{"the weekend", []definitions.AlertSchedule{work}, "2027-01-02T12:00:00Z", false, "2027-01-04T08:00:00Z"},
		{"past midnight, the first day", []definitions.AlertSchedule{night}, "2027-01-02T23:00:00Z", true, "2027-01-03T06:00:00Z"},
		{"past midnight, the next one", []definitions.AlertSchedule{night}, "2027-01-03T05:59:00Z", true, "2027-01-03T06:00:00Z"},
		{"the night of another day", []definitions.AlertSchedule{night}, "2027-01-03T23:00:00Z", false, "2027-01-09T22:00:00Z"},
		{"several parts", []definitions.AlertSchedule{night, work}, "2026-12-29T19:00:00Z", false, "2026-12-30T08:00:00Z"},
		{"the whole day", []definitions.AlertSchedule{hours("UTC", "00:00", "00:00", "tue")}, "2026-12-29T23:59:00Z", true, "2026-12-30T00:00:00Z"},
		{"another zone", []definitions.AlertSchedule{hours("America/Argentina/Buenos_Aires", "08:00", "18:00", all...)}, "2026-12-29T10:59:00Z", false, "2026-12-29T11:00:00Z"},
		// On 28 March 2027 the clock of Madrid skips from 02:00 to 03:00, and on
		// 31 October it shows the hour from 02:00 twice.
		{"a day of 23 hours", []definitions.AlertSchedule{hours("Europe/Madrid", "01:00", "05:00", "sun")}, "2027-03-28T00:00:00Z", true, "2027-03-28T03:00:00Z"},
		{"a time that is skipped", []definitions.AlertSchedule{hours("Europe/Madrid", "02:30", "05:00", "sun")}, "2027-03-28T01:00:00Z", false, "2027-03-28T01:30:00Z"},
		{"a day of 25 hours", []definitions.AlertSchedule{hours("Europe/Madrid", "01:00", "05:00", "sun")}, "2027-10-31T03:59:00Z", true, "2027-10-31T04:00:00Z"},
	} {
		at, _ := time.Parse(time.RFC3339, c.at)
		works, next := newSchedule(c.list).at(at)
		got := ""
		if !next.IsZero() {
			got = next.UTC().Format(time.RFC3339)
		}
		if works != c.want || got != c.next {
			t.Errorf("%s: %v, then %s; want %v, then %s", c.name, works, got, c.want, c.next)
		}
	}
}

// Outside its schedule a rule is not evaluated, its alerts end, and what held
// before it begins does not count.
//
// Requirements: 009/FR-030
func TestScheduleOfRule(t *testing.T) {
	r := oneWayRule()
	r.Schedule = []definitions.AlertSchedule{hours("UTC", "12:05", "12:10", "tue")}
	l := newLab(t, r)
	on := func() { l.ends(5, "carrier-a", oneWay) }
	l.during(4*time.Minute+45*time.Second, on)
	if s := l.e.Rules()[0]; s.State != StateOutsideSchedule || !s.Next.Equal(noon.Add(5*time.Minute)) {
		t.Fatalf("%+v", s)
	}
	l.during(time.Minute, on) // 12:05:45
	l.is("carrier-a", StatePending)
	l.tells("")
	l.during(30*time.Second, on)
	l.tells("noc started carrier-a/critical 1")
	// A later end of the schedule ends nothing.
	r.Schedule[0].To = "12:12"
	l.rules(r)
	l.during(5*time.Minute+30*time.Second, on)
	l.tells("")
	l.during(30*time.Second, on)
	l.tells("noc ended carrier-a/critical 2")
	l.during(15*time.Second, on)
	if l.kept[0].EndReason != EndOutsideSchedule || l.e.Rules()[0].State != StateOutsideSchedule {
		t.Errorf("%+v", l.kept[0])
	}
}
