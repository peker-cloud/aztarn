// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // hosts and containers can lack the files (R-23)

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Range selects calls with From <= start < To. Both are in UTC and have
// microseconds.
type Range struct{ From, To time.Time }

// RangeText is a range as it was asked for.
type RangeText struct {
	From, To string // times; without To the range ends now
	Last     string // a duration before now, instead of From and To
	Zone     string // IANA name for times without an offset; UTC when empty
}

// Parse returns the absolute range. Without any text it is the last def
// before now. A mistake is an *Error.
func (r RangeText) Parse(now time.Time, def time.Duration) (Range, error) {
	out, err := r.parse(now, def)
	if err != nil {
		return Range{}, err
	}
	return out, nil
}

func (r RangeText) parse(now time.Time, def time.Duration) (Range, *Error) {
	now = now.UTC().Truncate(time.Microsecond)
	loc := time.UTC
	if r.Zone != "" {
		var err error
		if loc, err = time.LoadLocation(r.Zone); err != nil || r.Zone == "Local" {
			return Range{}, badRange(say(i18n.Key("query.range.zone"), r.Zone))
		}
	}
	if r.Last != "" {
		if r.From != "" || r.To != "" {
			return Range{}, badRange(say(i18n.Key("query.range.both")))
		}
		d, ok := Last(r.Last)
		if !ok {
			return Range{}, badRange(say(i18n.Key("query.range.last"), r.Last))
		}
		return Range{now.Add(-d), now}, nil
	}
	out := Range{To: now}
	var err *Error
	if r.To != "" {
		if out.To, err = moment(r.To, loc); err != nil {
			return Range{}, err
		}
	}
	out.From = out.To.Add(-def)
	if r.From != "" {
		if out.From, err = moment(r.From, loc); err != nil {
			return Range{}, err
		}
	}
	if !out.From.Before(out.To) {
		return Range{}, badRange(say(i18n.Key("query.range.empty")))
	}
	return out, nil
}

// Check refuses a range longer than most, unless q asks for an exact number
// or Call-ID (FR-005).
func (r Range) Check(q *Query, most time.Duration) error {
	if r.To.Sub(r.From) <= most || q.Exact() {
		return nil
	}
	return &Error{Code: errcode.SearchRangeTooLong, args: []any{Days(most)}}
}

// Days writes a duration as it is configured, such as 7d or 36h.
func Days(d time.Duration) string {
	const day = 24 * time.Hour
	if d >= day && d%day == 0 {
		return strconv.FormatInt(int64(d/day), 10) + "d"
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s
}

// Last reads a duration of whole seconds, minutes, hours or days, such as
// 15m, 24h or 7d.
func Last(s string) (time.Duration, bool) {
	if s == "" {
		return 0, false
	}
	unit := map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour}[s[len(s)-1]]
	n, ok := integer(s[:len(s)-1])
	if !ok || unit == 0 || n < 1 || n > int64(100*365*24*time.Hour/unit) {
		return 0, false
	}
	return time.Duration(n) * unit, true
}

// LastText writes a duration for Last, in the largest unit that has no
// remainder. Less than a second counts as one.
func LastText(d time.Duration) string {
	n := int64((d + time.Second - 1) / time.Second)
	switch {
	case n%86400 == 0 && n > 86400:
		return strconv.FormatInt(n/86400, 10) + "d"
	case n%3600 == 0:
		return strconv.FormatInt(n/3600, 10) + "h"
	case n%60 == 0:
		return strconv.FormatInt(n/60, 10) + "m"
	}
	return strconv.FormatInt(n, 10) + "s"
}

// layouts are those of a local time.
var layouts = []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"}

// moment reads a time with its offset, or the time of a clock in loc. When
// the clock shows a time twice, it is the first one; a time that it never
// shows is refused.
func moment(s string, loc *time.Location) (time.Time, *Error) {
	bad := badRange(say(i18n.Key("query.range.time"), s))
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		var wall time.Time
		for _, l := range layouts {
			if wall, err = time.Parse(l, s); err == nil {
				break
			}
		}
		if err != nil {
			return time.Time{}, bad
		}
		var found bool
		if t, found = clockTime(wall, loc); !found {
			return time.Time{}, badRange(say(i18n.Key("query.range.skipped"), s, loc.String()))
		}
	}
	t = t.UTC().Truncate(time.Microsecond)
	if t.Year() < 1970 || t.Year() > 9998 {
		return time.Time{}, bad
	}
	return t, nil
}

// clockTime finds the first moment at which a clock in loc shows wall.
func clockTime(wall time.Time, loc *time.Location) (first time.Time, found bool) {
	const face = "2006-01-02 15:04:05.999999999"
	for _, near := range []time.Duration{-24 * time.Hour, 0, 24 * time.Hour} {
		_, offset := wall.Add(near).In(loc).Zone()
		t := wall.Add(-time.Duration(offset) * time.Second)
		if t.In(loc).Format(face) == wall.Format(face) && (!found || t.Before(first)) {
			first, found = t, true
		}
	}
	return first, found
}
