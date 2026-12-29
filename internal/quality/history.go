// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// MaxHistoryWeeks is with how many weeks the concurrency can be compared.
const MaxHistoryWeeks = 1

// History has the calls in progress over time: a point for each group and
// step.
type History struct {
	*View
	Points [][]Point // by group and step
}

// Point has the calls in progress during one step.
type Point struct {
	// Observed is how long the collector was running. When it is 0, nothing is
	// known of the rest.
	Observed time.Duration
	Max      int64
	// At is the start of the minute with the most, or of the quarter of an
	// hour in a view by quarter; zero when there were none.
	At time.Time
	// AtMost: the most of several nodes, trunks or tenants at different moments were added, so
	// there could have been fewer at once.
	AtMost     bool
	FindingMax int64 // of the calls with a finding so far
	Mean       float64
	Base       *Point // the week before; nil unless it was asked for

	sum int64 // calls × milliseconds
}

// Concurrency reads the calls in progress. Of the request it takes the range,
// the step, By, Nodes, Trunks, Tenants, Weeks and After.
func (x *Views) Concurrency(ctx context.Context, r Request) (*History, error) {
	if r.By == ByDestination || len(r.Destinations) > 0 {
		return nil, invalid("the calls in progress are not kept by destination")
	}
	if len(r.Trunks) > 1 || len(r.Nodes) > 1 || len(r.Tenants) > 1 {
		return nil, invalid("one trunk, one node and one tenant at most")
	}
	if r.Weeks > MaxHistoryWeeks {
		return nil, invalid("weeks is not 0–%d", MaxHistoryWeeks)
	}
	r.Metrics, r.Whole, r.ByMinute = nil, false, 6*time.Hour
	out := &History{}
	v, err := x.run(ctx, r, func(ctx context.Context, p *plan, v *View) error {
		if err := x.groups(ctx, p, v); err != nil {
			return err
		}
		if err := x.expired(ctx, v); err != nil {
			return err
		}
		var err error
		if out.Points, err = x.points(ctx, p, v, v.windows()); err != nil || r.Weeks == 0 {
			return err
		}
		base, err := x.points(ctx, p, v, windows(v.Bounds, 1, p.loc))
		if err != nil {
			if v.Partial = ctx.Err() != nil || errors.Is(err, storage.ErrTimeout); v.Partial {
				return nil
			}
			return err
		}
		for g := range base {
			for i := range base[g] {
				out.Points[g][i].Base = &base[g][i]
			}
		}
		return nil
	})
	out.View = v
	return out, err
}

// moment is a minute, or a quarter of an hour, of a group.
type moment struct {
	group int
	at    int64 // Unix
}

// most are the maxima of one place in a moment.
type most struct{ calls, findings int64 }

// peaks finds the most calls at once. Those of a node, trunk or tenant are
// exact; those of several, which can be at different moments, are added.
type peaks struct {
	points  [][]Point
	list    []window
	several bool                       // one group can have rows of several places
	open    map[moment]map[string]most // by place
}

func (k *peaks) add(m moment, key *Key, c *Concurrency) {
	if c.Max == 0 && c.FindingMax == 0 {
		return
	}
	if !k.several {
		k.peak(m, most{c.Max, c.FindingMax}, false)
		return
	}
	if k.open[m] == nil {
		k.open[m] = map[string]most{}
	}
	at := place(key)
	x := k.open[m][at] // a minute has several rows after a restart
	k.open[m][at] = most{max(x.calls, c.Max), max(x.findings, c.FindingMax)}
}

// close adds the moments before one to their points.
func (k *peaks) close(before time.Time) {
	for m, nodes := range k.open {
		if m.at >= before.Unix() {
			continue
		}
		var all most
		for _, x := range nodes {
			all.calls, all.findings = all.calls+x.calls, all.findings+x.findings
		}
		k.peak(m, all, len(nodes) > 1)
		delete(k.open, m)
	}
}

func (k *peaks) peak(m moment, x most, atMost bool) {
	at := time.Unix(m.at, 0).UTC()
	within(k.list, at, func(step int) {
		p := &k.points[m.group][step]
		p.FindingMax = max(p.FindingMax, x.findings)
		// Of two equal ones, the one that is exact, and then the first.
		if x.calls > p.Max || x.calls == p.Max && (p.AtMost && !atMost || p.AtMost == atMost && at.Before(p.At)) {
			p.Max, p.At, p.AtMost = x.calls, at, atMost
		}
	})
}

// points reads the steps of a list of windows.
func (x *Views) points(ctx context.Context, p *plan, out *View, list []window) ([][]Point, error) {
	steps := len(out.Bounds) - 1
	several, _ := p.several()
	k := &peaks{points: make([][]Point, len(out.Groups)), list: list, several: several, open: map[moment]map[string]most{}}
	index := map[string]int{}
	for i := range out.Groups {
		k.points[i] = make([]Point, steps)
		index[out.Groups[i].Name] = i
	}
	if len(list) == 0 {
		return k.points, nil
	}
	from := list[0].from
	to := slices.MaxFunc(list, func(a, b window) int { return a.to.Compare(b.to) }).to
	each := func(at time.Time, key *Key, v *Values) {
		g, ok := index[p.name(key)]
		if !ok {
			return
		}
		within(list, at, func(step int) { k.points[g][step].sum += v.Sum })
		k.add(moment{g, at.Unix()}, key, &v.Concurrency)
	}
	observed := make([]int64, steps)
	seen := func(at time.Time, v *Values) { within(list, at, func(step int) { observed[step] += v.Observed }) }
	// With several places a day at a time, so that what waits for the others
	// is bounded. What the collector still has is of the last hour, or of
	// longer ago while the storage is not available.
	recent, length := p.now.Add(-time.Hour), to.Sub(from)
	if p.reading != nil && !p.reading.Oldest.IsZero() && p.reading.Oldest.Before(recent) {
		recent = p.reading.Oldest
	}
	if k.several {
		length = min(length, query.Day)
	}
	for day := from; len(out.Groups) > 0 && day.Before(to); day = day.Add(length) {
		end := day.Add(length)
		if end.After(to) {
			end = to
		}
		if err := x.each(ctx, p, p.page(out.Groups), day, end, each); err != nil {
			return nil, err
		}
		if end.After(recent) {
			end = recent
		}
		k.close(end)
	}
	if err := x.rows(ctx, p, p.running(from, to), func(r *writeq.QualityRow, v *Values) { seen(r.At, v) }); err != nil {
		return nil, err
	}
	x.o.Pending(p.quarters, from, to, func(at time.Time, key Key, v *Values) {
		if in(p.parts, &key) {
			each(at, &key, v)
		}
		if key == total {
			seen(at, v)
		}
	})
	k.close(to)
	for g := range k.points {
		for i := range k.points[g] {
			x := &k.points[g][i]
			if x.Observed = time.Duration(observed[i]) * time.Millisecond; observed[i] == 0 {
				*x = Point{} // a time that was not observed has no zero
				continue
			}
			x.Mean = float64(x.sum) / float64(observed[i])
		}
	}
	return k.points, nil
}

// Most returns the highest point of a group.
func (h *History) Most(group int) (out Point) {
	for _, x := range h.Points[group] {
		if out.Observed == 0 && x.Observed > 0 || x.Max > out.Max || x.Max == out.Max && out.AtMost && !x.AtMost {
			out = x
		}
	}
	return out
}
