// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// Reader reads through at most Options.ReaderConnections connections. Each
// read is one transaction with one snapshot and a time limit that the
// server applies; a read waits for a free connection within that limit.
type Reader struct {
	o     Options
	slots chan *pgx.Conn // nil: not connected yet

	background bool // for jobs (Background)

	// chosen runs between the choice of the days of a search and their
	// reading, in tests.
	chosen func()
}

var _ storage.Reader = (*Reader)(nil)

// NewReader returns a reader that connects when it is used.
func NewReader(o Options) *Reader {
	r := &Reader{o: o.withDefaults()}
	r.slots = make(chan *pgx.Conn, r.o.ReaderConnections)
	for range r.o.ReaderConnections {
		r.slots <- nil
	}
	return r
}

// Close waits for the reads in progress and ends every connection.
func (r *Reader) Close() {
	for range cap(r.slots) {
		if c := <-r.slots; c != nil {
			closeConn(c)
		}
	}
	for range cap(r.slots) {
		r.slots <- nil
	}
}

// readGrace is how much longer than the server's limit the client waits.
const readGrace = 500 * time.Millisecond

// read runs fn in a read-only transaction and measures it as op.
func (r *Reader) read(ctx context.Context, op string, fn func(ctx context.Context, tx pgx.Tx) error) error {
	return r.readWithin(ctx, op, 0, fn)
}

// readWithin is read with a time limit of its own unless it is 0.
func (r *Reader) readWithin(ctx context.Context, op string, limit time.Duration, fn func(ctx context.Context, tx pgx.Tx) error) error {
	start := r.o.Clock.Now()
	if limit == 0 {
		limit = r.o.ReadTimeout()
	}
	limit = max(limit, time.Millisecond) // 0 would be no limit for the server
	rctx, cancel := context.WithTimeout(ctx, limit+readGrace)
	defer cancel()
	err := classify(r.tx(rctx, limit, fn))
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		err = ctx.Err() // the server says that a statement was canceled, not why
	} else if err != nil && rctx.Err() != nil {
		err = fmt.Errorf("%w: %w", storage.ErrTimeout, context.DeadlineExceeded)
	}
	result := "ok"
	switch {
	case errors.Is(err, storage.ErrTimeout):
		result = "timeout"
	case errors.Is(err, context.Canceled):
		result = "canceled"
	case err != nil:
		result = "error"
	}
	if op != "" {
		r.o.Metrics.Histogram("collector_storage_read_seconds", op, result).Observe(r.o.Clock.Now().Sub(start).Seconds())
	}
	return err
}

func (r *Reader) tx(ctx context.Context, limit time.Duration, fn func(ctx context.Context, tx pgx.Tx) error) error {
	var conn *pgx.Conn
	select {
	case conn = <-r.slots:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() {
		// A request to cancel can reach the server late and would then end
		// the next statement of the connection.
		if conn != nil && ctx.Err() != nil && !conn.IsClosed() {
			closeConn(conn)
		}
		if conn != nil && conn.IsClosed() {
			conn = nil
		}
		r.slots <- conn
	}()
	begin := pgx.TxOptions{BeginQuery: fmt.Sprintf("begin isolation level repeatable read, read only; set local statement_timeout = %d", limit.Milliseconds())}
	if r.background {
		begin.BeginQuery += "; set local max_parallel_workers_per_gather = 0"
	}
	var tx pgx.Tx
	var err error
	if conn != nil {
		// A connection that waited may have been ended by the server.
		if tx, err = conn.BeginTx(ctx, begin); err != nil && !conn.IsClosed() {
			return err
		}
	}
	if tx == nil || err != nil {
		if conn, err = r.o.connect(ctx, RoleReader); err != nil {
			return err
		}
		if tx, err = conn.BeginTx(ctx, begin); err != nil {
			return err
		}
	}
	err = fn(ctx, tx)
	// Nothing was written: a rollback also ends a failed transaction.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if rerr := tx.Rollback(rctx); err == nil {
		err = rerr
	}
	return err
}

// Version returns the stored schema version.
func (r *Reader) Version(ctx context.Context) (v int, err error) {
	err = r.read(ctx, "", func(ctx context.Context, tx pgx.Tx) (err error) {
		v, err = storedVersion(ctx, tx)
		return err
	})
	return v, err
}

