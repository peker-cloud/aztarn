// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/sqlgen"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// overDays runs fn on the file of each day. ErrDayDropped: one of them is
// gone.
func (r *Reader) overDays(ctx context.Context, days []storage.Day, fn func(db *sql.DB, d storage.Date) error) error {
	if r.chosen != nil {
		r.chosen()
	}
	for _, d := range days {
		read := false
		if err := r.in(ctx, storage.TypeDay{Type: d.Type, Day: d.Day}, func(db *sql.DB) error {
			read = true
			return fn(db, d.Day)
		}); err != nil {
			return err
		}
		if !read {
			if err := r.withoutFile(ctx, &d); err != nil {
				return err
			}
		}
	}
	return nil
}

// withoutFile tells why a listed day has no file: ErrDayDropped when it was
// dropped, and nil when nothing is stored in it. Its first batch is noted
// with its start times a moment before the file exists. The file of a day
// that is dropped goes after the day was closed.
func (r *Reader) withoutFile(ctx context.Context, d *storage.Day) error {
	now, err := collect(ctx, r.files.ops.read, scanDay, "SELECT "+dayColumns+" FROM storage_day WHERE type = ? AND day = ?", string(d.Type), d.Day.String())
	if err != nil {
		return err
	}
	if len(now) != 1 || now[0].State != storage.DayPrepared && (now[0].State == storage.DayDropped || now[0].Rows == nil || *now[0].Rows > 0) {
		return fmt.Errorf("%w: %s", storage.ErrDayDropped, d.Day)
	}
	return nil
}

var (
	sumTables        = map[storage.DayType]string{storage.TypeMinute: "minute_aggregate", storage.TypeNonInvite: "non_invite_aggregate"}
	dimensionColumns = map[storage.Dimension]string{storage.ByNode: "node_id", storage.BySource: "source_addr", storage.ByName: "name"}
)

// params numbers the parameters of a statement.
type params []any

func (p *params) add(v any) string {
	*p = append(*p, v)
	return "?" + strconv.Itoa(len(*p))
}

func (p *params) list(values []string) string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = p.add(v)
	}
	return "(" + strings.Join(out, ", ") + ")"
}

// sumRows is the condition of the counts of [from, to).
func sumRows(q *storage.SumStep, from, to time.Time, p *params) string {
	out := " WHERE minute >= " + p.add(micros(from)) + " AND minute < " + p.add(micros(to))
	for _, f := range [...]struct {
		column string
		values []string
	}{{"node_id", q.Nodes}, {"source_addr", q.Sources}, {"name", q.Names}} {
		if len(f.values) > 0 {
			out += " AND " + f.column + " IN " + p.list(f.values)
		}
	}
	scope := sqlgen.CompileCounts(sqlgen.SQLite, q.Scope, len(*p)+1)
	if q.Type == storage.TypeNonInvite {
		scope = sqlgen.Compile(sqlgen.SQLite, &query.Query{Place: query.Transactions}, q.Scope, len(*p)+1)
	}
	*p = append(*p, scope.Args...)
	return out + " AND " + scope.SQL
}

// run is a part of the time steps that have the same length.
type run struct {
	first, last int // steps
	length      time.Duration
}

func runs(bounds []time.Time) (out []run) {
	for i := range len(bounds) - 1 {
		length := bounds[i+1].Sub(bounds[i])
		if n := len(out); n > 0 && out[n-1].length == length {
			out[n-1].last = i
			continue
		}
		out = append(out, run{i, i, length})
	}
	return out
}

