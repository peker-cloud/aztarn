// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Writer stores batches on one connection, which also holds the lock of
// the single writer: a session that lost the lock cannot write (R-06). A
// lost connection is opened again by the next call.
type Writer struct {
	o Options

	mu   sync.Mutex
	conn *pgx.Conn

	// fault is called in tests before each row and before the commit
	// (row -1); an error fails the batch there.
	fault func(row int) error
}

var _ storage.Writer = (*Writer)(nil)

// OpenWriter connects with the writer role and takes the writer lock;
// AZ-1204 when another collector holds it.
func OpenWriter(ctx context.Context, o Options) (*Writer, error) {
	w := &Writer{o: o.withDefaults()}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w, w.ensure(ctx)
}

// Close ends the connection and releases the lock.
func (w *Writer) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.conn != nil {
		closeConn(w.conn)
		w.conn = nil
	}
}

// ensure returns with a connection that held the lock when it was opened.
func (w *Writer) ensure(ctx context.Context) error {
	if w.conn != nil && !w.conn.IsClosed() {
		return nil
	}
	w.conn = nil
	conn, err := w.o.connect(ctx, RoleWriter)
	if err != nil {
		return err
	}
	// The server ends the session of a host that disappeared after about a
	// minute, so its lock does not stay.
	var locked bool
	_, err = conn.Exec(ctx, "SET tcp_keepalives_idle = 30; SET tcp_keepalives_interval = 10; SET tcp_keepalives_count = 3")
	if err == nil {
		err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1, $2)", lockClass, lockWriter).Scan(&locked)
	}
	if err != nil || !locked {
		closeConn(conn)
		if err != nil {
			return classify(err)
		}
		return errcode.Wrap(errcode.StorageOtherWriter, storage.ErrUnavailable)
	}
	w.conn = conn
	return nil
}

// version returns the stored schema version.
func (w *Writer) version(ctx context.Context) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	v, err := storedVersion(ctx, w.conn)
	return v, classify(err)
}

func (w *Writer) checkRights(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return checkRole(ctx, w.conn, RoleWriter)
}

// Ready implements storage.Writer. While a batch is being written the
// queue knows whether writes succeed, so Ready does not wait for it.
func (w *Writer) Ready(ctx context.Context) error {
	if !w.mu.TryLock() {
		return nil
	}
	defer w.mu.Unlock()
	if err := w.ensure(ctx); err != nil {
		return err
	}
	return classify(w.conn.Ping(ctx))
}

