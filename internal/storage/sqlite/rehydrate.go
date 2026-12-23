// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/filelock"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// loadingName is the directory of the files that a rehydration writes.
const loadingName = ".rehydrate"

// ReadDay implements storage.Maintainer.
func (m *Maintenance) ReadDay(ctx context.Context, t *storage.DayTable, d storage.Date, sorted bool, fn func([]any) error) error {
	f, err := m.s.files.acquire(ctx, storage.TypeDay{Type: t.Type, Day: d}, toRead)
	if err != nil {
		return classify(err)
	}
	if f == nil { // a day without records has no file
		days, err := m.Days(ctx)
		if err == nil && !slices.ContainsFunc(days, func(x storage.Day) bool { return x.Type == t.Type && x.Day == d && x.State != storage.DayDropped }) {
			err = fmt.Errorf("%s of %s is not stored", t.Type, d)
		}
		return err
	}
	defer m.s.files.release(f)
	return readTable(ctx, f.read, t, sorted, fn)
}

// readTable reads the table of a day. The error of fn is returned as it is.
func readTable(ctx context.Context, db querier, t *storage.DayTable, sorted bool, fn func([]any) error) (err error) {
	columns := make([]string, 0, len(t.Columns)+1)
	for _, c := range t.Columns {
		if c.Kind == storage.ColBlock {
			columns = append(columns, "dict_id", "block")
			continue
		}
		columns = append(columns, c.Name)
	}
	key := t.Columns[0].Name
	order := key
	if sorted && t.Sort != "" {
		order = t.Sort + ", " + key
	}
	list, err := db.QueryContext(ctx, "SELECT "+strings.Join(columns, ", ")+" FROM "+t.Table+" ORDER BY "+order)
	if err != nil {
		return classify(err)
	}
	defer func() { err = errors.Join(err, classify(list.Close())) }()
	values, into := make([]any, len(columns)), make([]any, len(columns))
	for i := range values {
		into[i] = &values[i]
	}
	row := make([]any, len(t.Columns))
	for list.Next() {
		if err := list.Scan(into...); err != nil {
			return classify(err)
		}
		n := 0
		for i, c := range t.Columns {
			v := values[n]
			if c.Kind == storage.ColBlock {
				n++
				if b, ok := values[n].([]byte); ok {
					dict, _ := v.(int64)
					if v, err = calldetail.Decompress(calldetail.Block{Schema: calldetail.Schema, DictID: uint32(dict), Data: b}); err != nil {
						return fmt.Errorf("%s %x: %w", c.Name, row[0], err)
					}
				} else {
					v = nil
				}
			} else if v, err = fromStored(c.Kind, v); err != nil {
				return fmt.Errorf("%s.%s: %w", t.Table, c.Name, err)
			}
			row[i] = v
			n++
		}
		if err := fn(row); err != nil {
			return err
		}
	}
	return classify(list.Err())
}

func fromStored(k storage.ColumnKind, v any) (any, error) {
	switch v := v.(type) {
	case nil:
		return nil, nil
	case []byte:
		if k == storage.ColUUID && len(v) == 16 {
			return [16]byte(v), nil
		}
	case int64:
		switch k {
		case storage.ColBool:
			return v != 0, nil
		case storage.ColInt, storage.ColTime:
			return v, nil
		}
	case string:
		switch k {
		case storage.ColList:
			var l []string
			err := json.Unmarshal([]byte(v), &l)
			return l, err
		case storage.ColText, storage.ColAddress, storage.ColJSON:
			return v, nil
		}
	}
	return nil, fmt.Errorf("unexpected value %T", v)
}

func toStored(k storage.ColumnKind, v any) any {
	switch v := v.(type) {
	case [16]byte:
		return v[:]
	case bool:
		return flag(v)
	case []string:
		return list(v)
	}
	return v
}

// Rehydrator writes the files of an archived day, beside a running
// collector: it never opens a file that the collector writes, except for one
// short transaction in ops.db.
type Rehydrator struct {
	m    *Maintenance
	day  storage.Date
	enc  *calldetail.Encoder
	lock *filelock.Lock
	open map[storage.DayType]*sql.DB
}

var _ storage.Rehydrator = (*Rehydrator)(nil)

