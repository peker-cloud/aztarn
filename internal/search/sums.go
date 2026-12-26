// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

const day = 24 * time.Hour

// CountSteps are the lengths of time that counts can be added by. A step of
// a day is a day of the calendar in the time zone of the request.
var CountSteps = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, day}

// CountRequest asks for counts by time step and group. Its identity was
// already allowed to read them.
type CountRequest struct {
	Identity *access.Identity
	Type     storage.DayType // TypeMinute or TypeNonInvite
	Range    query.RangeText
	Step     time.Duration // 0: the shortest with at most MaxTimeSteps
	By       []storage.Dimension
	// Filters: any of the values; all when empty.
	Nodes, Sources, Names []string
}

// Counts is the answer to a CountRequest.
type Counts struct {
	Range        query.Range // in whole minutes
	DefaultRange bool
	Step         time.Duration
	// Groups are the keys that are kept apart, in the order of By and the
	// largest first. nil without By.
	Groups [][]string
	Points []Count // by time and group; what has no calls is absent
	// Partial, with its Reason: only what is not before CompleteFrom was
	// counted.
	Partial      bool
	Reason       string
	CompleteFrom time.Time
	OldestStored *time.Time // when the range starts before the oldest stored day
	Took         time.Duration
}

// Count is one value.
type Count struct {
	At    time.Time // start of the time step, or of the range inside it
	Group int       // index in Counts.Groups, or storage.OtherGroups
	Count uint64
}

// Counts adds the counts per minute, from the newest to the oldest. It ends
// within search.timeout, like a search.
func (s *Searcher) Counts(ctx context.Context, r CountRequest) (*Counts, error) {
	start := s.o.Clock.Now()
	out, err := func() (*Counts, error) {
		c := s.o.Config()
		rng, err := r.Range.Parse(start, c.DefaultRange.D())
		if err != nil {
			return nil, err
		}
		// A minute is not divided.
		rng.From = rng.From.Truncate(time.Minute)
		if to := rng.To.Truncate(time.Minute); to.Before(rng.To) {
			rng.To = to.Add(time.Minute)
		}
		if r.Step, err = countStep(rng, r.Step); err != nil {
			return nil, err
		}
		release, err := s.lim.acquire(ctx, identityOf(r.Identity), min(MaxWait, c.Timeout.D()))
		if err != nil {
			return nil, err
		}
		defer release()
		a := &adding{s: s, r: &r, deadline: start.Add(c.Timeout.D()), bounds: timeSteps(rng, r.Step, r.Range.Zone)}
		out := &Counts{Range: rng, DefaultRange: r.Range == query.RangeText{Zone: r.Range.Zone}, Step: r.Step}
		return out, a.run(ctx, out)
	}()
	if _, err = s.count(ctx, err, err == nil && out.Partial); err != nil {
		return nil, err
	}
	out.Took = s.o.Clock.Now().Sub(start)
	return out, nil
}

// StepText writes a time step as requests name it.
func StepText(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return query.Days(d)
}

func countStep(rng query.Range, step time.Duration) (time.Duration, error) {
	length := rng.To.Sub(rng.From)
	// The ends of the range can cut a step, and a day can have 23 hours.
	fits := func(d time.Duration) bool { return length/d+2 <= storage.MaxTimeSteps }
	i := slices.IndexFunc(CountSteps, fits)
	switch {
	case i < 0:
		return 0, errcode.New(errcode.SearchRangeTooLong, query.Days((storage.MaxTimeSteps-2)*day))
	case step == 0:
		return CountSteps[i], nil
	case !slices.Contains(CountSteps, step):
		return 0, errcode.New(errcode.APIRequestInvalid, "step is not 1m, 5m, 15m, 1h or 1d")
	case !fits(step):
		return 0, errcode.New(errcode.APIRequestInvalid, fmt.Sprintf("more than %d time steps; the shortest step for this range is %s", storage.MaxTimeSteps, StepText(CountSteps[i])))
	}
	return step, nil
}

// timeSteps returns where the steps of a range begin, and its end. Steps
// are counted from the start of each day of the time zone.
func timeSteps(rng query.Range, step time.Duration, zone string) []time.Time {
	loc := time.UTC
	if l, err := time.LoadLocation(zone); err == nil && zone != "" { // the range was read with it
		loc = l
	}
	var out []time.Time
	y, m, d := rng.From.In(loc).Date()
	for begin := startOfDay(y, m, d, loc); begin.Before(rng.To); {
		y, m, d = time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC).Date()
		next := startOfDay(y, m, d, loc)
		for t := begin; t.Before(next) && t.Before(rng.To); t = t.Add(step) {
			end := t.Add(step)
			if step == day || end.After(next) {
				end = next
			}
			if end.After(rng.From) {
				if t.Before(rng.From) {
					t = rng.From
				}
				out = append(out, t.UTC())
			}
			if t = end.Add(-step); step == day {
				break
			}
		}
		begin = next
	}
	return append(out, rng.To)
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

