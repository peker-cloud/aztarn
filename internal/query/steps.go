// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import "time"

// Day is the step of Steps that is a day of the calendar.
const Day = 24 * time.Hour

// Steps returns where the steps that have a part of a range begin, and where
// the last one ends. They are counted from the start of each day of loc.
func Steps(rng Range, step time.Duration, loc *time.Location) (out []time.Time) {
	y, m, d := rng.From.In(loc).Date()
	last := rng.From
	for begin := startOfDay(y, m, d, loc); begin.Before(rng.To); {
		y, m, d = time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC).Date()
		next := startOfDay(y, m, d, loc)
		for t := begin; t.Before(next) && t.Before(rng.To); {
			end := t.Add(step)
			if step == Day || end.After(next) {
				end = next
			}
			if end.After(rng.From) {
				out, last = append(out, t.UTC()), end
			}
			t = end
		}
		begin = next
	}
	return append(out, last.UTC())
}

// StartOfDay returns when the day that has a moment began in a time zone.
func StartOfDay(t time.Time, zone *time.Location) time.Time {
	y, m, d := t.In(zone).Date()
	return startOfDay(y, m, d, zone)
}

// startOfDay returns the first moment of a day. A clock that is changed at
// midnight can show midnight twice, or never.
func startOfDay(y int, m time.Month, d int, loc *time.Location) time.Time {
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	for range 3 * 60 { // midnight is skipped: the day begins later
		if t.Day() == d {
			break
		}
		t = t.Add(time.Minute)
	}
	for _, back := range []time.Duration{time.Hour, 30 * time.Minute} {
		if e := t.Add(-back); e.Day() == d {
			return e
		}
	}
	return t
}
