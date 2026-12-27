// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// completeBack is how far back a start looks for quarters that a stop without
// warning left without what their minutes have.
const completeBack = 24 * time.Hour

// portion is how much is compared at once.
const portion = time.Hour

// Hold keeps the collector from writing until Complete ends.
func (c *Collector) Hold() {
	c.mu.Lock()
	c.held = true
	c.mu.Unlock()
}

// Complete adds to the quarters of the last day what their minutes have and
// they do not, and lets the collector write. Doing it again adds nothing.
func (c *Collector) Complete(ctx context.Context, s storage.QualityReader) (added int, err error) {
	defer func() {
		c.mu.Lock()
		c.held = false
		c.mu.Unlock()
	}()
	now := c.o.Clock.Now()
	to := now.Truncate(Quarter).Add(Quarter)
	for from := now.Add(-completeBack).Truncate(Quarter); from.Before(to); from = from.Add(portion) {
		end := from.Add(portion)
		if end.After(to) {
			end = to
		}
		minutes, err := sums(ctx, s, false, from, end, Quarter)
		if err != nil {
			return added, err
		}
		if len(minutes) == 0 {
			continue
		}
		quarters, err := sums(ctx, s, true, from, end, Quarter)
		if err != nil {
			return added, err
		}
		var rows []writeq.QualityRow
		seq := c.next()
		for at, values := range minutes {
			have := quarters[at]
			if have[total] != nil && (values[total] == nil || values[total].Observed < have[total].Observed) {
				continue // minutes are missing, and not the quarter
			}
			for k, v := range values {
				if q := have[k]; q != nil {
					v.Without(q)
					v.Sum -= q.Sum
					v.FindingSum -= q.FindingSum
					v.Observed -= q.Observed
					if v.Max <= q.Max {
						v.Max = 0
					}
					if v.FindingMax <= q.FindingMax {
						v.FindingMax = 0
					}
				}
				if !v.Empty() {
					rows = append(rows, newRow(seq, at, true, true, k, v))
				}
			}
		}
		added += c.write(rows)
	}
	return added, nil
}

func (c *Collector) next() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	return c.seq
}

func (c *Collector) write(rows []writeq.QualityRow) int {
	if len(rows) > 0 {
		slices.SortFunc(rows, func(a, b writeq.QualityRow) int {
			if d := a.At.Compare(b.At); d != 0 {
				return d
			}
			return compareKeys(a.QualityKey, b.QualityKey)
		})
		c.o.Push(&writeq.QualityRows{Rows: rows})
	}
	return len(rows)
}

// sums adds the stored rows of a time by steps.
func sums(ctx context.Context, s storage.QualityReader, quarters bool, from, to time.Time, step time.Duration) (table, error) {
	out := table{}
	err := s.ReadQuality(ctx, storage.QualityRange{Quarters: quarters, From: from, To: to, Access: access.Everything()}, func(r *writeq.QualityRow) error {
		v, err := Decode(r.Values)
		if err != nil {
			return err
		}
		at := r.At.Truncate(step).Unix()
		if out[at] == nil {
			out[at] = map[Key]*Values{}
		}
		if have := out[at][r.QualityKey]; have != nil {
			have.Add(v)
		} else {
			out[at][r.QualityKey] = v
		}
		return nil
	})
	return out, err
}

// Reasons why a day cannot be computed again.
var (
	ErrNotComplete  = errors.New("quality: calls of this day can still arrive")
	ErrNoCalls      = errors.New("quality: the calls of this day are not stored")
	ErrNoStatistics = errors.New("quality: the statistics of this day are not stored any more")
	// ErrBusy: calls arrive faster than they are stored. Try again later.
	ErrBusy = errors.New("quality: the write queue is filling up")
)

// Recomputed says what computing a day again found.
type Recomputed struct {
	Calls int
	Rows  int // of difference
	Next  int // the part of the day that follows; 0 when it is complete
}