// Write implements storage.Writer: one transaction with one COPY per
// table. After a unique violation, which means that some records are
// already stored, the batch is written again with inserts that skip them.
func (w *Writer) Write(ctx context.Context, batch []writeq.Record) error {
	if len(batch) == 0 {
		return nil
	}
	if w.o.Paused() {
		return storage.ErrPaused
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.ensure(ctx); err != nil {
		return err
	}
	err := w.store(ctx, batch, copyRows)
	if sqlState(err) == codeUniqueViolation {
		w.o.Metrics.Counter("collector_storage_retries_total", "duplicate").Inc()
		err = w.store(ctx, batch, insertRows)
	}
	return classify(err)
}

// tableRows are the new rows of one table.
type tableRows struct {
	table   string
	typ     storage.DayType
	columns []string
	rows    [][]any
}

// plan is a batch as rows, with what to count once it is committed.
type plan struct {
	tables     []*tableRows
	starts     map[storage.Date][2]time.Time // smallest and largest start per day
	redirected int
	tooLarge   int
}

func (p *plan) add(table string, typ storage.DayType, columns []string, row []any) {
	i := slices.IndexFunc(p.tables, func(t *tableRows) bool { return t.table == table })
	if i < 0 {
		i = len(p.tables)
		p.tables = append(p.tables, &tableRows{table: table, typ: typ, columns: columns})
	}
	p.tables[i].rows = append(p.tables[i].rows, row)
}

func (p *plan) start(d storage.Date, t time.Time) {
	r, ok := p.starts[d]
	if !ok {
		r = [2]time.Time{t, t}
	}
	if t.Before(r[0]) {
		r[0] = t
	}
	if t.After(r[1]) {
		r[1] = t
	}
	p.starts[d] = r
}

type typeDay struct {
	typ storage.DayType
	day storage.Date
}

// recordDays returns the days a record names.
func recordDays(r writeq.Record) []storage.Date {
	switch r := r.(type) {
	case *writeq.CallRecord:
		return []storage.Date{r.Day}
	case *writeq.LateAddition:
		return []storage.Date{r.Day}
	case *writeq.NonInviteTx:
		return []storage.Date{r.Day}
	case *writeq.AggregateRows:
		var out []storage.Date
		for i := range r.Rows {
			if d := storage.DateOf(r.Rows[i].Minute); !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
		return out
	}
	return nil
}

// openDays returns which of the days can be written. The rows stay locked
// until the commit, so maintenance cannot close a day under the batch.
func openDays(ctx context.Context, tx pgx.Tx, days []storage.Date) (map[typeDay]bool, error) {
	list := make([]string, len(days))
	for i, d := range days {
		list[i] = d.String()
	}
	rows, err := tx.Query(ctx, "SELECT type, day, state = 'prepared' AND origin = 'live' FROM ops.storage_day WHERE day = ANY($1::text[]::date[]) ORDER BY day, type FOR SHARE", list)
	if err != nil {
		return nil, err
	}
	out := map[typeDay]bool{}
	var typ string
	var day time.Time
	var open bool
	_, err = pgx.ForEachRow(rows, []any{&typ, &day, &open}, func() error {
		out[typeDay{storage.DayType(typ), storage.DateOf(day)}] = open
		return nil
	})
	return out, err
}

// plan turns a batch into rows. A record whose day is closed, or was never
// prepared, goes to the current day (R-02).
func (w *Writer) plan(batch []writeq.Record, today storage.Date, open map[typeDay]bool) (*plan, error) {
	p := &plan{starts: map[storage.Date][2]time.Time{}}
	var missing error
	dayFor := func(d storage.Date, types ...storage.DayType) storage.Date {
		isOpen := func(d storage.Date) bool {
			return !slices.ContainsFunc(types, func(t storage.DayType) bool { return !open[typeDay{t, d}] })
		}
		if isOpen(d) {
			return d
		}
		if !isOpen(today) {
			missing = fmt.Errorf("%w: %s is not prepared", storage.ErrUnavailable, today)
		}
		p.redirected++
		return today
	}
	large := func(b []byte) {
		if len(b) > calldetail.MaxBlock {
			p.tooLarge++
		}
	}
	for _, r := range batch {
		switch r := r.(type) {
		case *writeq.CallRecord:
			d := dayFor(r.Day, storage.TypeCall, storage.TypeDetail)
			p.start(d, r.FirstAt)
			p.add("call", storage.TypeCall, callColumns, callValues(r, d))
			p.add("call_detail", storage.TypeDetail, detailColumns, detailValues(r, d))
			large(r.Detail)
		case *writeq.LateAddition:
			p.add("call_addition", storage.TypeDetail, additionColumns, additionValues(r, dayFor(r.Day, storage.TypeDetail)))
			large(r.Detail)
		case *writeq.AggregateRows:
			for i := range r.Rows {
				a := &r.Rows[i]
				table, typ := "minute_aggregate", storage.TypeMinute
				if a.Kind == writeq.KindMethod {
					table, typ = "non_invite_aggregate", storage.TypeNonInvite
				}
				p.add(table, typ, aggregateColumns, aggregateValues(a, dayFor(storage.DateOf(a.Minute), typ)))
			}
		case *writeq.NonInviteTx:
			p.add("non_invite_tx", storage.TypeNonInviteTx, txColumns, txValues(r, dayFor(r.Day, storage.TypeNonInviteTx)))
			large(r.Detail)
		default:
			return nil, fmt.Errorf("storage: unknown record %T", r)
		}
	}
	return p, missing
}

type storeFunc func(ctx context.Context, tx pgx.Tx, t *tableRows, fault func() error) (int64, error)

// store writes the batch in one transaction.
func (w *Writer) store(ctx context.Context, batch []writeq.Record, put storeFunc) error {
	begin := "begin; set local synchronous_commit = on"
	if w.o.AsyncCommit() {
		begin = "begin; set local synchronous_commit = off"
	}
	tx, err := w.conn.BeginTx(ctx, pgx.TxOptions{BeginQuery: begin})
	if err != nil {
		return err
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = tx.Rollback(rctx) // nothing to do after a commit
	}()

	today := storage.DateOf(w.o.Clock.Now())
	days := []storage.Date{today}
	for _, r := range batch {
		for _, d := range recordDays(r) {
			if !slices.Contains(days, d) {
				days = append(days, d)
			}
		}
	}
	open, err := openDays(ctx, tx, days)
	if err != nil {
		return err
	}
	p, err := w.plan(batch, today, open)
	if err != nil {
		return err
	}
	row := 0
	fault := func() error {
		if w.fault == nil {
			return nil
		}
		row++
		return w.fault(row - 1)
	}
	stored := map[storage.DayType]int64{}
	for _, t := range p.tables {
		n, err := put(ctx, tx, t, fault)
		if err != nil {
			return err
		}
		stored[t.typ] += n
	}
	for d, r := range p.starts {
		if _, err := tx.Exec(ctx, "UPDATE ops.storage_day SET min_start = least(min_start, $2), max_start = greatest(max_start, $3)"+
			" WHERE type = 'call' AND day = $1 AND (min_start IS NULL OR min_start > $2 OR max_start < $3)", pgDate(d), r[0], r[1]); err != nil {
			return err
		}
	}
	if w.fault != nil {
		if err := w.fault(-1); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	for t, n := range stored {
		w.o.Metrics.Counter("collector_storage_rows_total", string(t)).Add(uint64(n))
	}
	if p.redirected > 0 {
		w.o.Metrics.Counter("collector_storage_redirected_total", storage.RedirectClosed).Add(uint64(p.redirected))
	}
	if p.tooLarge > 0 {
		w.o.Metrics.Counter("collector_drops_total", metrics.ReasonDetailTooLarge).Add(uint64(p.tooLarge))
	}
	return nil
}

func copyRows(ctx context.Context, tx pgx.Tx, t *tableRows, fault func() error) (int64, error) {
	return tx.CopyFrom(ctx, pgx.Identifier{"calls", t.table}, t.columns, pgx.CopyFromSlice(len(t.rows), func(i int) ([]any, error) {
		return t.rows[i], fault()
	}))
}

// insertRows names no conflict target: that would need the right to read.
func insertRows(ctx context.Context, tx pgx.Tx, t *tableRows, fault func() error) (int64, error) {
	args := make([]string, len(t.columns))
	for i := range args {
		args[i] = fmt.Sprintf("$%d", i+1)
	}
	sql := fmt.Sprintf("INSERT INTO calls.%s (%s) VALUES (%s) ON CONFLICT DO NOTHING", t.table, strings.Join(t.columns, ", "), strings.Join(args, ", "))
	b := &pgx.Batch{}
	for _, r := range t.rows {
		if err := fault(); err != nil {
			return 0, err
		}
		b.Queue(sql, r...)
	}
	res := tx.SendBatch(ctx, b)
	var n int64
	for range t.rows {
		tag, err := res.Exec()
		if err != nil {
			return 0, errors.Join(err, res.Close())
		}
		n += tag.RowsAffected()
	}
	return n, res.Close()
}