// adding is a CountRequest in progress.
type adding struct {
	s        *Searcher
	r        *CountRequest
	deadline time.Time
	bounds   []time.Time
	drops    int
}

func (a *adding) run(ctx context.Context, out *Counts) error {
	clk := a.s.o.Clock
	ctx, cancel := context.WithTimeout(ctx, max(a.deadline.Sub(clk.Now()), 0))
	defer cancel()
	hi := len(a.bounds) - 1 // what is before was not added yet
	stop := func(err error) error {
		if !ended(ctx, err) {
			return err
		}
		if hi == len(a.bounds)-1 {
			return errcode.Wrap(errcode.SearchNoProgress, err)
		}
		if out.Partial, out.Reason = true, ReasonTimeout; errors.Is(err, storage.ErrDayDropped) {
			out.Reason = ReasonDayDropped
		}
		return nil
	}
	err := a.oldest(ctx, out)
	if err == nil && len(a.r.By) > 0 {
		out.Groups, err = a.groups(ctx)
	}
	if err != nil {
		return stop(err)
	}
	size := 1
	for size < hi && a.bounds[hi].Sub(a.bounds[hi-size-1]) <= day {
		size++
	}
	for hi > 0 {
		size = min(size, hi)
		q := a.step(hi-size, hi)
		q.Bounds, q.Groups = a.bounds[hi-size:hi+1], out.Groups
		var found []storage.Sum
		took, err := a.read(ctx, &q, size == 1, func(q storage.SumStep) (err error) {
			found, err = a.s.o.Storage.SumAggregates(ctx, q)
			return err
		})
		if errors.Is(err, storage.ErrTimeout) && size > 1 && a.deadline.After(clk.Now()) {
			size = max(size/stepCut, 1)
			continue
		}
		if err != nil {
			if err = stop(err); err != nil {
				return err
			}
			break
		}
		for _, f := range slices.Backward(found) { // reversed as a whole below
			out.Points = append(out.Points, Count{At: a.bounds[hi-size+f.Step], Group: f.Group, Count: f.Count})
		}
		if hi -= size; took < stepTarget/2 {
			size *= 2
		}
	}
	out.CompleteFrom = a.bounds[hi]
	slices.Reverse(out.Points)
	return nil
}

func (a *adding) step(lo, hi int) storage.SumStep {
	return storage.SumStep{
		Type: a.r.Type, Scope: a.r.Identity.Scope, Bounds: []time.Time{a.bounds[lo], a.bounds[hi]}, By: a.r.By,
		Nodes: a.r.Nodes, Sources: a.r.Sources, Names: a.r.Names,
	}
}

// read runs one read with its part of the time, or with all that is left.
// A day that was dropped meanwhile is read again without it.
func (a *adding) read(ctx context.Context, q *storage.SumStep, all bool, fn func(storage.SumStep) error) (time.Duration, error) {
	clk := a.s.o.Clock
	for {
		began := clk.Now()
		left := a.deadline.Sub(began)
		if left <= 0 {
			return 0, storage.ErrTimeout
		}
		if q.Timeout = left; !all {
			q.Timeout = max(min(left, a.s.o.Config().Timeout.D()/stepShare), time.Millisecond)
		}
		err := fn(*q)
		if errors.Is(err, storage.ErrDayDropped) && ctx.Err() == nil {
			if a.drops++; a.drops < maxDrops {
				continue
			}
		}
		return clk.Now().Sub(began), err
	}
}

// groups chooses the groups that are kept apart: the largest ones of the
// range or, when that takes too long, of its newest part.
func (a *adding) groups(ctx context.Context) (out [][]string, err error) {
	hi := len(a.bounds) - 1
	for size := hi; ; size = max(size/stepCut, 1) {
		q := a.step(hi-size, hi)
		_, err := a.read(ctx, &q, size == 1, func(q storage.SumStep) (err error) {
			out, err = a.s.o.Storage.LargestGroups(ctx, q, storage.MaxGroups)
			return err
		})
		if errors.Is(err, storage.ErrTimeout) && size > 1 && a.deadline.After(a.s.o.Clock.Now()) {
			continue
		}
		return out, err
	}
}

// oldest reads from when on days are stored.
func (a *adding) oldest(ctx context.Context, out *Counts) error {
	days, err := a.s.o.Storage.Days(ctx)
	for _, d := range days {
		at := d.Day.Time()
		if d.Type == a.r.Type && d.State != storage.DayDropped && (out.OldestStored == nil || at.Before(*out.OldestStored)) {
			out.OldestStored = &at
		}
	}
	if out.OldestStored != nil && !out.Range.From.Before(*out.OldestStored) {
		out.OldestStored = nil
	}
	return err
}
