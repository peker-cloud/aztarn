// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"context"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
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

// PastRequest asks for stored quarters of an hour, or minutes.
type PastRequest struct {
	By                                   string // as in Request
	Tenants, Trunks, Nodes, Destinations []string
	From, To                             time.Time
	Minutes                              bool
}

// Past reads the quarters, or minutes, of a time that was already written: each
// gets the statistics of every one, and running those in which the collector was
// running. It waits for its turn as a search.
func (x *Views) Past(ctx context.Context, q PastRequest, each func(at time.Time, name string, v *Values), running func(at time.Time)) error {
	r := &Request{
		Identity: &access.Identity{Kind: "process", ID: "alerts", Scope: access.Everything()},
		By:       q.By, Tenants: q.Tenants, Trunks: q.Trunks, Nodes: q.Nodes, Destinations: q.Destinations,
	}
	p := &plan{r: r, loc: time.UTC, now: x.o.Clock.Now(), quarters: !q.Minutes, set: x.o.Definitions()}
	var err error
	if p.parts, err = partsOf(r); err != nil {
		return err
	}
	return x.o.Limited(ctx, r.Identity, func(ctx context.Context) (bool, error) {
		if err := x.each(ctx, p, p.parts, q.From, q.To, func(at time.Time, k *Key, v *Values) { each(at, p.name(k), v) }); err != nil {
			return false, err
		}
		return false, x.rows(ctx, p, p.running(q.From, q.To), func(r *writeq.QualityRow, v *Values) {
			if v.Observed > 0 || v.Counts[Calls] > 0 {
				running(r.At)
			}
		})
	})
}
