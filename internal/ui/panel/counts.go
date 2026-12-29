// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

const (
	// Minutes are those of the chart, the last one still going on.
	Minutes = 60

	countsEvery = time.Minute
	// again is how long sums of what is over are kept. A correction of an
	// older minute shows after that time.
	again     = 15 * time.Minute
	maxSums   = 128 // scopes and zones in memory; those that nobody follows go first
	forgotten = 5 * time.Minute
)

// Counts are the calls of today and of the last hour, whatever the filter.
type Counts struct {
	AsOf      time.Time `json:"as_of"`
	TodayFrom time.Time `json:"today_from"`
	// Today are the calls that began today, with those in progress; nil
	// while the storage does not say it.
	Today   *uint64  `json:"today"`
	Minutes ByMinute `json:"minutes"`
	// LastWeek are all the calls of the same minutes seven days before; nil
	// when they are not stored.
	LastWeek []uint64 `json:"last_week"`
	Reason   *string  `json:"reason"` // the code why the values of the storage are not here
	// Incomplete: calls of today over the limit of combinations may be of
	// this scope, and are not counted.
	Incomplete bool `json:"incomplete"`
}

// ByMinute are calls by the minute in which they began. Those that ended
// are nil while the storage does not say them.
type ByMinute struct {
	From       time.Time `json:"from"` // the first minute
	Answered   []uint64  `json:"answered"`
	Cancelled  []uint64  `json:"cancelled"`
	Failed     []uint64  `json:"failed"`
	Other      []uint64  `json:"other"` // ended without an outcome of their own
	InProgress []uint64  `json:"in_progress"`
}

// sums are the Counts of a scope and a zone.
type sums struct {
	scope  access.Scope
	zone   *time.Location
	panels int
	used   time.Time

	reading chan struct{} // closed when the read in progress ends; nil without one
	read    time.Time     // when the last one began
	kept    kept          // only the read in progress uses it
	last    *Counts
	hours   *Strip
	seq     uint64
	event   []byte
}

// kept is what is over and seldom read again.
type kept struct {
	from, to   time.Time // of today
	today      uint64
	todayAt    time.Time
	incomplete bool // today

	weekFrom time.Time
	week     []uint64 // by minute; nil when it is not stored
	weekAt   time.Time
}

// sum returns the sums of a scope and a zone.
func (b *Boards) sum(s access.Scope, zone *time.Location) *sums {
	key := scopeKey(s) + "\n" + zone.String()
	x := b.sums[key]
	if x == nil {
		b.forget()
		x = &sums{scope: s, zone: zone}
		b.sums[key] = x
	}
	x.used = b.o.Clock.Now()
	return x
}

// forget makes room for one more.
func (b *Boards) forget() {
	now := b.o.Clock.Now()
	for full := len(b.sums) >= maxSums; ; full = false {
		oldest := ""
		for k, x := range b.sums {
			switch {
			case x.panels > 0 || x.reading != nil:
			case now.Sub(x.used) > forgotten:
				delete(b.sums, k)
			case oldest == "" || x.used.Before(b.sums[oldest].used):
				oldest = k
			}
		}
		if !full || oldest == "" || len(b.sums) < maxSums {
			return
		}
		delete(b.sums, oldest)
	}
}

// due tells whether the minute of the last read is over.
func (x *sums) due(now time.Time) bool {
	return !now.Truncate(countsEvery).Equal(x.read.Truncate(countsEvery))
}

// sumsDue reads what somebody follows, unless the collector needs the time.
func (b *Boards) sumsDue(now time.Time) {
	for _, x := range b.sums {
		if x.panels > 0 && x.reading == nil && (x.last == nil || !b.slow && x.due(now)) {
			b.start(x, now)
		}
	}
}

