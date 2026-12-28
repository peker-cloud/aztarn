// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/live"
)

// Pace of the look at calls in progress (006 R-07).
const (
	lookFirst   = 3 * time.Second // after the answer, whether there is media
	lookEvery   = 2 * time.Second
	lookSettled = 30 * time.Second // when nothing changed for longer than any minimum
	lookAfter   = 4 * time.Second  // the end of the conversation, for the last counters
	lookIdle    = 5 * time.Second  // while no rule is in use
	// quietAfter is how long a flow has no packets before it counts as
	// stopped. Media that is missing for calmLeast is seen stopped by some
	// look.
	quietAfter = 1900 * time.Millisecond
	calmLeast  = 5 * time.Second
)

// Looker evaluates the rules about absent media on calls in progress.
type Looker interface {
	// Paused tells whether receiving and storing calls need what the looks
	// use.
	Paused() bool
	// Wait returns the shortest and the longest minimum duration in use for a
	// call. It is false when no rule is.
	Wait(c *Call) (shortest, longest time.Duration, ok bool)
	// Look evaluates the rules on the state up to a moment. kept is what the
	// look before left, or nil when there are other messages since then.
	Look(c *Call, end int64, kept any) (found []live.Provisional, keep any)
}

// looked is what the looks at a call remember.
type looked struct {
	begun     bool
	found     []live.Provisional
	hops      int // when kept was made
	kept      any
	state     uint64 // which flows had packets
	calm      bool   // they went in both directions
	steady    bool   // as they did each time since the answer
	checkedAt int64  // of state
	changedAt int64  // of state
	fullAt    int64  // the last time the rules ran; 0: never
	endedAt   int64  // when the end of the conversation was seen
}

// Provisional returns the findings so far of a call in progress.
func (c *Call) Provisional() []live.Provisional { return c.look.found }

// beginLooks plans the first look at a call that was answered.
func (s *Shard) beginLooks(c *Call) {
	if s.d.Looks == nil || c.answeredAt == 0 || c.look.begun {
		return
	}
	c.look.begun = true
	s.name(c)
	wait, _, ok := s.d.Looks.Wait(c)
	switch {
	case !ok:
		wait = lookIdle
	case wait >= calmLeast:
		wait = lookFirst
	}
	s.looks.schedule(c, c.answeredAt+int64(wait))
}

// look looks at the calls whose turn it is. Under pressure they wait.
func (s *Shard) look(now time.Time) {
	if s.d.Looks == nil || s.looks.len() == 0 || s.d.Looks.Paused() {
		return
	}
	nowNS := now.UnixNano()
	s.looks.due(nowNS, func(c *Call) {
		if s.calls[c.CallID] != c {
			return
		}
		s.name(c)
		next := lookEvery
		shortest, longest, ok := s.d.Looks.Wait(c)
		switch {
		case !ok:
			next = lookIdle
			s.found(c, nil)
		case s.over(c, shortest):
			c.look.kept = nil
			return
		case c.State == Confirmed && nowNS < c.answeredAt+int64(shortest):
			// No rule can say anything yet.
			s.check(c, nowNS)
			next = min(next, time.Duration(c.answeredAt+int64(shortest)-nowNS))
		case s.toLook(c, nowNS, shortest, longest):
			s.lookAt(c, now)
		}
		if c.State != Confirmed {
			if c.look.endedAt == 0 {
				c.look.endedAt = nowNS
			}
			if nowNS-c.look.endedAt >= int64(lookAfter) {
				c.look.kept = nil
				return
			}
		}
		s.looks.schedule(c, nowNS+int64(next))
	})
}

// check reads which flows have packets.
func (s *Shard) check(c *Call, now int64) {
	l := &c.look
	state, calm := s.flowing(c, now)
	if state != l.state {
		l.state, l.changedAt = state, now
	}
	// Media that was missing for calmLeast between two checks that are
	// further apart would not have been seen.
	last := l.checkedAt
	if last == 0 {
		last, l.steady = c.answeredAt, true
	}
	l.steady = l.steady && calm && now-last <= int64(lookFirst+time.Second)
	l.calm, l.checkedAt = calm, now
}

// over tells whether a call ended with media in both directions to its end,
// so that the rules have nothing to say of its last seconds.
func (s *Shard) over(c *Call, shortest time.Duration) bool {
	l := &c.look
	return c.State != Confirmed && l.calm && (l.fullAt != 0 || l.steady) && shortest >= calmLeast && !slices.ContainsFunc(l.found, live.Provisional.Open)
}

// toLook tells whether the rules can say something new of a call.
func (s *Shard) toLook(c *Call, now int64, shortest, longest time.Duration) bool {
	l := &c.look
	s.check(c, now)
	if l.fullAt == 0 {
		if !l.steady || shortest < calmLeast {
			return true
		}
		l.fullAt = now // as if they had run: there was nothing to find
	}
	if l.calm && shortest >= calmLeast && !slices.ContainsFunc(l.found, live.Provisional.Open) {
		l.kept = nil
		return false
	}
	settled := now-l.changedAt > int64(longest+2*lookEvery)
	return !settled || now-l.fullAt >= int64(lookSettled)
}

// flowing returns the flows that have packets now, with the number of flows
// and messages, and whether media goes in both directions wherever there was
// some.
func (s *Shard) flowing(c *Call, now int64) (state uint64, calm bool) {
	state = uint64(len(c.Hops))<<40 | uint64(len(c.Flows)&0xff)<<32
	node, heard := "", now
	for i, f := range c.Flows {
		if f.Node != node {
			node, heard = f.Node, s.heard(f.Node, now)
		}
		last, _ := s.d.Corrector.Correct(f.Node, f.Snapshot.GetStats().GetLastAtNs())
		if heard-last <= int64(quietAfter) {
			state |= 1 << (i % 32)
		}
	}
	calm = len(c.Flows) > 0 && len(c.Flows) <= 32
	for i := 0; calm && i < len(c.Flows); i++ {
		f, back := c.Flows[i], false
		for j, x := range c.Flows {
			back = back || state&(1<<j) != 0 && x.Node == f.Node && x.Key.Src.Addr() == f.Key.Dst.Addr() && x.Key.Dst.Addr() == f.Key.Src.Addr()
		}
		calm = back && state&(1<<i) != 0
	}
	return state, calm
}

// heard returns up to when what a node saw is known.
func (s *Shard) heard(node string, now int64) int64 {
	if s.d.Heard != nil {
		if at, ok := s.d.Heard(node); ok {
			return min(at, now)
		}
	}
	return now
}

func (s *Shard) lookAt(c *Call, now time.Time) {
	names := s.covered(c, now)
	end := now.UnixNano()
	for _, n := range names {
		end = min(end, s.heard(n, end))
	}
	s.dropped(c, names, end)
	l := &c.look
	if l.hops != len(c.Hops) {
		s.order(c)
		l.hops, l.kept = len(c.Hops), nil
	}
	l.fullAt = now.UnixNano()
	var found []live.Provisional
	found, l.kept = s.d.Looks.Look(c, end, l.kept)
	s.found(c, found)
}

// found keeps what a look found, and tells it when it is new.
func (s *Shard) found(c *Call, list []live.Provisional) {
	if !slices.EqualFunc(c.look.found, list, live.Provisional.Same) {
		c.look.found = list
		s.present(c)
		s.markDirty(c)
	}
}