// OpenRehydrator takes the lock of maintenance.
func OpenRehydrator(ctx context.Context, o Options, d storage.Date) (*Rehydrator, error) {
	o, err := o.withDefaults()
	if err != nil {
		return nil, err
	}
	if err := checkDir(o.Dir, false); err != nil {
		return nil, startError(err)
	}
	lock, err := filelock.Wait(ctx, filepath.Join(o.Dir, maintainName), maintainWait)
	if errors.Is(err, filelock.ErrHeld) {
		err = fmt.Errorf("%w: storage maintenance is running", storage.ErrUnavailable)
	}
	if err != nil {
		return nil, startError(err)
	}
	f, err := openFiles(ctx, o.Dir, false, o.Clock, o.migrations)
	if err != nil {
		return nil, startError(errors.Join(err, lock.Close()))
	}
	r := &Rehydrator{m: &Maintenance{s: &Store{Reader: newReader(o, f)}}, day: d, lock: lock, open: map[storage.DayType]*sql.DB{}}
	if err := r.start(ctx); err != nil {
		_ = r.Close()
		return nil, startError(err)
	}
	return r, nil
}

func (r *Rehydrator) start(ctx context.Context) (err error) {
	if r.enc, err = calldetail.NewEncoder(); err != nil {
		return err
	}
	stored, known, err := r.m.Version(ctx)
	switch {
	case err != nil:
		return err
	case stored > known:
		return errcode.New(errcode.StorageSchemaNewer, stored, known)
	case stored < known:
		return errcode.New(errcode.StorageMigrationsPending, known-stored)
	}
	// What is there was left by an interrupted one: the lock is ours.
	dir := r.Dir()
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	return filelock.MatchOwner(dir)
}

// Dir is a private directory for files that are needed until Close.
func (r *Rehydrator) Dir() string { return filepath.Join(r.m.s.files.dir, loadingName) }

// Days implements storage.Rehydrator.
func (r *Rehydrator) Days(ctx context.Context) ([]storage.Day, error) { return r.m.Days(ctx) }

// Measure implements storage.Rehydrator.
func (r *Rehydrator) Measure(ctx context.Context) (map[storage.DayType]int64, error) {
	return r.m.Measure(ctx)
}

// RecordJob implements storage.Rehydrator.
func (r *Rehydrator) RecordJob(ctx context.Context, j storage.Job) error {
	return r.m.RecordJob(ctx, j)
}

func (r *Rehydrator) loading(t storage.DayType) string {
	return filepath.Join(r.Dir(), filepath.Base(r.m.s.files.path(storage.TypeDay{Type: t, Day: r.day})))
}

// file returns the new file of a type. It has no journal: after an error it
// is deleted.
func (r *Rehydrator) file(ctx context.Context, t storage.DayType) (*sql.DB, error) {
	if db := r.open[t]; db != nil {
		return db, nil
	}
	p := r.loading(t)
	if err := touch(p, true); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn(p, "_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)&_pragma=cache_size(-32768)"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	r.open[t] = db
	_, err = migrate(ctx, db, families[t], r.m.s.files.migrations[families[t]], r.m.s.o.Clock.Now())
	return db, err
}

// loadRows is the number of rows in one transaction.
const loadRows = 10_000

// Load implements storage.Rehydrator.
func (r *Rehydrator) Load(ctx context.Context, t *storage.DayTable, next func() ([]any, error)) error {
	db, err := r.file(ctx, t.Type)
	if err != nil {
		return classify(err)
	}
	columns := make([]string, 0, len(t.Columns)+1)
	for _, c := range t.Columns {
		if c.Kind == storage.ColBlock {
			columns = append(columns, "dict_id", "block")
			continue
		}
		columns = append(columns, c.Name)
	}
	query := "INSERT INTO " + t.Table + " (" + strings.Join(columns, ", ") + ") VALUES (?" + strings.Repeat(", ?", len(columns)-1) + ")"
	for more := true; more; {
		if more, err = r.insert(ctx, db, query, t, next); err != nil {
			return err
		}
	}
	return nil
}

// insert stores up to loadRows rows and tells whether there may be more.
func (r *Rehydrator) insert(ctx context.Context, db *sql.DB, query string, t *storage.DayTable, next func() ([]any, error)) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, classify(err)
	}
	defer func() { _ = tx.Rollback() }() // nothing to do after a commit
	st, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return false, classify(err)
	}
	defer st.Close()
	var values []any
	for range loadRows {
		row, err := next()
		if err != nil {
			return false, err
		}
		if row == nil {
			return false, classify(tx.Commit())
		}
		values = values[:0]
		for i, c := range t.Columns {
			if c.Kind != storage.ColBlock {
				values = append(values, toStored(c.Kind, row[i]))
				continue
			}
			var dict int64
			var block any
			if raw, ok := row[i].([]byte); ok {
				b := r.enc.Compress(calldetail.Schema, raw)
				dict, block = int64(b.DictID), b.Data
			}
			values = append(values, dict, block)
		}
		if _, err := st.ExecContext(ctx, values...); err != nil {
			return false, classify(fmt.Errorf("%s: %w", t.Table, err))
		}
	}
	return true, classify(tx.Commit())
}