// start reads the counts without the lock.
func (b *Boards) start(x *sums, now time.Time) {
	x.reading, x.read = make(chan struct{}), now
	b.reads.Go(func() {
		c := x.count(b.ctx, b.o.Counts, b.o.Pending, now)
		var hours *Strip
		if b.o.Quality != nil {
			hours = x.strip(b.ctx, b.o.Quality, b.o.Trunks())
		}
		// The calls that end meanwhile are in both or in none for a moment.
		calls := b.o.Hub.Current(nil, x.scope)
		b.mu.Lock()
		defer b.mu.Unlock()
		c.add(calls)
		x.last = c
		x.event = event("counts", c)
		if x.hours = hours; hours != nil {
			x.event = append(x.event, event("quality", hours)...)
		}
		x.seq++
		close(x.reading)
		x.reading = nil
		for p := range b.panels {
			if p.sums == x {
				p.call()
			}
		}
	})
}

// add counts the calls in progress, which the storage does not have.
func (c *Counts) add(calls []*live.IndexRow) {
	c.Minutes.InProgress = make([]uint64, Minutes)
	today := uint64(0)
	for _, r := range calls {
		if !r.FirstAt.Before(c.TodayFrom) {
			today++
		}
		if i := minute(c.Minutes.From, r.FirstAt); i >= 0 {
			c.Minutes.InProgress[i]++
		}
	}
	if c.Today != nil {
		*c.Today += today
	}
}

// minute returns the position of a moment in the chart, or -1.
func minute(from, at time.Time) int {
	if at.Before(from) || !at.Before(from.Add(Minutes*time.Minute)) {
		return -1
	}
	return int(at.Sub(from) / time.Minute)
}

type (
	counter func(context.Context, search.CountRequest) (*search.Counts, error)
	waiting func(access.Scope, func(minute time.Time, outcome string, n uint64))
)

// count reads what the storage has.
func (x *sums) count(ctx context.Context, read counter, pending waiting, now time.Time) *Counts {
	from := now.Truncate(time.Minute).Add(-(Minutes - 1) * time.Minute).UTC()
	c := &Counts{AsOf: now.UTC(), TodayFrom: query.StartOfDay(now, x.zone).UTC(), Minutes: ByMinute{From: from}}
	var err error = errcode.New(errcode.APIStorageNotAvailable)
	if read != nil {
		err = x.stored(ctx, read, pending, now, c)
	}
	if err != nil {
		c.Today, c.LastWeek = nil, nil
		c.Minutes = ByMinute{From: from}
		code := errcode.StorageUnreachable
		if e, ok := errors.AsType[*errcode.Error](err); ok {
			code = e.Code
		}
		c.Reason = new(code.ID())
	}
	return c
}

var errPartial = errcode.New(errcode.SearchNoProgress)

// ask reads one range, whole or not at all.
func (x *sums) ask(ctx context.Context, read counter, from, to time.Time, step time.Duration, by ...storage.Dimension) (*search.Counts, error) {
	// Every person with this scope gets the same, so nobody in particular
	// asks for it.
	who := &access.Identity{Kind: "panel", ID: scopeKey(x.scope), Scope: x.scope}
	out, err := read(ctx, search.CountRequest{
		Identity: who, Type: storage.TypeMinute, Step: step, By: by,
		Range: query.RangeText{From: from.UTC().Format(time.RFC3339Nano), To: to.UTC().Format(time.RFC3339Nano), Zone: x.zone.String()},
	})
	if err == nil && out.Partial {
		err = errPartial
	}
	return out, err
}