func (r *Reader) checkRights(ctx context.Context) error {
	return r.read(ctx, "", func(ctx context.Context, tx pgx.Tx) error { return checkRole(ctx, tx, RoleReader) })
}

// Days implements storage.Reader.
func (r *Reader) Days(ctx context.Context) (out []storage.Day, err error) {
	err = r.read(ctx, "", func(ctx context.Context, tx pgx.Tx) (err error) {
		out, err = listDays(ctx, tx)
		return err
	})
	return out, err
}

// Measure returns the stored bytes, with indexes, per data type.
func (r *Reader) Measure(ctx context.Context) (out map[storage.DayType]int64, err error) {
	err = r.read(ctx, "", func(ctx context.Context, tx pgx.Tx) (err error) {
		out, err = measure(ctx, tx)
		return err
	})
	return out, err
}

var selectCall = "SELECT " + strings.Join(rows.CallColumns, ", ") + " FROM calls.call"

// ReadCall implements storage.Reader. Without the day of the call, it
// looks in the primary key of each stored day.
func (r *Reader) ReadCall(ctx context.Context, ref storage.CallRef, s access.Scope) (*storage.StoredCall, error) {
	out := &storage.StoredCall{State: storage.StateNotFound}
	err := r.read(ctx, "call", func(ctx context.Context, tx pgx.Tx) error {
		var row *storage.CallRow
		var err error
		if !ref.Day.IsZero() {
			row, err = findCall(ctx, tx, ref.UUID, []storage.Date{ref.Day})
		}
		if err == nil && row == nil { // the day is not known, or the call was stored under another
			var days []storage.Date
			if days, err = callDays(ctx, tx, ""); err == nil {
				row, err = findCall(ctx, tx, ref.UUID, days)
			}
		}
		if err != nil || row == nil || !s.Allows(row.Places()) {
			return err
		}
		out.State, out.Row = storage.StateFound, *row
		return readDetail(ctx, tx, out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// callDays returns the stored days of calls, newest first, that meet cond.
func callDays(ctx context.Context, tx pgx.Tx, cond string, args ...any) ([]storage.Date, error) {
	rows, err := tx.Query(ctx, "SELECT day FROM ops.storage_day WHERE type = 'call' AND state <> 'dropped' AND min_start IS NOT NULL"+cond+" ORDER BY day DESC", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (storage.Date, error) {
		var t time.Time
		err := r.Scan(&t)
		return storage.DateOf(t), err
	})
}

// findCall probes the primary key of each day once. The days are written
// as literals, so that the planner sees only their tables.
func findCall(ctx context.Context, tx pgx.Tx, id writeq.UUID, days []storage.Date) (*storage.CallRow, error) {
	if len(days) == 0 {
		return nil, nil
	}
	parts := make([]string, len(days))
	for i, d := range days {
		parts[i] = selectCall + " WHERE day = '" + d.String() + "' AND call_uuid = $1"
	}
	rows, err := tx.Query(ctx, strings.Join(parts, " UNION ALL "), pgx.QueryExecModeDescribeExec, pgUUID(id))
	if err != nil {
		return nil, err
	}
	row, err := pgx.CollectOneRow(rows, func(r pgx.CollectableRow) (*storage.CallRow, error) { return scanCall(r) })
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return row, err
}

// readDetail adds the detail, the late additions and the state of the day
// to a call.
func readDetail(ctx context.Context, tx pgx.Tx, out *storage.StoredCall) error {
	b := &pgx.Batch{}
	id, day := pgUUID(out.Row.UUID), pgDate(out.Row.Day)
	b.Queue("SELECT coalesce(bool_or(archived_at IS NOT NULL), false), coalesce(bool_or(origin = 'rehydrated' AND state <> 'dropped'), false)"+
		" FROM ops.storage_day WHERE day = $1 AND type IN ('call', 'detail')", day)
	b.Queue("SELECT dict_id, block FROM calls.call_detail WHERE day = $1 AND call_uuid = $2", day, id)
	b.Queue("SELECT dict_id, block FROM calls.call_addition WHERE call_uuid = $1 ORDER BY day, addition_uuid", id)
	res := tx.SendBatch(ctx, b)
	defer res.Close()
	if err := res.QueryRow().Scan(&out.Archived, &out.Rehydrated); err != nil {
		return err
	}
	var dict int32
	var data []byte
	unreadable := func(err error) error {
		u, ok := errors.AsType[*calldetail.Unreadable](err)
		if ok {
			out.Version = u.Version()
			return nil
		}
		return err
	}
	switch err := res.QueryRow().Scan(&dict, &data); {
	case errors.Is(err, pgx.ErrNoRows):
		out.State = storage.StateDetailExpired
	case err != nil:
		return err
	case data == nil:
		out.State = storage.StateDetailTooLarge
	default:
		if out.Detail, err = calldetail.DecodeDetail(calldetail.Block{Schema: calldetail.Schema, DictID: uint32(dict), Data: data}); err != nil {
			out.State, out.Detail = storage.StateDetailUnreadable, nil
			if err := unreadable(err); err != nil {
				return err
			}
		}
	}
	late, err := res.Query()
	if err != nil {
		return err
	}
	_, err = pgx.ForEachRow(late, []any{&dict, &data}, func() error {
		if data == nil {
			return nil // over the limit: nothing of it was stored
		}
		a, err := calldetail.DecodeLate(calldetail.Block{Schema: calldetail.Schema, DictID: uint32(dict), Data: data})
		if err != nil {
			return unreadable(err) // the call itself stays readable
		}
		out.Additions = append(out.Additions, a)
		return nil
	})
	if err != nil {
		return err
	}
	rows.SortAdditions(out.Additions)
	return res.Close()
}

// ListCalls implements storage.Reader. A call can be stored under another
// day than that of its start, so the days are chosen by the start times
// they hold.
func (r *Reader) ListCalls(ctx context.Context, q storage.CallRange) (*storage.CallPage, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	from := q.From
	if q.After != nil && q.After.Start.After(from) {
		from = q.After.Start
	}
	p := &storage.CallPage{}
	err := r.read(ctx, "list", func(ctx context.Context, tx pgx.Tx) error {
		days, err := callDays(ctx, tx, " AND min_start < $1 AND max_start >= $2", q.To, from)
		if err != nil || len(days) == 0 {
			return err
		}
		sql := selectCall + " WHERE day IN ('" + strings.Join(dayStrings(days), "', '") + "') AND start_at >= $1 AND start_at < $2"
		args := []any{pgx.QueryExecModeDescribeExec, from, q.To, q.Limit + 1}
		if q.After != nil {
			sql += " AND (start_at, call_uuid) > ($4, $5)"
			args = append(args, q.After.Start, pgUUID(q.After.UUID))
		}
		rows, err := tx.Query(ctx, sql+" ORDER BY start_at, call_uuid LIMIT $3", args...)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*storage.CallRow, error) { return scanCall(r) })
		if err != nil {
			return err
		}
		if len(list) > q.Limit {
			list = list[:q.Limit]
			last := list[q.Limit-1]
			p.Next = &storage.Cursor{Start: last.FirstAt, UUID: last.UUID}
		}
		p.Rows = make([]storage.CallRow, len(list))
		for i, c := range list {
			p.Rows[i] = *c
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// ReadAggregates implements storage.Reader.
func (r *Reader) ReadAggregates(ctx context.Context, q storage.AggregateRange) (*storage.AggregatePage, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	// Rows are stored under the day of their minute, or a later one when
	// that day was already closed.
	sql := "SELECT minute, node_id, source_addr, name, sum(count)::bigint FROM calls." + dayTables[q.Type][0] +
		" WHERE day >= $1 AND minute >= $2 AND minute < $3"
	args := []any{pgDate(storage.DateOf(q.From)), q.From, q.To, q.Limit + 1}
	if a := q.After; a != nil {
		sql += " AND (minute, node_id COLLATE \"C\", source_addr COLLATE \"C\", name COLLATE \"C\") > ($5, $6, $7, $8)"
		args = append(args, a.Minute, a.Node, a.SourceAddr, a.Name)
	}
	sql += " GROUP BY 1, 2, 3, 4 ORDER BY minute, node_id COLLATE \"C\", source_addr COLLATE \"C\", name COLLATE \"C\" LIMIT $4"
	p := &storage.AggregatePage{}
	err := r.read(ctx, "aggregates", func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		p.Values, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (v storage.AggregateValue, err error) {
			var n int64
			err = r.Scan(&v.Minute, &v.Node, &v.SourceAddr, &v.Name, &n)
			v.Count = uint64(n)
			return v, err
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(p.Values) > q.Limit {
		p.Values = p.Values[:q.Limit]
		p.Next = &p.Values[q.Limit-1]
	}
	return p, nil
}
