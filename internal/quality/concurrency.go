// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// Presence says where a call in progress counts.
type Presence struct {
	Node              string // that observed it first
	TrunkIn, TrunkOut string
	Tenant, TenantOut string // the second one only when it is another one
	Finding           bool   // it has a finding so far: media in one direction, or none
	Destination       string // group of the called number; empty for none
	Partial           bool   // its beginning was not observed, so it is no attempt
}

// notRunning is the longest time between two looks at the clock. The
// collector looks every FlushEvery, so after a longer one it did not run,
// such as while the machine was suspended, and nothing is known of that time.
const notRunning = int64(time.Minute / time.Millisecond)

// minuteMS is a minute in milliseconds, the unit of this file.
const minuteMS = int64(time.Minute / time.Millisecond)

// level counts the calls in progress of one combination.
type level struct {
	calls, findings int64
	since           int64 // what is before is in v
	v               Concurrency
}

// settle adds the time until at.
func (l *level) settle(at int64) {
	l.v.Sum += l.calls * (at - l.since)
	l.v.FindingSum += l.findings * (at - l.since)
	l.since = at
}

// progress counts the calls in progress. The most at once is exact, because
// it is taken when a call begins.
type progress struct {
	levels   map[Key]*level // always with the total
	minute   int64          // begin of the current one
	at       int64          // the last look at the clock
	observed int64          // of the current minute
}

var total = Key{Scope: writeq.ScopeTotal}

func newProgress(now time.Time) *progress {
	at := now.UnixMilli()
	return &progress{levels: map[Key]*level{total: {since: at}}, minute: at - at%minuteMS, at: at}
}

// emit is called with what a minute had.
type emit func(minute int64, k Key, v *Values)

// advance moves the time on, and ends the minutes on the way.
func (p *progress) advance(now time.Time, fn emit) {
	at := now.UnixMilli()
	switch {
	case at < p.at && p.at-at < notRunning:
		return // the clock was set back a little: this time counts once
	case at < p.at, at-p.at > notRunning:
		p.end(at, fn)
		return
	}
	for next := p.minute + minuteMS; at >= next; next += minuteMS {
		p.observed += next - p.at
		p.at = next
		p.end(next, fn)
	}
	p.observed += at - p.at
	p.at = at
}

// end ends the current minute at the last look at the clock. The next one
// begins at another moment.
func (p *progress) end(next int64, fn emit) {
	p.now(fn)
	for k, l := range p.levels {
		if l.calls == 0 && k != total {
			delete(p.levels, k)
			continue
		}
		l.since, l.v = next, Concurrency{Max: l.calls, FindingMax: l.findings}
	}
	p.at, p.minute, p.observed = next, next-next%minuteMS, 0
}

// now calls fn with the current minute as it is.
func (p *progress) now(fn emit) {
	for k, l := range p.levels {
		l.settle(p.at)
		v := &Values{Concurrency: l.v}
		if k == total {
			v.Observed = p.observed
		}
		if !v.Empty() {
			fn(p.minute, k, v)
		}
	}
}

// count adds calls and findings to a combination. One that is new over the
// limit goes to Other, and leaves from there.
func (p *progress) count(k Key, calls, findings int64, limit int) {
	l := p.levels[k]
	if l == nil && limit > 0 && (len(p.levels) >= limit || calls < 0) {
		k, _ = folded(k)
		l = p.levels[k]
	}
	if l == nil {
		l = &level{since: p.at}
		p.levels[k] = l
	}
	l.settle(p.at)
	l.calls, l.findings = max(l.calls+calls, 0), max(l.findings+findings, 0)
	l.v.Max, l.v.FindingMax = max(l.v.Max, l.calls), max(l.v.FindingMax, l.findings)
}

// Moved tells that a call began (before is nil), ended (after is nil), or
// counts in another place or with a finding.
func (c *Collector) Moved(before, after *Presence) {
	c.mu.Lock()
	over := c.advance(c.o.Clock.Now())
	move := func(x *Presence, calls int64) {
		if x == nil {
			return
		}
		for _, k := range x.places() {
			c.progress.count(k, calls, calls*int64(flag(x.Finding)), c.limit)
		}
	}
	move(before, -1)
	move(after, 1)
	if before != nil {
		if n := c.present[*before]; n > 1 {
			c.present[*before] = n - 1
		} else {
			delete(c.present, *before)
		}
	}
	if after != nil {
		c.present[*after]++
	}
	for _, o := range c.observers {
		o.Moved(before, after)
	}
	c.mu.Unlock()
	c.tell(over)
}

// advance moves the time of the calls in progress on.
func (c *Collector) advance(now time.Time) (over int) {
	c.progress.advance(now, func(minute int64, k Key, v *Values) { over = max(over, c.add(minute/1000, []Key{k}, v)) })
	return over
}