// Read implements storage.Rehydrator.
func (r *Rehydrator) Read(ctx context.Context, t *storage.DayTable, fn func([]any) error) error {
	db, err := r.file(ctx, t.Type)
	if err != nil {
		return classify(err)
	}
	return readTable(ctx, db, t, false, fn)
}

// Attach implements storage.Rehydrator. The files get their names first: no
// reader opens one before ops.db knows its day.
func (r *Rehydrator) Attach(ctx context.Context, types []storage.Rehydrated) error {
	// Nobody writes to a dropped day, and only maintenance, whose lock is ours,
	// changes its state.
	days, err := r.Days(ctx)
	if err != nil {
		return err
	}
	for _, d := range days {
		if d.Day == r.day && d.State != storage.DayDropped && slices.ContainsFunc(types, func(x storage.Rehydrated) bool { return x.Type == d.Type }) {
			return fmt.Errorf("%w: %s of %s is stored", storage.ErrInvalid, d.Type, r.day)
		}
	}
	sizes := map[storage.DayType]int64{}
	for _, x := range types {
		if sizes[x.Type], err = r.finish(ctx, x.Type); err != nil {
			return classify(err)
		}
	}
	tx, err := r.m.ops().BeginTx(ctx, nil)
	if err != nil {
		return classify(err)
	}
	defer func() { _ = tx.Rollback() }() // nothing to do after a commit
	for _, x := range types {
		var first, last any
		if x.Starts != nil {
			first, last = micros(x.Starts[0]), micros(x.Starts[1])
		}
		now := micros(r.m.s.o.Clock.Now())
		if _, err := tx.ExecContext(ctx, "INSERT INTO storage_day (type, day, state, origin, min_start, max_start, rows, bytes, prepared_at, frozen_at, archived_at, archive_checksum, archive_entry, expires_at)"+
			" VALUES (?1, ?2, 'archived', 'rehydrated', ?3, ?4, ?5, ?6, ?7, ?7, ?8, ?9, ?10, ?11)"+
			" ON CONFLICT (type, day) DO UPDATE SET state = 'archived', origin = 'rehydrated', min_start = ?3, max_start = ?4, rows = ?5, bytes = ?6, prepared_at = ?7, frozen_at = ?7,"+
			" archived_at = ?8, archive_checksum = ?9, archive_entry = ?10, expires_at = ?11, dropped_at = NULL, drop_reason = NULL",
			string(x.Type), r.day.String(), first, last, x.Rows, sizes[x.Type], now, micros(x.ArchivedAt), x.Checksum[:], string(x.Entry), micros(x.ExpiresAt)); err != nil {
			return classify(err)
		}
	}
	return classify(tx.Commit())
}

// finish closes a new file, makes it durable and gives it its name.
func (r *Rehydrator) finish(ctx context.Context, t storage.DayType) (int64, error) {
	db, err := r.file(ctx, t) // a type without rows also has a file
	if err != nil {
		return 0, err
	}
	delete(r.open, t)
	// The other files of days are in WAL mode, which the file remembers.
	_, err = db.ExecContext(ctx, "PRAGMA analysis_limit = 1000; ANALYZE; PRAGMA journal_mode = WAL")
	if err = errors.Join(err, db.Close()); err != nil {
		return 0, err
	}
	from, to := r.loading(t), r.m.s.files.path(storage.TypeDay{Type: t, Day: r.day})
	f, err := os.OpenFile(from, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	st, err := f.Stat()
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return 0, err
	}
	// The files of a drop that was interrupted after its last step.
	for _, name := range []string{to + "-wal", to + "-shm"} {
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
	}
	return st.Size(), errors.Join(os.Rename(from, to), filelock.MatchOwner(to), syncDir(r.m.s.files.dir))
}

// syncDir makes a rename durable.
func syncDir(dir string) error {
	if !checkModes { // a directory cannot be synced there
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// Close implements storage.Rehydrator.
func (r *Rehydrator) Close() (err error) {
	for _, db := range r.open {
		err = errors.Join(err, db.Close())
	}
	err = errors.Join(err, r.m.s.Reader.Close(), os.RemoveAll(r.Dir()))
	return errors.Join(err, r.lock.Close())
}
