// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rows

import (
	"fmt"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Values converts a record to the values of its columns.
type Values struct {
	Call, Detail func(*writeq.CallRecord, storage.Date) []any
	Addition     func(*writeq.LateAddition, storage.Date) []any
	Aggregate    func(*writeq.AggregateRow, storage.Date) []any
	Quality      func(*writeq.QualityRow, storage.Date) []any
	Tx           func(*writeq.NonInviteTx, storage.Date) []any
	Link         func(*storage.Link, storage.Date) []any
	// PerDay makes a Table for each day; otherwise one holds every day.
	PerDay bool
}

// Table is the new rows of one table.
type Table struct {
	Name    string
	Type    storage.DayType
	Day     storage.Date // only with Values.PerDay
	Columns []string
	Rows    [][]any
}

// Plan is a batch as rows, with what to count once it is stored.
type Plan struct {
	Tables []*Table
	// Starts holds the smallest and largest time of the rows of a day: the
	// start of a call, or the minute of an aggregate.
	Starts     map[storage.TypeDay][2]time.Time
	Redirected int // records stored under the current day
	TooLarge   int // blocks over the limit, not stored
}

// Days returns the days that a batch names, with today first.
func Days(batch []writeq.Record, today storage.Date) []storage.Date {
	out := []storage.Date{today}
	add := func(d storage.Date) {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	for _, r := range batch {
		switch r := r.(type) {
		case *writeq.CallRecord:
			add(r.Day)
		case *writeq.LateAddition:
			add(r.Day)
		case *writeq.NonInviteTx:
			add(r.Day)
		case *writeq.Link:
			add(r.Call.Day)
		case *writeq.AggregateRows:
			for i := range r.Rows {
				add(storage.DateOf(r.Rows[i].Minute))
			}
		case *writeq.QualityRows:
			for i := range r.Rows {
				add(storage.DateOf(r.Rows[i].At))
			}
		}
	}
	return out
}

// Open tells whether a day accepts records.
func Open(d *storage.Day) bool {
	return d.State == storage.DayPrepared && d.Origin == storage.OriginLive
}

// NewPlan turns a batch into rows. open holds the days that can be written.
// A record whose day is closed, or was never prepared, goes to the current
// day (R-02).
func NewPlan(batch []writeq.Record, today storage.Date, open map[storage.TypeDay]bool, v Values) (*Plan, error) {
	p := &Plan{Starts: map[storage.TypeDay][2]time.Time{}}
	var missing error
	dayFor := func(d storage.Date, types ...storage.DayType) storage.Date {
		isOpen := func(d storage.Date) bool {
			return !slices.ContainsFunc(types, func(t storage.DayType) bool { return !open[storage.TypeDay{Type: t, Day: d}] })
		}
		if isOpen(d) {
			return d
		}
		if !isOpen(today) {
			missing = fmt.Errorf("%w: %s is not prepared", storage.ErrUnavailable, today)
		}
		p.Redirected++
		return today
	}
	add := func(name string, t storage.DayType, d storage.Date, columns []string, row []any) {
		if !v.PerDay {
			d = 0
		}
		i := slices.IndexFunc(p.Tables, func(x *Table) bool { return x.Name == name && x.Day == d })
		if i < 0 {
			i = len(p.Tables)
			p.Tables = append(p.Tables, &Table{Name: name, Type: t, Day: d, Columns: columns})
		}
		p.Tables[i].Rows = append(p.Tables[i].Rows, row)
	}
	large := func(b []byte) {
		if len(b) > calldetail.MaxBlock {
			p.TooLarge++
		}
	}
	for _, r := range batch {
		switch r := r.(type) {
		case *writeq.CallRecord:
			d := dayFor(r.Day, storage.TypeCall, storage.TypeDetail)
			p.start(storage.TypeCall, d, r.FirstAt)
			add("call", storage.TypeCall, d, CallColumns, v.Call(r, d))
			add("call_detail", storage.TypeDetail, d, DetailColumns, v.Detail(r, d))
			large(r.Detail)
		case *writeq.LateAddition:
			d := dayFor(r.Day, storage.TypeDetail)
			add("call_addition", storage.TypeDetail, d, AdditionColumns, v.Addition(r, d))
			large(r.Detail)
		case *writeq.AggregateRows:
			for i := range r.Rows {
				a := &r.Rows[i]
				name, t, columns := "minute_aggregate", storage.TypeMinute, CallCountColumns
				if a.Kind == writeq.KindMethod {
					name, t, columns = "non_invite_aggregate", storage.TypeNonInvite, AggregateColumns
				}
				d := dayFor(storage.DateOf(a.Minute), t)
				p.start(t, d, a.Minute)
				add(name, t, d, columns, v.Aggregate(a, d))
			}
		case *writeq.QualityRows:
			for i := range r.Rows {
				q := &r.Rows[i]
				name, t := "quality_minute", storage.TypeQualityMinute
				if q.Quarter {
					name, t = "quality_quarter", storage.TypeMinute
				}
				d := dayFor(storage.DateOf(q.At), t)
				p.start(t, d, q.At)
				add(name, t, d, QualityColumns, v.Quality(q, d))
			}
		case *writeq.NonInviteTx:
			d := dayFor(r.Day, storage.TypeNonInviteTx)
			add("non_invite_tx", storage.TypeNonInviteTx, d, TxColumns, v.Tx(r, d))
			large(r.Detail)
		case *writeq.Link:
			// Under another day nobody would find it.
			if open[storage.TypeDay{Type: storage.TypeLegLink, Day: r.Call.Day}] {
				add("leg_link", storage.TypeLegLink, r.Call.Day, LinkColumns, v.Link(r, r.Call.Day))
			}
		default:
			return nil, fmt.Errorf("storage: unknown record %T", r)
		}
	}
	return p, missing
}

func (p *Plan) start(t storage.DayType, d storage.Date, at time.Time) {
	k := storage.TypeDay{Type: t, Day: d}
	r, ok := p.Starts[k]
	if !ok {
		r = [2]time.Time{at, at}
	}
	if at.Before(r[0]) {
		r[0] = at
	}
	if at.After(r[1]) {
		r[1] = at
	}
	p.Starts[k] = r
}