func (x *sums) stored(ctx context.Context, read counter, pending waiting, now time.Time, c *Counts) error {
	k := &x.kept
	// What is recent changes: it has the chart, and is one or two hours long.
	recent := now.Truncate(time.Hour).Add(-time.Hour)
	if c.TodayFrom.Before(recent) {
		if !k.from.Equal(c.TodayFrom) || !k.to.Equal(recent) || now.Sub(k.todayAt) >= again {
			n, err := x.ask(ctx, read, c.TodayFrom, recent, 24*time.Hour)
			if err != nil {
				return err
			}
			k.from, k.to, k.todayAt, k.today, k.incomplete = c.TodayFrom, recent, now, 0, n.Incomplete
			for _, p := range n.Points {
				k.today += p.Count
			}
		}
	} else {
		k.today, k.from, k.incomplete = 0, time.Time{}, false
	}
	n, err := x.ask(ctx, read, recent, now, time.Minute, storage.ByName)
	if err != nil {
		return err
	}
	c.Incomplete = k.incomplete || n.Incomplete
	m := &c.Minutes
	m.Answered, m.Cancelled, m.Failed, m.Other = make([]uint64, Minutes), make([]uint64, Minutes), make([]uint64, Minutes), make([]uint64, Minutes)
	today := k.today
	add := func(at time.Time, name string, n uint64) {
		if !at.Before(c.TodayFrom) {
			today += n
		}
		i := minute(m.From, at)
		if i < 0 {
			return
		}
		switch name {
		case assembly.OutcomeAnswered:
			m.Answered[i] += n
		case assembly.OutcomeCancelled:
			m.Cancelled[i] += n
		case assembly.OutcomeFailed:
			m.Failed[i] += n
		default:
			m.Other[i] += n
		}
	}
	for _, p := range n.Points {
		name := ""
		if p.Group >= 0 {
			name = n.Groups[p.Group][0]
		}
		add(p.At, name, p.Count)
	}
	// A minute is stored some time after it is over: without these the last
	// ones would look as if traffic fell.
	if pending != nil {
		pending(x.scope, add)
	}
	c.Today = &today
	return x.lastWeek(ctx, read, now, c)
}

// lastWeek has the same hour of the clock of the person, also when the clock
// was changed meanwhile.
func (x *sums) lastWeek(ctx context.Context, read counter, now time.Time, c *Counts) error {
	k := &x.kept
	from := c.Minutes.From.In(x.zone).AddDate(0, 0, -7)
	i := int(from.Sub(k.weekFrom) / time.Minute)
	if k.weekAt.IsZero() || now.Sub(k.weekAt) >= again || i < 0 || i > int(again/time.Minute) {
		const length = Minutes*time.Minute + again
		n, err := x.ask(ctx, read, from, from.Add(length), time.Minute)
		if err != nil {
			return err
		}
		k.weekFrom, k.weekAt, k.week, i = from, now, nil, 0
		if n.OldestStored == nil && len(n.Points) > 0 {
			k.week = make([]uint64, length/time.Minute)
			for _, p := range n.Points {
				if at := int(p.At.Sub(from) / time.Minute); at >= 0 && at < len(k.week) {
					k.week[at] += p.Count
				}
			}
		}
	}
	if k.week != nil {
		c.LastWeek = slices.Clone(k.week[i : i+Minutes])
	}
	return nil
}

// Shot is what a panel would show at a moment.
type Shot struct {
	Rows   []*live.IndexRow
	Total  int
	Active int // of the scope, whatever the filter
	Nodes  []Node
	Along  map[string]int // calls in progress by trunk
	Counts *Counts        // nil when they are not there yet
	Strip  *Strip         // the same
	Slow   bool
	Sizes  map[string]correlation.Size // of the whole calls of Rows
}

// Look returns the state of the moment. It waits for the counts of the
// storage as long as ctx.
func (b *Boards) Look(ctx context.Context, q *query.Query, s access.Scope, size int, zone *time.Location) Shot {
	rows := b.o.Hub.Current(q, s)
	all := rows
	if q != nil && q.Root != nil {
		all = b.o.Hub.Current(nil, s)
	}
	active, along := map[string]int{}, map[string]int{}
	for _, r := range all {
		add(active, r.NodeIDs, 1)
		add(along, trunksOf(r, &s), 1)
	}
	out := Shot{Rows: rows[:min(size, len(rows))], Total: len(rows), Active: len(all), Nodes: nodesOf(b.o.Nodes(), s.SeesNode, active), Along: along}
	out.Sizes = b.o.Hub.Sizes(out.Rows, s)
	now := b.o.Clock.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	x := b.sum(s, zone)
	if x.reading == nil && (x.last == nil || x.due(now) && !b.slow) {
		b.start(x, now)
	}
	if done := x.reading; done != nil {
		b.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		}
		b.mu.Lock()
	}
	out.Counts, out.Strip, out.Slow = x.last, x.hours, b.slow
	return out
}
