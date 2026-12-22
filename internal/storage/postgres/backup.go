// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// partBytes is the size of the parts of a table in a backup: the size of a
// part must be known before it is written.
const partBytes = 8 << 20

// maintainWait is how long a backup or a restore waits for the maintenance
// in progress.
const maintainWait = time.Minute

// sessionLock takes an advisory lock of the session; false when another
// session keeps it for longer than wait. It ends with the connection.
func (m *Maintenance) sessionLock(ctx context.Context, key int, wait time.Duration) (bool, error) {
	for end := m.o.Clock.Now().Add(wait); ; {
		var ok bool
		err := m.conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1, $2)", lockClass, key).Scan(&ok)
		if err != nil || ok || !m.o.Clock.Now().Before(end) {
			return ok, classify(err)
		}
		t := m.o.Clock.NewTimer(500 * time.Millisecond)
		select {
		case <-t.C():
		case <-ctx.Done():
			t.Stop()
			return false, ctx.Err()
		}
	}
}

// Snapshot is the storage at one moment, in one read-only transaction.
type Snapshot struct {
	m      *Maintenance
	tx     pgx.Tx
	calls  bool
	schema int
	days   []storage.Day
	part   int // partBytes; tests make it small
}

var _ storage.Snapshot = (*Snapshot)(nil)

// OpenSnapshot opens a snapshot with the maintenance role. It holds the lock
// of a maintenance run, so that no day is dropped meanwhile; writers do not
// wait.
func OpenSnapshot(ctx context.Context, o Options, calls bool) (*Snapshot, error) {
	m, err := OpenMaintenance(ctx, o)
	if err != nil {
		return nil, err
	}
	s := &Snapshot{m: m, calls: calls, part: partBytes}
	if err := s.begin(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Snapshot) begin(ctx context.Context) error {
	ok, err := s.m.sessionLock(ctx, lockMaintain, maintainWait)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: storage maintenance is running", storage.ErrUnavailable)
	}
	if s.tx, err = s.m.conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}); err != nil {
		return classify(err)
	}
	if _, err := s.tx.Exec(ctx, copySettings); err != nil {
		return classify(err)
	}
	if s.schema, err = storedVersion(ctx, s.tx); err != nil {
		return classify(err)
	}
	switch known := len(s.m.migrations); {
	case s.schema > known:
		return errcode.New(errcode.StorageSchemaNewer, s.schema, known)
	case s.schema == 0:
		return fmt.Errorf("%w: the database holds no Aztarn schema", storage.ErrUnavailable)
	}
	s.days, err = listDays(ctx, s.tx)
	return err
}

// copySettings make the text of COPY independent of the settings of the
// server and the role.
const copySettings = "SET LOCAL datestyle = 'ISO'; SET LOCAL intervalstyle = 'postgres'; SET LOCAL extra_float_digits = 1;" +
	" SET LOCAL statement_timeout = 0; SET LOCAL idle_in_transaction_session_timeout = 0; SET LOCAL lock_timeout = 0"

// Schema implements storage.Snapshot.
func (s *Snapshot) Schema() int { return s.schema }

// Close implements storage.Snapshot.
func (s *Snapshot) Close() error {
	s.m.Close()
	return nil
}

