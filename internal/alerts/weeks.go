// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Past reads the stored statistics of a time by quarters of an hour.
type Past interface {
	// Past calls each with every quarter of each object, and running with
	// every quarter in which the collector was running.
	Past(ctx context.Context, q quality.PastRequest, each func(at time.Time, name string, v *quality.Values), running func(at time.Time)) error
}

const (
	// ahead is for how long the values that were read are enough: when the
	// storage does not answer, the rule goes on until then (R-04).
	ahead = 3 * quality.Quarter
	// retryPast is when a read that failed is repeated.
	retryPast = time.Minute
)

// past are the values of previous weeks that a rule compares with. Rules that
// need the same ones share them.
type past struct {
	key     string
	request quality.PastRequest // without its times
	def     *definitions.AlertRule
	name    string
	need    need
	weeks   int
	window  time.Duration
	loc     *time.Location

	quarter time.Time // for which they were read; zero: never
	until   time.Time
	failed  bool
	bytes   int64
	running map[int64]bool                 // by the start of a quarter, Unix
	cells   map[int64]map[string]*pastCell // the same, and by object
}

// pastCell is a quarter of an hour of an object.
type pastCell struct {
	counts [4]int64 // of need.counts, and then the calls; or attempts
	dist   quality.Distribution
}

func newPast(r *definitions.AlertRule, zone *time.Location) *past {
	m, _ := r.Measured()
	p := &past{def: r, name: m.Name, need: needs[m.Name], window: r.WindowTime(), loc: zone}
	if len(r.Schedule) > 0 {
		if l, err := time.LoadLocation(r.Schedule[0].Zone); err == nil {
			p.loc = l
		}
	}
	p.weeks, _ = r.Parameters.WeeksInUse()
	p.request = requestOf(r)
	b, _ := json.Marshal([]any{p.name, r.Parameters.PercentileInUse(), r.Parameters.Codes, r.Parameters.Share, p.weeks, p.window, p.loc.String(), p.request})
	p.key = string(b)
	return p
}

// requestOf asks for what a rule looks at.
func requestOf(r *definitions.AlertRule) quality.PastRequest {
	l := &r.Limits
	q := quality.PastRequest{Tenants: l.Tenants, Trunks: l.Trunks, Nodes: l.Nodes, Destinations: l.Destinations}
	if by := r.Division(); by != definitions.ByAll {
		q.By = by
	}
	return q
}

// statusesOf are the SIP statuses of codes and classes.
func statusesOf(list []string) map[int]bool {
	out := map[int]bool{}
	for _, c := range list {
		class, whole := strings.CutSuffix(c, "xx")
		for status := range 700 {
			s := string([]byte{byte('0' + status/100), byte('0' + status/10%10), byte('0' + status%10)})
			if whole && s[:1] == class || s == c {
				out[status] = true
			}
		}
	}
	return out
}

// weeksBefore is when a clock showed the same time some weeks before.
func (p *past) weeksBefore(t time.Time, weeks int) (time.Time, bool) {
	local := t.In(p.loc)
	y, m, d := local.Date()
	return query.ClockTime(time.Date(y, m, d-7*weeks, local.Hour(), local.Minute(), local.Second(), 0, time.UTC), p.loc)
}

// read gets what the windows that end in the next quarters need, for as long
// as ahead says.
func (p *past) read(ctx context.Context, src Past, now time.Time, ahead time.Duration) (*past, error) {
	out := *p
	out.quarter, out.until, out.failed = now.Truncate(quality.Quarter), now.Truncate(quality.Quarter).Add(ahead), false
	out.running, out.cells, out.bytes = map[int64]bool{}, map[int64]map[string]*pastCell{}, 0
	codes := statusesOf(p.def.Parameters.Codes)
	for w := 1; w <= p.weeks; w++ {
		from, ok := p.weeksBefore(out.quarter.Add(-p.window), w)
		if !ok {
			continue
		}
		q := p.request
		q.From = from.Truncate(quality.Quarter)
		q.To = from.Add(p.window + ahead + quality.Quarter).Truncate(quality.Quarter)
		err := src.Past(ctx, q, func(at time.Time, name string, v *quality.Values) {
			cells := out.cells[at.Unix()]
			if cells == nil {
				cells = map[string]*pastCell{}
				out.cells[at.Unix()] = cells
			}
			c := cells[name]
			if c == nil {
				if len(cells) >= MaxObjects {
					return
				}
				c = &pastCell{}
				cells[name] = c
				out.bytes += 160
			}
			switch p.name {
			case definitions.AlertAttempts:
				c.counts[0] += v.Counts[quality.Attempts]
			case definitions.AlertCodes:
				c.counts[0] += v.Counts[quality.Calls]
				for _, x := range v.Codes {
					if codes[x.Status] {
						c.counts[1] += x.N
					}
				}
			default:
				for i, n := range p.need.counts {
					c.counts[i] += v.Counts[n]
				}
				if p.need.dist != nil {
					d := p.need.dist(v)
					c.dist.Add(d, 1)
					out.bytes += int64(16 * len(d))
				}
			}
		}, func(at time.Time) { out.running[at.Unix()] = true })
		if err != nil {
			return nil, err
		}
	}
	return &out, nil
}

