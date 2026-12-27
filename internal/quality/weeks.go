// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/query"
)

// MaxWeeks is the most weeks that a view compares with.
const MaxWeeks = 8

// weeksBefore returns when a clock in loc showed the same time, on the same
// day of the week, some weeks before. It is the first one when the clock
// showed it twice, and nothing when it did not show it.
func weeksBefore(t time.Time, weeks int, loc *time.Location) (time.Time, bool) {
	y, m, d := t.In(loc).Date()
	h, minute, s := t.In(loc).Clock()
	return query.ClockTime(time.Date(y, m, d-7*weeks, h, minute, s, 0, time.UTC), loc)
}

// window is the time some weeks before a step.
type window struct {
	from, to time.Time
	step     int
}

// windows returns the time of each step some weeks before, ordered. A step
// whose start the clock did not show then has none.
func windows(bounds []time.Time, weeks int, loc *time.Location) (out []window) {
	for i := range len(bounds) - 1 {
		from, ok := weeksBefore(bounds[i], weeks, loc)
		if !ok {
			continue
		}
		to, ok := weeksBefore(bounds[i+1], weeks, loc)
		if length := bounds[i+1].Sub(bounds[i]); !ok || length < query.Day/2 && to.Sub(from) != length {
			to = from.Add(length) // the change of the clock is inside
		}
		out = append(out, window{from, to, i})
	}
	slices.SortStableFunc(out, func(a, b window) int { return a.from.Compare(b.from) })
	return out
}

// within calls fn with the step of each window that has a time.
func within(list []window, at time.Time, fn func(step int)) {
	i, _ := slices.BinarySearchFunc(list, at, func(w window, at time.Time) int {
		if w.from.After(at) {
			return 1
		}
		return -1
	})
	// Two steps have the same window when the clock shows a time twice.
	for i--; i >= 0 && list[i].to.After(at); i-- {
		fn(list[i].step)
	}
}
