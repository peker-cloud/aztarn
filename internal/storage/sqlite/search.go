// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/query/sqlgen"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// probeLimit is how many entries of an index are counted at most to choose
// what leads a search (research R-07).
const probeLimit = 2000

// Search implements storage.Searcher. The files are read from the newest
// start time to the oldest, until no other one can hold a newer call than
// those found.
func (r *Reader) Search(ctx context.Context, q storage.SearchStep) (*storage.SearchResult, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	out := &storage.SearchResult{}
	err := r.readWithin(ctx, "search", q.Timeout, func(ctx context.Context) error {
		days, err := r.daysBetween(ctx, storage.TypeCall, q.From, q.To)
		if err != nil {
			return err
		}
		if r.chosen != nil {
			r.chosen()
		}
		slices.SortFunc(days, func(a, b storage.Day) int {
			return cmp.Or(b.MaxStart.Compare(*a.MaxStart), b.Day.Time().Compare(a.Day.Time()))
		})
		var list []*storage.CallRow
		for _, d := range days {
			if len(list) > q.Limit && d.MaxStart.Before(list[q.Limit].FirstAt) {
				break
			}
			read := false
			if err := r.in(ctx, storage.TypeDay{Type: d.Type, Day: d.Day}, func(db *sql.DB) error {
				read = true
				stmt, args, err := searchStatement(ctx, db, &q)
				if err != nil {
					return err
				}
				more, err := collect(ctx, db, func(row scanner) (*storage.CallRow, error) { return scanCall(row, d.Day) }, stmt, args...)
				list = append(list, more...)
				return err
			}); err != nil {
				return err
			}
			if !read { // the day has no file any more
				return fmt.Errorf("%w: %s", storage.ErrDayDropped, d.Day)
			}
			slices.SortFunc(list, func(a, b *storage.CallRow) int { return compareCalls(b, a) })
			list = list[:min(len(list), q.Limit+1)]
		}
		if out.More = len(list) > q.Limit; out.More {
			list = list[:q.Limit]
		}
		out.Rows = make([]storage.CallRow, len(list))
		for i, c := range list {
			out.Rows[i] = *c
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// searchStatement selects one more call than the limit from a file. The
// index with the fewest entries for the query leads, when it has few; the
// start times lead otherwise, and the search ends at the limit.
func searchStatement(ctx context.Context, db *sql.DB, q *storage.SearchStep) (string, []any, error) {
	args := []any{micros(q.From), micros(q.To), q.Limit + 1}
	cond := "start_at >= ?1 AND start_at < ?2"
	if q.Before != nil {
		args = append(args, micros(q.Before.Start), q.Before.UUID[:])
		cond += " AND (start_at, call_uuid) < (?4, ?5)"
	}
	lead, err := chooseLead(ctx, db, sqlgen.Leads(q.Query))
	if err != nil {
		return "", nil, err
	}
	from := " INDEXED BY call_start WHERE "
	if lead != nil {
		rows := lead.Rows(len(args) + 1)
		args = append(args, rows.Args...)
		// The sum with 0 keeps the index of the start times out.
		from = " WHERE rowid IN (" + rows.SQL + ") AND "
		cond = "start_at + 0 >= ?1 AND start_at + 0 < ?2"
		if q.Before != nil {
			cond += " AND (start_at + 0, call_uuid) < (?4, ?5)"
		}
	}
	f := sqlgen.Compile(sqlgen.SQLite, q.Query, q.Scope, len(args)+1)
	order := " ORDER BY start_at DESC, call_uuid DESC LIMIT ?3"
	return selectCall + from + cond + " AND " + f.SQL + order, append(args, f.Args...), nil
}

// chooseLead counts what each lead finds, up to the limit; nil when all
// find more.
func chooseLead(ctx context.Context, db *sql.DB, leads []sqlgen.Lead) (*sqlgen.Lead, error) {
	var best *sqlgen.Lead
	least := probeLimit
	for i := range leads {
		rows := leads[i].Rows(2)
		var n int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM ("+rows.SQL+" LIMIT ?1)", append([]any{least}, rows.Args...)...).Scan(&n); err != nil {
			return nil, err
		}
		if n < least {
			best, least = &leads[i], n
		}
		if least == 0 {
			break
		}
	}
	return best, nil
}

// limited returns the time limit of a read.
func (r *Reader) limited(limit time.Duration) time.Duration {
	if limit > 0 {
		return limit
	}
	return r.o.ReadTimeout()
}
