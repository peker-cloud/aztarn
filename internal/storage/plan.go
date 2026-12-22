// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"cmp"
	"slices"
	"time"
)

// Policy holds the settings that decide what is done with each day (R-09).
type Policy struct {
	Rule      DayRule
	Retention map[DayType]time.Duration // whole days; 0 keeps a type forever
	// PrepareDays is how many days after today must exist.
	PrepareDays int
	// Archive holds the types that are uploaded; empty while the archive
	// is off. With BeforeDrop their days stay until that is confirmed.
	Archive    map[DayType]bool
	BeforeDrop bool
}

// TypeDay names one data type of one day.
type TypeDay struct {
	Type DayType
	Day  Date
}

// DropStep is a day to drop.
type DropStep struct {
	TypeDay
	Reason DropReason
	// Unarchived tells that the archive wants this day and has not
	// confirmed it.
	Unarchived bool
}

// Plan is the maintenance work that is due.
type Plan struct {
	Prepare []Date
	Drop    []DropStep // oldest first, the detail of a day before its rows
	Freeze  []TypeDay  // complete days in their first state
	Archive []TypeDay  // days of the selected types without a confirmed upload
	// Waiting are the expired days that are kept until their upload is
	// confirmed.
	Waiting []TypeDay
}

// ExpiresAt returns when d may be dropped, and false when it never expires:
// a stored day at its end plus the retention of its type, a rehydrated one
// at the time it was given.
func (p *Policy) ExpiresAt(d Day) (time.Time, bool) {
	if d.Origin == OriginRehydrated {
		if d.ExpiresAt == nil {
			return time.Time{}, false
		}
		return *d.ExpiresAt, true
	}
	r := p.Retention[d.Type]
	return d.Day.Add(1).Time().Add(r), r > 0
}

// MakePlan returns what is due at now for the stored days. It changes
// nothing, and the same days give the same plan.
func MakePlan(days []Day, p Policy, now time.Time) Plan {
	var out Plan
	have := map[TypeDay]bool{}
	for _, d := range days {
		td := TypeDay{d.Type, d.Day}
		have[td] = true
		if d.State == DayDropped {
			continue
		}
		at, expires := p.ExpiresAt(d)
		expired := expires && !now.Before(at)
		if d.Origin == OriginRehydrated {
			if expired {
				out.Drop = append(out.Drop, DropStep{TypeDay: td, Reason: DropExpired})
			}
			continue
		}
		// Records can still arrive for a day that is not complete, even
		// when a short retention has ended.
		if !p.Rule.Complete(d.Day, now) {
			continue
		}
		missing := p.Archive[d.Type] && d.State != DayArchived
		if expired && !(missing && p.BeforeDrop) {
			out.Drop = append(out.Drop, DropStep{TypeDay: td, Reason: DropRetention, Unarchived: missing})
			continue
		}
		if expired {
			out.Waiting = append(out.Waiting, td)
		}
		if d.State == DayPrepared {
			out.Freeze = append(out.Freeze, td)
		}
		if missing {
			out.Archive = append(out.Archive, td)
		}
	}
	today := DateOf(now)
	for i := range p.PrepareDays + 1 {
		d := today.Add(i)
		if slices.ContainsFunc(DayTypes, func(t DayType) bool { return !have[TypeDay{t, d}] }) {
			out.Prepare = append(out.Prepare, d)
		}
	}
	slices.SortFunc(out.Drop, func(a, b DropStep) int { return dropOrder(a.TypeDay, b.TypeDay) })
	for _, l := range [][]TypeDay{out.Freeze, out.Archive, out.Waiting} {
		slices.SortFunc(l, dropOrder)
	}
	return out
}

// dropOrder puts older days first, and the detail of a day before its rows:
// a row without detail can be read, detail without its row cannot be found.
func dropOrder(a, b TypeDay) int {
	rank := func(t DayType) int {
		if t == TypeDetail {
			return -1
		}
		return slices.Index(DayTypes, t)
	}
	return cmp.Or(cmp.Compare(a.Day, b.Day), cmp.Compare(rank(a.Type), rank(b.Type)))
}

// PreparedAhead returns how many days after today, without a gap, exist for
// every data type.
func PreparedAhead(days []Day, now time.Time) int {
	have := map[Date]int{}
	for _, d := range days {
		if d.State == DayPrepared && d.Origin == OriginLive {
			have[d.Day]++
		}
	}
	n := 0
	for have[DateOf(now).Add(n+1)] == len(DayTypes) {
		n++
	}
	return n
}

// Limits after which maintenance is overdue (FR-037).
const (
	MinPreparedDays = 2
	MaxDropDelay    = 48 * time.Hour
)

// DropDelay returns for how long the oldest droppable day has been waiting
// for its drop, 0 when none is.
func DropDelay(days []Day, p Policy, now time.Time) time.Duration {
	var most time.Duration
	drop := MakePlan(days, p, now).Drop
	for _, d := range days {
		if at, ok := p.ExpiresAt(d); ok && slices.ContainsFunc(drop, func(s DropStep) bool { return s.TypeDay == TypeDay{d.Type, d.Day} }) {
			most = max(most, now.Sub(at))
		}
	}
	return most
}
