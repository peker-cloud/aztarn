// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// Date is a UTC day: the partition key of all call data. It is declared
// next to the records that carry it.
type Date = writeq.Date

// DateOf returns the UTC day of t.
func DateOf(t time.Time) Date { return writeq.DateOf(t) }

// ParseDate reads YYYY-MM-DD.
func ParseDate(s string) (Date, error) { return writeq.ParseDate(s) }

// Reasons a record is stored under another day than the one it started
// (collector_storage_redirected_total).
const (
	RedirectImplausible = "implausible_time"
	RedirectComplete    = "day_complete"
	RedirectClosed      = "day_closed" // archived or dropped while the record waited
)

// queueAllowance covers batches that wait in the write queue.
const queueAllowance = time.Hour

// DayRule holds the settings that decide when a day is complete (R-02).
type DayRule struct {
	MaxDuration time.Duration // timeouts.max_duration
	CloseGrace  time.Duration // timeouts.close_grace
	LateWindow  time.Duration // assembly.late_window
}

// CompleteAt returns when d is complete: no record of a call that started
// in it can still arrive.
func (r DayRule) CompleteAt(d Date) time.Time {
	return d.Add(1).Time().Add(r.MaxDuration + r.CloseGrace + r.LateWindow + queueAllowance)
}

// Complete reports whether d is complete at now.
func (r DayRule) Complete(d Date, now time.Time) bool { return !now.Before(r.CompleteAt(d)) }

// DayOf returns the storage day of a call that started at start and closed
// at closed: the UTC day of its start. When that day is later than
// tomorrow, unknown or already complete, it is the day of the close, and
// redirected is the reason to count.
func (r DayRule) DayOf(start, closed time.Time) (day Date, redirected string) {
	today := DateOf(closed)
	switch d := DateOf(start); {
	case start.IsZero() || d > today.Add(1):
		return today, RedirectImplausible
	case r.Complete(d, closed):
		return today, RedirectComplete
	default:
		return d, ""
	}
}

// State returns the state of d at now: a prepared day is open from its
// first instant and complete from CompleteAt.
func (r DayRule) State(d Day, now time.Time) DayState {
	switch {
	case d.State != DayPrepared || d.Origin == OriginRehydrated:
		return d.State
	case r.Complete(d.Day, now):
		return DayComplete
	case !now.Before(d.Day.Time()):
		return DayOpen
	}
	return DayPrepared
}