func (p *past) take(x *past) {
	p.quarter, p.until, p.failed, p.running, p.cells, p.bytes = x.quarter, x.until, false, x.running, x.cells, x.bytes
}

// usual returns how to get the values that a window ending now had in the
// previous weeks, the objects that there were, and of how many weeks there is
// something. state says why there are none.
func (p *past) usual(now time.Time, most int64) (value func(string) (float64, int64), names map[string]bool, weeks int, state, reason string) {
	switch {
	case p.quarter.IsZero() && !p.failed:
		return nil, nil, 0, StateCollecting, ""
	case p.quarter.IsZero() || !now.Before(p.until):
		return nil, nil, 0, StateNotEvaluated, ReasonStorage
	case p.bytes > most/4:
		return nil, nil, 0, StateNotEvaluated, ReasonMemory
	}
	type piece struct {
		cells  map[string]*pastCell
		weight int64 // seconds
	}
	var pieces []piece
	for w := 1; w <= p.weeks; w++ {
		from, ok := p.weeksBefore(now.Add(-p.window), w)
		if !ok {
			continue
		}
		to, had := from.Add(p.window), false
		for at := from.Truncate(quality.Quarter); at.Before(to); at = at.Add(quality.Quarter) {
			begin, end := at, at.Add(quality.Quarter)
			if begin.Before(from) {
				begin = from
			}
			if end.After(to) {
				end = to
			}
			cells := p.cells[at.Unix()]
			had = had || p.running[at.Unix()] || len(cells) > 0
			pieces = append(pieces, piece{cells, int64(end.Sub(begin) / time.Second)})
		}
		if had {
			weeks++
		}
	}
	names = map[string]bool{}
	for _, x := range pieces {
		for n := range x.cells {
			names[n] = true
		}
	}
	const quarter = int64(quality.Quarter / time.Second)
	return func(name string) (float64, int64) {
		var counts [4]int64
		var v quality.Values
		var bins []int64
		var known int64 // calls in which it was measured
		if p.need.scale != nil {
			bins = make([]int64, p.need.scale.Len())
		}
		for _, x := range pieces {
			c := x.cells[name]
			if c == nil {
				continue
			}
			for i, n := range c.counts {
				counts[i] += n * x.weight
			}
			for _, b := range c.dist {
				if known += b.N * x.weight; bins != nil {
					bins[b.At] += b.N * x.weight
				}
			}
		}
		// The mean of a window; shares and percentiles are of all together.
		mean := func(n int64) float64 { return float64(n) / float64(quarter) / float64(max(weeks, 1)) }
		of := func(n int64) int64 { return int64(math.Round(float64(n) / float64(quarter))) }
		switch p.name {
		case definitions.AlertAttempts:
			return mean(counts[0]), of(counts[0])
		case definitions.AlertCodes:
			if !p.def.Parameters.Share {
				return mean(counts[1]), of(counts[0])
			}
			if counts[0] == 0 {
				return 0, 0
			}
			return 100 * float64(counts[1]) / float64(counts[0]), of(counts[0])
		}
		if p.need.scale != nil {
			percent := int64(p.def.Parameters.PercentileInUse())
			if p.name == "mos_p50" {
				percent = 50
			}
			if known == 0 {
				return 0, 0
			}
			var n int64
			at := slices.IndexFunc(bins, func(x int64) bool { n += x; return n*100 >= known*percent })
			value := p.need.scale.Middle(at)
			if p.name == "srd" {
				value /= 1000
			}
			return value, of(known)
		}
		for i, c := range p.need.counts {
			v.Counts[c] = counts[i]
		}
		if known > 0 {
			v.Loss = quality.Distribution{{N: known}}
		}
		value, n := v.Metric(p.name)
		return value, of(n)
	}, names, weeks, "", ""
}

// ReadPast reads what the rules compare with, one after another, where it is
// not there yet for this quarter of an hour. It tells whether all of it could
// be read.
func (e *Engine) ReadPast(ctx context.Context) (all bool) {
	e.mu.Lock()
	list := make([]*past, 0, len(e.pasts))
	for _, p := range e.pasts {
		list = append(list, p)
	}
	e.mu.Unlock()
	all = true
	for _, p := range list {
		now, _ := e.clock()
		if ctx.Err() != nil {
			return false
		}
		if p.quarter.Equal(now.Truncate(quality.Quarter)) && !p.failed {
			continue
		}
		got, err := p.read(ctx, e.o.Past, now, ahead)
		e.mu.Lock()
		if err != nil {
			all, p.failed = false, true
			e.o.Log.Debug("previous weeks were not read", "error", err)
		} else {
			p.take(got)
		}
		e.mu.Unlock()
	}
	return all
}

// readPast reads at the start of every quarter of an hour.
func (e *Engine) readPast(ctx context.Context) {
	for {
		now := e.o.Clock.Now()
		wait := now.Truncate(quality.Quarter).Add(quality.Quarter).Sub(now)
		if !e.ReadPast(ctx) {
			wait = min(wait, retryPast)
		}
		e.mu.Lock()
		for _, p := range e.pasts {
			if p.quarter.IsZero() && !p.failed { // a rule that was enabled meanwhile
				wait = 0
			}
		}
		e.mu.Unlock()
		if wait == 0 {
			continue
		}
		t := e.o.Clock.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C():
		case <-e.newPast:
			t.Stop()
		}
	}
}
