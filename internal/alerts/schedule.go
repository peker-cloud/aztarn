// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/query"
)

// partOfWeek is a part of a schedule, ready to be asked.
type partOfWeek struct {
	days     [7]bool // by time.Weekday, of its beginning
	from, to int     // minutes of the day
	loc      *time.Location
}

// schedule is when a rule works; always when it is empty.
type schedule []partOfWeek

func newSchedule(list []definitions.AlertSchedule) schedule {
	var out schedule
	minutes := func(s string) int {
		t, _ := time.Parse("15:04", s) // it was validated
		return t.Hour()*60 + t.Minute()
	}
	for _, s := range list {
		loc, err := time.LoadLocation(s.Zone)
		if err != nil {
			loc = time.UTC
		}
		p := partOfWeek{from: minutes(s.From), to: minutes(s.To), loc: loc}
		for _, d := range s.Days {
			if i := slices.Index(definitions.Weekdays, d); i >= 0 {
				p.days[i] = true
			}
		}
		out = append(out, p)
	}
	return out
}

// span is one time from the beginning of a part to its end. The clock of its
// zone says both, also when it changes in between.
func (p *partOfWeek) span(year int, month time.Month, day int) (from, to time.Time) {
	at := func(day, minutes int) time.Time {
		wall := time.Date(year, month, day, minutes/60, minutes%60, 0, 0, time.UTC)
		t, ok := query.ClockTime(wall, p.loc)
		if !ok { // the clock skipped it: as much later as it moved
			t = time.Date(year, month, day, minutes/60, minutes%60, 0, 0, p.loc)
		}
		return t
	}
	end := day
	if p.to <= p.from {
		end++
	}
	return at(day, p.from), at(end, p.to)
}

// at tells whether the rule works at a moment, and until when that is so: the
// end of the part that has it, or the next beginning.
func (s schedule) at(now time.Time) (works bool, next time.Time) {
	if len(s) == 0 {
		return true, time.Time{}
	}
	for i := range s {
		p := &s[i]
		y, m, d := now.In(p.loc).Date()
		for day := -1; day <= 8; day++ { // the one of yesterday can last until today
			if !p.days[time.Date(y, m, d+day, 0, 0, 0, 0, time.UTC).Weekday()] {
				continue
			}
			from, to := p.span(y, m, d+day)
			if !now.Before(from) && now.Before(to) {
				return true, to
			}
			if from.After(now) {
				if next.IsZero() || from.Before(next) {
					next = from
				}
				break
			}
		}
	}
	return false, next
}
