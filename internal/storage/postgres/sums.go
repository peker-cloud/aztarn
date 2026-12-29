// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/sqlgen"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// storedDays returns every stored day of a type, newest first. A record is
// stored under the current day when its own one is closed or was never
// prepared, so its time does not say which days can hold it.
func storedDays(ctx context.Context, tx pgx.Tx, t storage.DayType) ([]storage.Date, error) {
	found, err := tx.Query(ctx, "SELECT day FROM ops.storage_day WHERE type = $1 AND state <> 'dropped' ORDER BY day DESC", string(t))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(found, func(r pgx.CollectableRow) (storage.Date, error) {
		var t time.Time
		err := r.Scan(&t)
		return storage.DateOf(t), err
	})
}

func inDays(days []storage.Date) string {
	return "day IN ('" + strings.Join(dayStrings(days), "', '") + "')"
}

// overDays runs fn on the stored days of a type, whose table name it gets,
// unless there are none. ErrDayDropped: one of them is gone.
func (r *Reader) overDays(ctx context.Context, op string, limit time.Duration, t storage.DayType, fn func(ctx context.Context, tx pgx.Tx, table string, days []storage.Date) error) error {
	return r.readWithin(ctx, op, limit, func(ctx context.Context, tx pgx.Tx) error {
		days, err := storedDays(ctx, tx, t)
		if err != nil || len(days) == 0 {
			return err
		}
		if r.chosen != nil {
			r.chosen()
		}
		if err := fn(ctx, tx, dayTables[t][0], days); err != nil {
			return err
		}
		return stillStored(ctx, tx, dayTables[t][0], days)
	})
}

var dimensionColumns = map[storage.Dimension]string{storage.ByNode: "node_id", storage.BySource: "source_addr", storage.ByName: "name"}

// sumRows is the source of the counts: the condition of a statement whose
// first two parameters are the limits of the time.
func sumRows(q *storage.SumStep, days []storage.Date, args []any) (string, []any) {
	sql := " WHERE " + inDays(days) + " AND minute >= $1 AND minute < $2"
	for _, f := range [...]struct {
		column string
		values []string
	}{{"node_id", q.Nodes}, {"source_addr", q.Sources}, {"name", q.Names}} {
		if len(f.values) > 0 {
			args = append(args, f.values)
			sql += " AND " + f.column + " = ANY($" + strconv.Itoa(len(args)) + "::text[])"
		}
	}
	scope := sqlgen.CompileCounts(sqlgen.PostgreSQL, q.Scope, len(args)+1)
	if q.Type == storage.TypeNonInvite {
		scope = sqlgen.Compile(sqlgen.PostgreSQL, &query.Query{Place: query.Transactions}, q.Scope, len(args)+1)
	}
	return sql + " AND " + scope.SQL, append(args, scope.Args...)
}