// SumAggregates implements storage.Summer. The counts of a minute can be in
// several files.
func (r *Reader) SumAggregates(ctx context.Context, q storage.SumStep) ([]storage.Sum, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	total := map[[2]int]uint64{}
	err := r.readWithin(ctx, "sum", q.Timeout, func(ctx context.Context) error {
		days, err := r.daysBetween(ctx, q.Type, q.Bounds[0], q.Bounds[len(q.Bounds)-1])
		if err != nil {
			return err
		}
		return r.overDays(ctx, days, func(db *sql.DB, _ storage.Date) error {
			for _, part := range runs(q.Bounds) {
				stmt, args := sumStatement(&q, part)
				if _, err := collect(ctx, db, func(row scanner) (none struct{}, err error) {
					var step, group int
					var n int64
					err = row.Scan(&step, &group, &n)
					total[[2]int{part.first + step, group}] += uint64(n)
					return none, err
				}, stmt, args...); err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	out := make([]storage.Sum, 0, len(total))
	for k, n := range total {
		out = append(out, storage.Sum{Step: k[0], Group: k[1], Count: n})
	}
	slices.SortFunc(out, func(a, b storage.Sum) int { return cmp.Or(a.Step-b.Step, a.Group-b.Group) })
	return out, nil
}

func sumStatement(q *storage.SumStep, part run) (string, []any) {
	var p params
	from := q.Bounds[part.first]
	step := "(minute - " + p.add(micros(from)) + ") / " + p.add(part.length.Microseconds())
	with, group, join := "", "0", ""
	switch {
	case len(q.By) == 0:
	case len(q.Groups) == 0:
		group = strconv.Itoa(storage.OtherGroups)
	default:
		var names, on, keys []string
		for i, d := range q.By {
			name := "k" + strconv.Itoa(i)
			names, on = append(names, name), append(on, "g."+name+" = "+dimensionColumns[d])
		}
		for i, g := range q.Groups {
			values := []string{strconv.Itoa(i)}
			for _, k := range g {
				values = append(values, p.add(k))
			}
			keys = append(keys, "("+strings.Join(values, ", ")+")")
		}
		with = "WITH g(n, " + strings.Join(names, ", ") + ") AS (VALUES " + strings.Join(keys, ", ") + ") "
		group, join = "coalesce(g.n, "+strconv.Itoa(storage.OtherGroups)+")", " LEFT JOIN g ON "+strings.Join(on, " AND ")
	}
	where := sumRows(q, from, q.Bounds[part.last+1], &p)
	return with + "SELECT " + step + ", " + group + ", sum(count) FROM " + sumTables[q.Type] + join + where + " GROUP BY 1, 2", p
}

// LargestGroups implements storage.Summer.
func (r *Reader) LargestGroups(ctx context.Context, q storage.SumStep, limit int) ([][]string, error) {
	if err := q.Validate(); err != nil || len(q.By) == 0 || limit < 1 {
		return nil, storage.ErrInvalid
	}
	type key [storage.MaxDimensions]string
	total := map[key]uint64{}
	from, to := q.Bounds[0], q.Bounds[len(q.Bounds)-1]
	columns := make([]string, len(q.By))
	for i, d := range q.By {
		columns[i] = dimensionColumns[d]
	}
	by := strings.Join(columns, ", ")
	err := r.readWithin(ctx, "sum", q.Timeout, func(ctx context.Context) error {
		days, err := r.daysBetween(ctx, q.Type, from, to)
		if err != nil {
			return err
		}
		return r.overDays(ctx, days, func(db *sql.DB, _ storage.Date) error {
			var p params
			where := sumRows(&q, from, to, &p)
			_, err := collect(ctx, db, func(row scanner) (none struct{}, err error) {
				var k key
				var n int64
				into := []any{&n}
				for i := range q.By {
					into = append(into, &k[i])
				}
				err = row.Scan(into...)
				total[k] += uint64(n)
				return none, err
			}, "SELECT sum(count), "+by+" FROM "+sumTables[q.Type]+where+" GROUP BY "+by, p...)
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	keys := slices.SortedFunc(maps.Keys(total), func(a, b key) int {
		return cmp.Or(cmp.Compare(total[b], total[a]), slices.Compare(a[:], b[:]))
	})
	var out [][]string
	for _, k := range keys[:min(len(keys), limit)] {
		out = append(out, slices.Clone(k[:len(q.By)]))
	}
	return out, nil
}

var selectTx = "SELECT " + strings.Join(rows.TxColumns[1:len(rows.TxColumns)-2], ", ")

// scanTx reads the columns of a transaction without its block, and then
// more.
func scanTx(row scanner, day storage.Date, more ...any) (*storage.TransactionRow, error) {
	r := &storage.TransactionRow{Day: day}
	var (
		id               []byte
		start            int64
		end              *int64
		src, dst         string
		srcPort, dstPort uint16
	)
	if err := row.Scan(append([]any{
		&id, &start, &end, &r.Node, &r.Method, &r.FinalStatus, &src, &srcPort, &dst, &dstPort, &r.FromURI, &r.ToURI, &r.Messages,
	}, more...)...); err != nil {
		return nil, err
	}
	copy(r.UUID[:], id)
	r.StartAt, r.EndAt = fromMicros(start), optTime(end)
	from, err := addrPort(&src, &srcPort)
	if err != nil {
		return nil, err
	}
	to, err := addrPort(&dst, &dstPort)
	if err != nil {
		return nil, err
	}
	r.Src, r.Dst = *from, *to
	return r, nil
}

// transactionDays returns every stored day, newest first: which times the
// transactions of a day have is not known.
func (r *Reader) transactionDays(ctx context.Context) ([]storage.Day, error) {
	return collect(ctx, r.files.ops.read, scanDay, "SELECT "+dayColumns+" FROM storage_day WHERE type = ? AND state <> 'dropped' ORDER BY day DESC", string(storage.TypeNonInviteTx))
}

func newestTransaction(a, b storage.TransactionRow) int {
	return cmp.Or(b.StartAt.Compare(a.StartAt), slices.Compare(b.UUID[:], a.UUID[:]))
}

// Transactions implements storage.TransactionReader.
func (r *Reader) Transactions(ctx context.Context, q storage.SearchStep) (*storage.TransactionResult, error) {
	if err := q.ValidateTransactions(); err != nil {
		return nil, err
	}
	p := params{micros(q.From), micros(q.To), q.Limit + 1}
	stmt := selectTx + " FROM non_invite_tx INDEXED BY non_invite_tx_start WHERE start_at >= ?1 AND start_at < ?2"
	if q.Before != nil {
		stmt += " AND (start_at, tx_uuid) < (" + p.add(micros(q.Before.Start)) + ", " + p.add(q.Before.UUID[:]) + ")"
	}
	f := sqlgen.Compile(sqlgen.SQLite, q.Query, q.Scope, len(p)+1)
	stmt += " AND " + f.SQL + " ORDER BY start_at DESC, tx_uuid DESC LIMIT ?3"
	p = append(p, f.Args...)
	out := &storage.TransactionResult{}
	err := r.readWithin(ctx, "transactions", q.Timeout, func(ctx context.Context) error {
		days, err := r.transactionDays(ctx)
		if err != nil {
			return err
		}
		return r.overDays(ctx, days, func(db *sql.DB, d storage.Date) error {
			more, err := collect(ctx, db, func(row scanner) (storage.TransactionRow, error) {
				t, err := scanTx(row, d)
				if err != nil {
					return storage.TransactionRow{}, err
				}
				return *t, nil
			}, stmt, p...)
			out.Rows = append(out.Rows, more...)
			slices.SortFunc(out.Rows, newestTransaction)
			out.Rows = out.Rows[:min(len(out.Rows), q.Limit+1)]
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	if out.More = len(out.Rows) > q.Limit; out.More {
		out.Rows = out.Rows[:q.Limit]
	}
	return out, nil
}

// ReadTransaction implements storage.TransactionReader.
func (r *Reader) ReadTransaction(ctx context.Context, id writeq.UUID, s access.Scope) (*storage.StoredTransaction, error) {
	out := &storage.StoredTransaction{State: storage.StateNotFound}
	err := r.readWithin(ctx, "transactions", 0, func(ctx context.Context) error {
		days, err := r.transactionDays(ctx)
		if err != nil {
			return err
		}
		for _, d := range days {
			found := false
			if err := r.in(ctx, storage.TypeDay{Type: d.Type, Day: d.Day}, func(db *sql.DB) error {
				var b block
				var absent bool
				list, err := collect(ctx, db, func(row scanner) (*storage.TransactionRow, error) {
					return scanTx(row, d.Day, &b.dict, &absent, &b.data)
				}, selectTx+", "+blockColumns+" FROM non_invite_tx WHERE tx_uuid = ?", id[:])
				if found = len(list) > 0; err != nil || !found || !s.AllowsNode(list[0].Node) {
					return err
				}
				if !absent && b.data == nil {
					b.data = []byte{}
				}
				return out.Decode(list[0], uint32(b.dict), b.data)
			}); err != nil {
				return err
			}
			if found {
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
