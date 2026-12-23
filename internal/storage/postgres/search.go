// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/query/sqlgen"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Search implements storage.Searcher. A call is found by its start time,
// whatever day it is stored under.
func (r *Reader) Search(ctx context.Context, q storage.SearchStep) (*storage.SearchResult, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	out := &storage.SearchResult{}
	err := r.readWithin(ctx, "search", q.Timeout, func(ctx context.Context, tx pgx.Tx) error {
		days, err := callDays(ctx, tx, " AND min_start < $1 AND max_start >= $2", q.To, q.From)
		if err != nil || len(days) == 0 {
			return err
		}
		if r.chosen != nil {
			r.chosen()
		}
		sql, args := searchStatement(&q, days)
		found, err := tx.Query(ctx, sql, append([]any{pgx.QueryExecModeDescribeExec}, args...)...)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(found, func(r pgx.CollectableRow) (*storage.CallRow, error) { return scanCall(r) })
		if err != nil {
			return err
		}
		if err := stillStored(ctx, tx, "call", days); err != nil {
			return err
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

// searchStatement selects one more call than the limit, which tells whether
// there are more. The days are literals, so that the planner sees only
// their tables; it plans for the values of the parameters.
func searchStatement(q *storage.SearchStep, days []storage.Date) (string, []any) {
	args := []any{q.From, q.To, q.Limit + 1}
	sql := selectCall + " WHERE day IN ('" + strings.Join(dayStrings(days), "', '") + "') AND start_at >= $1 AND start_at < $2"
	if q.Before != nil {
		args = append(args, q.Before.Start, pgUUID(q.Before.UUID))
		sql += " AND (start_at, call_uuid) < ($4, $5)"
	}
	f := sqlgen.Compile(sqlgen.PostgreSQL, q.Query, q.Scope, len(args)+1)
	return sql + " AND " + f.SQL + " ORDER BY start_at DESC, call_uuid DESC LIMIT $3", append(args, f.Args...)
}

// stillStored returns ErrDayDropped when a table of days was not read
// because it is being dropped. The snapshot of the transaction still lists
// such a day, while its table is already gone: PostgreSQL then reads the
// other days without an error. The functions used here see the present
// state; the detachment that waits for older transactions is in the
// snapshot. A table that was read cannot go away before the transaction
// ends.
func stillStored(ctx context.Context, tx pgx.Tx, table string, days []storage.Date) error {
	names := make([]string, len(days))
	for i, d := range days {
		names[i] = partition(table, d)
	}
	var gone bool
	err := tx.QueryRow(ctx, "SELECT coalesce(bool_or(pg_partition_root(to_regclass(n)) IS NULL"+
		" OR EXISTS (SELECT 1 FROM pg_inherits WHERE inhrelid = to_regclass(n) AND inhdetachpending)), false) FROM unnest($1::text[]) AS t(n)", names).Scan(&gone)
	if err == nil && gone {
		err = fmt.Errorf("%w: %s", storage.ErrDayDropped, strings.Join(dayStrings(days), ", "))
	}
	return err
}