// Write implements storage.Snapshot. The table of the schema version is the
// last one: a restore that stops before it leaves a database that no
// collector uses.
func (s *Snapshot) Write(ctx context.Context, put func(storage.Part, io.Reader) error) error {
	if s.calls {
		for i := range s.days {
			d := &s.days[i]
			if d.State == storage.DayDropped {
				continue
			}
			for _, table := range dayTables[d.Type] {
				if err := s.table(ctx, partition(table, d.Day), "calls/"+table+"/"+d.Day.String()+".copy", put); err != nil {
					return err
				}
			}
		}
	}
	rows, err := s.tx.Query(ctx, "SELECT c.relname::text FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace"+
		" WHERE n.nspname = 'ops' AND c.relkind = 'r' ORDER BY c.relname = 'schema_version', 1")
	if err != nil {
		return classify(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return classify(err)
	}
	for _, t := range tables {
		if err := s.table(ctx, "ops."+pgx.Identifier{t}.Sanitize(), "ops/"+t+".copy", put); err != nil {
			return err
		}
	}
	return nil
}

// columnsOf returns the columns of a table in their order; none when it does
// not exist.
func columnsOf(ctx context.Context, q querier, table string) ([]string, error) {
	rows, err := q.Query(ctx, "SELECT attname::text FROM pg_attribute WHERE attrelid = to_regclass($1) AND attnum > 0 AND NOT attisdropped ORDER BY attnum", table)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func columnList(columns []string) string {
	out := make([]string, len(columns))
	for i, c := range columns {
		out[i] = pgx.Identifier{c}.Sanitize()
	}
	return strings.Join(out, ", ")
}

func (s *Snapshot) table(ctx context.Context, table, name string, put func(storage.Part, io.Reader) error) error {
	columns, err := columnsOf(ctx, s.tx, table)
	if err != nil {
		return classify(err)
	}
	if len(columns) == 0 {
		return nil // a drop was interrupted after this table
	}
	w := &partWriter{name: name, limit: s.part, columns: columns, put: put}
	if _, err := s.tx.Conn().PgConn().CopyTo(ctx, w, "COPY "+table+" ("+columnList(columns)+") TO STDOUT"); err != nil {
		if w.err != nil {
			return w.err
		}
		return classify(fmt.Errorf("%s: %w", name, err))
	}
	if w.n == 0 || w.buf.Len() > 0 {
		return w.flush()
	}
	return nil
}

// partWriter cuts the text of COPY into parts: name, name.2, name.3 and so
// on. Every row is one line.
type partWriter struct {
	name    string
	limit   int
	columns []string
	put     func(storage.Part, io.Reader) error
	buf     bytes.Buffer
	n       int
	err     error
}

func (w *partWriter) Write(b []byte) (int, error) {
	if w.buf.Len() > 0 && w.buf.Len()+len(b) > w.limit {
		if w.err = w.flush(); w.err != nil {
			return 0, w.err
		}
	}
	return w.buf.Write(b)
}

func (w *partWriter) flush() error {
	w.n++
	b := w.buf.Bytes()
	p := storage.Part{Name: w.name, Size: int64(len(b)), Rows: int64(bytes.Count(b, []byte("\n"))), Columns: w.columns}
	if w.n > 1 {
		p.Name = fmt.Sprintf("%s.%d", w.name, w.n)
	}
	err := w.put(p, bytes.NewReader(b))
	w.buf.Reset()
	return err
}

// Restorer replaces the storage with the maintenance role.
type Restorer struct{ m *Maintenance }

var _ storage.Restorer = (*Restorer)(nil)

// OpenRestorer connects and takes the locks of the collector and of
// maintenance (AZ-1204).
func OpenRestorer(ctx context.Context, o Options) (*Restorer, error) {
	m, err := OpenMaintenance(ctx, o)
	if err != nil {
		return nil, startError(err)
	}
	ok, err := m.sessionLock(ctx, lockWriter, 0)
	if ok && err == nil {
		ok, err = m.sessionLock(ctx, lockMaintain, 0)
	}
	if err == nil && !ok {
		err = errcode.Wrap(errcode.StorageOtherWriter, storage.ErrUnavailable)
	}
	if err != nil {
		m.Close()
		return nil, startError(err)
	}
	return &Restorer{m: m}, nil
}

// Close implements storage.Restorer.
func (r *Restorer) Close() error {
	r.m.Close()
	return nil
}

// Empty implements storage.Restorer.
func (r *Restorer) Empty(ctx context.Context) (bool, error) {
	var n int
	err := r.m.conn.QueryRow(ctx, "SELECT count(*) FROM pg_namespace WHERE nspname IN ('calls', 'ops')").Scan(&n)
	return n == 0, classify(err)
}

// Load implements storage.Restorer. Each table of a day is one transaction
// and the operational tables are the last one: a single transaction would
// need more locks than a server allows by default.
func (r *Restorer) Load(ctx context.Context, l storage.Load) error {
	if l.Schema < 1 || l.Schema > len(r.m.migrations) {
		return errcode.New(errcode.StorageBackupNewer, l.Schema, len(r.m.migrations))
	}
	if err := r.clear(ctx); err != nil {
		return classify(err)
	}
	err := pgx.BeginFunc(ctx, r.m.conn, func(tx pgx.Tx) error {
		for _, m := range r.m.migrations[:l.Schema] {
			if _, err := tx.Exec(ctx, m.sql); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return classify(fmt.Errorf("schema version %d: %w", l.Schema, err))
	}
	if err := r.load(ctx, l); err != nil {
		return classify(err)
	}
	_, err = r.m.Migrate(ctx)
	return err
}

// clear removes both schemas. The one with the version goes first, and the
// days in steps: every table needs its own locks.
func (r *Restorer) clear(ctx context.Context) error {
	if _, err := r.m.conn.Exec(ctx, "DROP SCHEMA IF EXISTS ops CASCADE"); err != nil {
		return err
	}
	for {
		rows, err := r.m.conn.Query(ctx, "SELECT 'calls.' || quote_ident(c.relname) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'calls' AND c.relkind = 'r' LIMIT 50")
		if err != nil {
			return err
		}
		tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if len(tables) == 0 {
			break
		}
		if _, err := r.m.conn.Exec(ctx, "DROP TABLE "+strings.Join(tables, ", ")); err != nil {
			return err
		}
	}
	_, err := r.m.conn.Exec(ctx, "DROP SCHEMA IF EXISTS calls CASCADE")
	return err
}

func (r *Restorer) load(ctx context.Context, l storage.Load) error {
	p, body, err := l.Next()
	for err == nil && strings.HasPrefix(p.Name, "calls/") {
		table, day, perr := parsePart(p.Name)
		if perr != nil {
			return perr
		}
		err = pgx.BeginFunc(ctx, r.m.conn, func(tx pgx.Tx) error {
			if err := createPartition(ctx, tx, table, day); err != nil {
				return err
			}
			// FREEZE: the table is new in this transaction. Its days need no
			// vacuum later.
			p, body, err = copyIn(ctx, tx, partition(table, day), " (FREEZE)", p, body, l.Next)
			return err
		})
		if err == nil && p == nil {
			err = io.EOF
		}
	}
	if err != nil {
		return incomplete(err)
	}
	return pgx.BeginFunc(ctx, r.m.conn, func(tx pgx.Tx) error {
		for p != nil {
			name, ok := strings.CutPrefix(p.Name, "ops/")
			name, whole := strings.CutSuffix(name, ".copy")
			if !ok || !whole {
				return fmt.Errorf("unexpected part %s", p.Name)
			}
			table := "ops." + pgx.Identifier{name}.Sanitize()
			if p, body, err = copyIn(ctx, tx, table, "", p, body, l.Next); err != nil {
				return err
			}
			if err := advance(ctx, tx, table); err != nil {
				return err
			}
		}
		if v, err := storedVersion(ctx, tx); err != nil || v != l.Schema {
			return errors.Join(err, fmt.Errorf("the backup has schema version %d and its tables %d", l.Schema, v))
		}
		if !l.Calls {
			if err := forgetDays(ctx, tx, r.m.o.Clock.Now()); err != nil {
				return err
			}
		}
		return grant(ctx, tx, r.m.o.WriterRole, r.m.o.ReaderRole)
	})
}

func incomplete(err error) error {
	if errors.Is(err, io.EOF) {
		return errors.New("the operational tables are missing")
	}
	return err
}

// parsePart reads calls/TABLE/DAY.copy.
func parsePart(name string) (table string, day storage.Date, err error) {
	table, file, _ := strings.Cut(strings.TrimPrefix(name, "calls/"), "/")
	d, ok := strings.CutSuffix(file, ".copy")
	known := false
	for _, tables := range dayTables {
		known = known || slices.Contains(tables, table)
	}
	if ok && known {
		if day, err = storage.ParseDate(d); err == nil {
			return table, day, nil
		}
	}
	return "", 0, fmt.Errorf("unexpected part %s", name)
}

// copyIn loads a table from its parts and returns the first part of the next
// one; nil after the last.
func copyIn(ctx context.Context, tx pgx.Tx, table, options string, p *storage.Part, body io.Reader, next storage.NextPart) (*storage.Part, io.Reader, error) {
	have, err := columnsOf(ctx, tx, table)
	if err != nil {
		return nil, nil, err
	}
	for _, c := range p.Columns {
		if !slices.Contains(have, c) {
			return nil, nil, fmt.Errorf("%s: unknown table or column %q", p.Name, c)
		}
	}
	if len(p.Columns) == 0 {
		return nil, nil, fmt.Errorf("%s: no columns", p.Name)
	}
	if _, err := tx.Exec(ctx, copySettings); err != nil {
		return nil, nil, err
	}
	r := &partReader{base: p.Name, body: body, next: next, n: 1}
	if _, err := tx.Conn().PgConn().CopyFrom(ctx, r, "COPY "+table+" ("+columnList(p.Columns)+") FROM STDIN"+options); err != nil {
		if r.err != nil {
			return nil, nil, r.err
		}
		return nil, nil, fmt.Errorf("%s: %w", p.Name, err)
	}
	return r.other, r.body, nil
}

// partReader joins the parts of one table.
type partReader struct {
	base  string
	body  io.Reader
	next  storage.NextPart
	n     int
	done  bool
	other *storage.Part // the first part of another table
	err   error
}

func (r *partReader) Read(b []byte) (int, error) {
	for !r.done {
		n, err := r.body.Read(b)
		if n > 0 || err == nil {
			return n, nil
		}
		if !errors.Is(err, io.EOF) {
			r.err = err
			return 0, err
		}
		p, body, err := r.next()
		r.body = body
		switch {
		case errors.Is(err, io.EOF):
			r.done = true
		case err != nil:
			r.err = err
			return 0, err
		case p.Name != fmt.Sprintf("%s.%d", r.base, r.n+1):
			r.done, r.other = true, p
		default:
			r.n++
		}
	}
	return 0, io.EOF
}

// advance moves the counter of an identity column behind the loaded rows.
func advance(ctx context.Context, tx pgx.Tx, table string) error {
	rows, err := tx.Query(ctx, "SELECT attname::text FROM pg_attribute WHERE attrelid = to_regclass($1) AND attidentity <> ''", table)
	if err != nil {
		return err
	}
	columns, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, c := range columns {
		if _, err := tx.Exec(ctx, "SELECT setval(pg_get_serial_sequence($1, $2), coalesce(max("+pgx.Identifier{c}.Sanitize()+"), 0) + 1, false) FROM "+table, table, c); err != nil {
			return err
		}
	}
	return nil
}

// forgetDays adapts the days to a restore without call data: none is stored.
// An archived day stays known, because it can be read back.
func forgetDays(ctx context.Context, tx pgx.Tx, now time.Time) error {
	if _, err := tx.Exec(ctx, "DELETE FROM ops.storage_day WHERE state <> 'dropped' AND archived_at IS NULL"); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE ops.storage_day SET state = 'dropped', origin = 'live', dropped_at = $1, expires_at = NULL WHERE state <> 'dropped'", now)
	return err
}

// RecordJob records the restore, or the backup of a snapshot.
func (r *Restorer) RecordJob(ctx context.Context, j storage.Job) error { return r.m.RecordJob(ctx, j) }

// RecordJob ends the snapshot and records the backup.
func (s *Snapshot) RecordJob(ctx context.Context, j storage.Job) error {
	if err := s.tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		return classify(err)
	}
	return s.m.RecordJob(ctx, j)
}