// parts is how many parts a day has for Recompute.
const parts = int(24 * time.Hour / Quarter)

// Recompute compares one part of the statistics of a day, from 0 on, with its
// stored calls and writes the differences, unless dry. Doing it again writes
// nothing. It does not change the calls in progress at each moment, which no
// stored call has.
func (c *Collector) Recompute(ctx context.Context, s storage.QualityReader, rule storage.DayRule, day storage.Date, part int, dry bool) (out Recomputed, err error) {
	if part < 0 || part >= parts {
		return out, storage.ErrInvalid
	}
	if !rule.Complete(day, c.o.Clock.Now()) {
		return out, ErrNotComplete
	}
	days, err := s.Days(ctx)
	if err != nil {
		return out, err
	}
	stored := func(t storage.DayType) bool {
		return slices.ContainsFunc(days, func(d storage.Day) bool { return d.Type == t && d.Day == day && d.State != storage.DayDropped })
	}
	switch {
	case !stored(storage.TypeCall):
		return out, ErrNoCalls
	case !stored(storage.TypeMinute):
		return out, ErrNoStatistics
	}
	c.mu.Lock()
	limit := c.limit
	c.mu.Unlock()
	from := day.Time().Add(time.Duration(part) * Quarter)
	calls := map[bool]table{false: {}, true: {}}
	if out.Calls, err = eachCall(ctx, s, from, from.Add(Quarter), day, func(r *writeq.CallRecord) {
		v, keys := Of(r), Keys(r)
		for quarter, step := range map[bool]time.Duration{false: time.Minute, true: Quarter} {
			at := r.FirstAt.Truncate(step).Unix()
			values := calls[quarter][at]
			if values == nil {
				values = map[Key]*Values{}
				calls[quarter][at] = values
			}
			for _, k := range keys {
				put(values, k, v, limit)
			}
		}
	}); err != nil {
		return out, err
	}
	var rows []writeq.QualityRow
	seq := c.next()
	for quarter, step := range map[bool]time.Duration{false: time.Minute, true: Quarter} {
		if !quarter && !stored(storage.TypeQualityMinute) {
			continue
		}
		have, err := sums(ctx, s, quarter, from, from.Add(Quarter), step)
		if err != nil {
			return out, err
		}
		rows = append(rows, differences(seq, quarter, calls[quarter], have)...)
	}
	if out.Rows = len(rows); !dry {
		c.write(rows)
	}
	out.Next = (part + 1) % parts
	return out, nil
}

// differences are what has to be added to have, so that it counts the calls
// of want.
func differences(seq uint64, quarter bool, want, have table) (rows []writeq.QualityRow) {
	add := func(at int64, k Key, v *Values) {
		if v.HasCalls() {
			rows = append(rows, newRow(seq, at, quarter, true, k, v))
		}
	}
	for at, values := range want {
		for k, v := range values {
			if h := have[at][k]; h != nil {
				v.Without(h)
			}
			add(at, k, v)
		}
	}
	for at, values := range have {
		for k, v := range values {
			if want[at][k] == nil {
				x := &Values{}
				x.Without(v)
				add(at, k, x)
			}
		}
	}
	return rows
}

// eachCall reads the calls that started in a time. Those that are stored
// under an earlier day than the one of their start had no plausible time.
func eachCall(ctx context.Context, s storage.QualityReader, from, to time.Time, day storage.Date, fn func(*writeq.CallRecord)) (n int, err error) {
	q := storage.CallRange{From: from, To: to, Limit: storage.MaxList}
	for {
		p, err := s.ListCalls(ctx, q)
		if err != nil {
			return n, fmt.Errorf("the calls from %s: %w", from.Format(time.RFC3339), err)
		}
		for i := range p.Rows {
			if r := &p.Rows[i]; r.Day >= day {
				n++
				fn(r)
			}
		}
		if q.After = p.Next; q.After == nil {
			return n, nil
		}
	}
}
