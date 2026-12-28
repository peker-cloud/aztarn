// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package format

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Absent is shown for a value that is not known. It is never written as 0.
const Absent = "–"

// Format writes values in a language and time zone. The rules are the same
// in internal/ui/assets/js/format.js.
type Format struct {
	group, point string
	space        string // before a percent sign
	months       []string
	zone         *time.Location
}

// New returns the format of a language; without a zone, UTC.
func New(lang string, zone *time.Location) *Format {
	l := i18n.For(lang)
	f := &Format{group: ",", point: ".", months: strings.Fields(l.T("ui.js.months")), zone: zone}
	if l.Lang() == "es" {
		f.group, f.point, f.space = ".", ",", " "
	}
	if zone == nil {
		f.zone = time.UTC
	}
	return f
}

// Or writes a value, or that it is absent.
func Or[T any](v *T, write func(T) string) string {
	if v == nil {
		return Absent
	}
	return write(*v)
}

// Number writes a whole number: 1,234.
func (f *Format) Number(n int64) string { return f.grouped(strconv.FormatInt(n, 10)) }

func (f *Format) grouped(s string) string {
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + f.group + s[i:]
	}
	return sign + s
}

// Decimal writes a number with digits after the point. Half goes up.
func (f *Format) Decimal(v float64, digits int) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return Absent
	}
	scale := math.Pow10(digits)
	n := int64(math.Floor(math.Abs(v)*scale + 0.5))
	s := strconv.FormatInt(n, 10)
	if len(s) <= digits {
		s = strings.Repeat("0", digits-len(s)+1) + s
	}
	whole, rest := s[:len(s)-digits], s[len(s)-digits:]
	out := f.grouped(whole)
	if digits > 0 {
		out += f.point + rest
	}
	if v < 0 && n > 0 {
		out = "-" + out
	}
	return out
}

// Percent writes 1.3%. What is not 0 or 100 is not written as such.
func (f *Format) Percent(v float64) string {
	unit := f.space + "%"
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return Absent
	case v == math.Trunc(v):
		return f.Number(int64(v)) + unit
	case v > 0 && v < 0.05:
		return "<" + f.Decimal(0.1, 1) + unit
	case v >= 99.95 && v < 100:
		return ">" + f.Decimal(99.9, 1) + unit
	}
	return f.Decimal(v, 1) + unit
}

// Bytes writes a size: 1.5 KiB, from 10 on without a fraction.
func (f *Format) Bytes(n int64) string {
	v, units := float64(n), []string{"KiB", "MiB", "GiB", "TiB"}
	if n < 1024 {
		return f.Number(n) + " B"
	}
	i := -1
	for ; v >= 1023.95 && i < len(units)-1; i++ {
		v /= 1024
	}
	digits := 0
	if v < 9.95 {
		digits = 1
	}
	return f.Decimal(v, digits) + " " + units[i]
}

// Duration writes the length of a call: 1:05 or 1:05:05.
func (f *Format) Duration(d time.Duration) string {
	s := int64(max(d, 0) / time.Second)
	two := func(n int64) string { return pad(int(n), 2) }
	if s < 3600 {
		return strconv.FormatInt(s/60, 10) + ":" + two(s%60)
	}
	return strconv.FormatInt(s/3600, 10) + ":" + two(s/60%60) + ":" + two(s%60)
}

// Millis writes a short time: 240 ms.
func (f *Format) Millis(d time.Duration) string { return f.Number(d.Milliseconds()) + " ms" }

func pad(n, width int) string {
	s := strconv.Itoa(n)
	return strings.Repeat("0", max(width-len(s), 0)) + s
}

func (f *Format) day(t time.Time) string { return strconv.Itoa(t.Day()) + " " + f.months[t.Month()-1] }

// Date writes 5 Mar 2026.
func (f *Format) Date(t time.Time) string {
	if t.IsZero() {
		return Absent
	}
	t = t.In(f.zone)
	return f.day(t) + " " + strconv.Itoa(t.Year())
}

// Clock writes 15:04, and Day 5 Mar, for a list whose heading has the zone.
func (f *Format) Clock(t time.Time) string { return t.In(f.zone).Format("15:04") }

// Day writes the day of a moment without its year.
func (f *Format) Day(t time.Time) string { return f.day(t.In(f.zone)) }

// Time writes a moment with its date and zone.
func (f *Format) Time(t time.Time) string {
	if t.IsZero() {
		return Absent
	}
	return f.Date(t) + ", " + t.In(f.zone).Format(time.TimeOnly) + " " + f.Zone(t)
}

// Exact writes a time with its milliseconds, for a list that names its day
// and zone.
func (f *Format) Exact(t time.Time) string {
	if t.IsZero() {
		return Absent
	}
	return t.In(f.zone).Format("15:04:05.000")
}

// Zone writes the offset at a moment: UTC-03:00. Abbreviations such as CST
// belong to several zones.
func (f *Format) Zone(t time.Time) string {
	if o := offset(t.In(f.zone)); o != "+00:00" {
		return "UTC" + o
	}
	return "UTC"
}

func offset(t time.Time) string { return t.Format("-07:00") }

// Column writes the times of a list, whose heading has the zone.
type Column struct {
	f        *Format
	from, to time.Time
}

// Over returns the column of a list whose times are from one moment to
// another.
func (f *Format) Over(from, to time.Time) Column { return Column{f, from.In(f.zone), to.In(f.zone)} }

// Heading writes the zone; two when the clock changed in between.
func (c Column) Heading() string {
	a, b := c.f.Zone(c.from), c.f.Zone(c.to)
	if a == b {
		return a
	}
	return a + ", " + b
}

// Cell writes a time with the parts of its date that are not the same in
// the whole list, and with its offset when the clock changed in between, so
// that an hour that is repeated can be told apart.
func (c Column) Cell(t time.Time) string {
	if t.IsZero() {
		return Absent
	}
	t = t.In(c.f.zone)
	s := t.Format(time.TimeOnly)
	switch {
	case c.from.Year() != c.to.Year():
		s = c.f.Date(t) + " " + s
	case c.from.YearDay() != c.to.YearDay():
		s = c.f.day(t) + " " + s
	}
	if offset(c.from) != offset(c.to) {
		s += " " + offset(t)
	}
	return s
}