// SumAggregates implements storage.Summer.
func (r *Reader) SumAggregates(ctx context.Context, q storage.SumStep) (out []storage.Sum, err error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	err = r.overDays(ctx, "sum", q.Timeout, q.Type, func(ctx context.Context, tx pgx.Tx, table string, days []storage.Date) error {
		args := []any{q.Bounds[0], q.Bounds[len(q.Bounds)-1], q.Bounds}
		group, join := "0", ""
		if len(q.By) > 0 {
			group = "coalesce(g.n, 0) - 1"
			var lists, names, on []string
			for i, d := range q.By {
				keys := make([]string, len(q.Groups))
				for j, g := range q.Groups {
					keys[j] = g[i]
				}
				args = append(args, keys)
				name := "k" + strconv.Itoa(i)
				lists, names = append(lists, "$"+strconv.Itoa(len(args))+"::text[]"), append(names, name)
				on = append(on, "g."+name+" = "+dimensionColumns[d])
			}
			join = " LEFT JOIN unnest(" + strings.Join(lists, ", ") + ") WITH ORDINALITY AS g(" + strings.Join(names, ", ") + ", n) ON " + strings.Join(on, " AND ")
		}
		where, args := sumRows(&q, days, args)
		found, err := tx.Query(ctx, "SELECT width_bucket(minute, $3::timestamptz[]) - 1, "+group+", sum(count)::bigint FROM calls."+table+join+where+" GROUP BY 1, 2 ORDER BY 1, 2", args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(found, func(r pgx.CollectableRow) (s storage.Sum, err error) {
			var n int64
			err = r.Scan(&s.Step, &s.Group, &n)
			s.Count = uint64(n)
			return s, err
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// LargestGroups implements storage.Summer.
func (r *Reader) LargestGroups(ctx context.Context, q storage.SumStep, limit int) (out [][]string, err error) {
	if err := q.Validate(); err != nil || len(q.By) == 0 || limit < 1 {
		return nil, storage.ErrInvalid
	}
	err = r.overDays(ctx, "sum", q.Timeout, q.Type, func(ctx context.Context, tx pgx.Tx, table string, days []storage.Date) error {
		where, args := sumRows(&q, days, []any{q.Bounds[0], q.Bounds[len(q.Bounds)-1], limit})
		var columns, order []string
		for _, d := range q.By {
			c := dimensionColumns[d]
			columns, order = append(columns, c), append(order, c+` COLLATE "C"`)
		}
		by := strings.Join(columns, ", ")
		found, err := tx.Query(ctx, "SELECT ARRAY["+by+"] FROM calls."+table+where+" GROUP BY "+by+" ORDER BY sum(count) DESC, "+strings.Join(order, ", ")+" LIMIT $3", args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(found, pgx.RowTo[[]string])
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

var selectTx = "SELECT " + strings.Join(rows.TxColumns[:len(rows.TxColumns)-2], ", ")

// scanTx reads the columns of a transaction without its block, and then
// more.
func scanTx(row pgx.CollectableRow, more ...any) (*storage.TransactionRow, error) {
	r := &storage.TransactionRow{}
	var day time.Time
	var src, dst netip.Prefix
	var srcPort, dstPort int32
	id := pgUUID(r.UUID)
	if err := row.Scan(append([]any{
		&day, &id, &r.StartAt, &r.EndAt, &r.Node, &r.Method, &r.FinalStatus, &src, &srcPort, &dst, &dstPort, &r.FromURI, &r.ToURI, &r.Messages,
	}, more...)...); err != nil {
		return nil, err
	}
	r.UUID, r.Day, r.StartAt = id.Bytes, storage.DateOf(day), r.StartAt.UTC()
	if r.EndAt != nil {
		r.EndAt = new(r.EndAt.UTC())
	}
	r.Src, r.Dst = *addrPort(&src, &srcPort), *addrPort(&dst, &dstPort)
	return r, nil
}

// Transactions implements storage.TransactionReader.
func (r *Reader) Transactions(ctx context.Context, q storage.SearchStep) (*storage.TransactionResult, error) {
	if err := q.ValidateTransactions(); err != nil {
		return nil, err
	}
	out := &storage.TransactionResult{}
	err := r.overDays(ctx, "transactions", q.Timeout, storage.TypeNonInviteTx, func(ctx context.Context, tx pgx.Tx, table string, days []storage.Date) error {
		args := []any{q.From, q.To, q.Limit + 1}
		sql := selectTx + " FROM calls." + table + " WHERE " + inDays(days) + " AND start_at >= $1 AND start_at < $2"
		if q.Before != nil {
			args = append(args, q.Before.Start, pgUUID(q.Before.UUID))
			sql += " AND (start_at, tx_uuid) < ($4, $5)"
		}
		f := sqlgen.Compile(sqlgen.PostgreSQL, q.Query, q.Scope, len(args)+1)
		sql += " AND " + f.SQL + " ORDER BY start_at DESC, tx_uuid DESC LIMIT $3"
		found, err := tx.Query(ctx, sql, append(append([]any{pgx.QueryExecModeDescribeExec}, args...), f.Args...)...)
		if err != nil {
			return err
		}
		out.Rows, err = pgx.CollectRows(found, func(r pgx.CollectableRow) (storage.TransactionRow, error) {
			t, err := scanTx(r)
			if err != nil {
				return storage.TransactionRow{}, err
			}
			return *t, nil
		})
		if out.More = len(out.Rows) > q.Limit; out.More {
			out.Rows = out.Rows[:q.Limit]
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ReadTransaction implements storage.TransactionReader.
func (r *Reader) ReadTransaction(ctx context.Context, id writeq.UUID, s access.Scope) (*storage.StoredTransaction, error) {
	out := &storage.StoredTransaction{State: storage.StateNotFound}
	err := r.readWithin(ctx, "transactions", 0, func(ctx context.Context, tx pgx.Tx) error {
		days, err := storedDays(ctx, tx, storage.TypeNonInviteTx)
		if err != nil || len(days) == 0 {
			return err
		}
		parts := make([]string, len(days))
		for i, d := range days {
			parts[i] = selectTx + ", dict_id, block FROM calls.non_invite_tx WHERE day = '" + d.String() + "' AND tx_uuid = $1"
		}
		found, err := tx.Query(ctx, strings.Join(parts, " UNION ALL "), pgx.QueryExecModeDescribeExec, pgUUID(id))
		if err != nil {
			return err
		}
		var dict int32
		var block []byte
		row, err := pgx.CollectOneRow(found, func(r pgx.CollectableRow) (*storage.TransactionRow, error) { return scanTx(r, &dict, &block) })
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || !s.AllowsNode(row.Node) {
			return err
		}
		return out.Decode(row, uint32(dict), block)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
