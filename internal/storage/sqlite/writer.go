// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/filelock"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// Options configure the backend.
type Options struct {
	Dir         string // storage.sqlite.dir
	ReadTimeout func() time.Duration
	// Paused reports that the disk limit is reached: Write then stores
	// nothing and returns storage.ErrPaused.
	Paused  func() bool
	Clock   clock.Clock
	Metrics *metrics.Registry

	// migrations replaces the embedded ones in tests.
	migrations map[string][]migration
}

// FromConfig returns the options of a configuration. cfg returns the
// configuration in effect.
func FromConfig(cfg func() *config.Config, clk clock.Clock, reg *metrics.Registry) Options {
	return Options{
		Dir: cfg().Storage.SQLite.Dir, ReadTimeout: func() time.Duration { return cfg().Storage.ReadTimeout.D() },
		Clock: clk, Metrics: reg,
	}
}

func (o Options) withDefaults() (Options, error) {
	if o.ReadTimeout == nil {
		o.ReadTimeout = func() time.Duration { return 5 * time.Second }
	}
	if o.Paused == nil {
		o.Paused = func() bool { return false }
	}
	if o.Clock == nil {
		o.Clock = clock.Real()
	}
	if o.Metrics == nil {
		o.Metrics = metrics.New()
	}
	var err error
	if o.migrations == nil {
		o.migrations, err = loadMigrations(embedded)
	}
	return o, err
}

// Store is the storage of a process that writes: the collector, or a
// maintenance command while no collector runs. It holds the lock of the data
// directory (R-06).
type Store struct {
	*Reader
	Schema int // applied version

	lock *filelock.Lock
	stop func()

	// mu is held while a batch is stored and while a day closes, so that no
	// batch writes to a day that was closed.
	mu sync.Mutex
	// pending: the journal may hold a batch that is not in every file yet.
	pending bool
	ids     storage.Sequence // of acknowledgements

	// fault is called in tests at each step of a batch: before each record
	// and the commit of the journal, before the commit of each file, and
	// before the journal is emptied. An error fails the batch there.
	fault   func(step string, n int) error
	faultMu sync.Mutex // the files of a batch are written at the same time
}

// Steps of a batch, for Store.fault.
const (
	stepRecord  = "record"
	stepJournal = "journal"
	stepFile    = "file"
	stepClear   = "clear"
)

var _ storage.Writer = (*Store)(nil)

// StartOptions are what Open does besides opening the files.
type StartOptions struct {
	Days []storage.Date // to prepare
	// Run, when it is set, migrates and prepares days instead.
	Run func(ctx context.Context, m *Maintenance) error
}

// Open opens the storage before the collector listens (R-21): it creates
// the data directory, takes its lock, migrates, prepares days and finishes a
// batch that was interrupted. Errors carry AZ-1201 to AZ-1206.
func Open(ctx context.Context, o Options, s StartOptions) (*Store, error) {
	st, err := open(ctx, o, true)
	if err != nil {
		return nil, startError(err)
	}
	if err := st.start(ctx, s); err != nil {
		_ = st.Close()
		return nil, startError(err)
	}
	return st, nil
}

// open takes the lock and opens ops.db.
func open(ctx context.Context, o Options, create bool) (*Store, error) {
	o, err := o.withDefaults()
	if err != nil {
		return nil, err
	}
	if err := checkDir(o.Dir, create); err != nil {
		return nil, err
	}
	lock, err := lockDir(o.Dir)
	if err != nil {
		return nil, err
	}
	if lock == nil {
		return nil, errcode.Wrap(errcode.StorageOtherWriter, storage.ErrUnavailable)
	}
	f, err := openFiles(ctx, o.Dir, create, o.Clock, o.migrations)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s := &Store{Reader: newReader(o, f), lock: lock, pending: true, stop: func() { cancel(); <-done }}
	go func() { defer close(done); s.idle(ctx) }()
	return s, nil
}

// idle closes the files that are not used any more.
func (s *Store) idle(ctx context.Context) {
	t := s.o.Clock.NewTicker(idleCheck)
	defer t.Stop()
	for {
		select {
		case <-t.C():
			// An error here concerns a file that nobody waits for. Its next
			// use reports it.
			_ = s.files.closeIdle(s.o.Clock.Now().Add(-idleAfter))
		case <-ctx.Done():
			return
		}
	}
}

func (s *Store) start(ctx context.Context, o StartOptions) error {
	m := s.Maintenance()
	var err error
	if o.Run != nil {
		err = o.Run(ctx, m)
	} else if _, err = m.Migrate(ctx); err == nil {
		err = m.Prepare(ctx, o.Days...)
	}
	if err != nil {
		return err
	}
	if s.Schema, err = userVersion(ctx, s.files.ops.write); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recover(ctx)
}

// startError gives a start failure its code: AZ-1201 unless it has one.
func startError(err error) error {
	if _, coded := errors.AsType[*errcode.Error](err); coded {
		return err
	}
	return errcode.New(errcode.StorageUnreachable, err.Error())
}

// Close waits for the reads and the batch in progress, closes every file and
// releases the lock.
func (s *Store) Close() error {
	s.stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	return errors.Join(s.Reader.Close(), s.lock.Close())
}

// Ready implements storage.Writer. While a batch is being written the
// queue knows whether writes succeed, so Ready does not wait for it.
func (s *Store) Ready(ctx context.Context) error {
	if !s.mu.TryLock() {
		return nil
	}
	defer s.mu.Unlock()
	if s.pending && !s.o.Paused() {
		if err := s.recover(ctx); err != nil {
			return classify(err)
		}
	}
	_, err := userVersion(ctx, s.files.ops.write)
	return classify(err)
}

// Write implements storage.Writer. The batch is stored once the journal is
// committed. When a file cannot be written after that, Write returns the
// error, and the journal is applied before anything else is written.
func (s *Store) Write(ctx context.Context, batch []writeq.Record) error {
	if len(batch) == 0 {
		return nil
	}
	if s.o.Paused() {
		return storage.ErrPaused
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return classify(s.store(ctx, batch))
}

func (s *Store) step(name string, n int) error {
	s.faultMu.Lock()
	defer s.faultMu.Unlock()
	if s.fault == nil {
		return nil
	}
	return s.fault(name, n)
}

func (s *Store) store(ctx context.Context, batch []writeq.Record) error {
	if s.pending {
		if err := s.recover(ctx); err != nil {
			return err
		}
	}
	for i := range batch {
		if err := s.step(stepRecord, i); err != nil {
			return err
		}
	}
	p, err := s.journal(ctx, batch)
	if err != nil {
		return err
	}
	groups := byFile(p.Tables)
	counts, err := s.applyAll(ctx, groups)
	if err != nil {
		return err
	}
	stored := map[storage.DayType]int64{}
	skipped := false
	for i, group := range groups {
		n := counts[i]
		stored[group[0].Type] += n
		for _, t := range group {
			n -= int64(len(t.Rows))
		}
		skipped = skipped || n < 0
	}
	if err := s.clear(ctx); err != nil {
		return err
	}
	reg := s.o.Metrics
	for t, n := range stored {
		reg.Counter("collector_storage_rows_total", string(t)).Add(uint64(n))
	}
	if skipped {
		reg.Counter("collector_storage_retries_total", "duplicate").Inc()
	}
	if p.Redirected > 0 {
		reg.Counter("collector_storage_redirected_total", storage.RedirectClosed).Add(uint64(p.Redirected))
	}
	if p.TooLarge > 0 {
		reg.Counter("collector_drops_total", metrics.ReasonDetailTooLarge).Add(uint64(p.TooLarge))
	}
	return nil
}

// journal decides the day of each record and commits the batch to ops.db.
func (s *Store) journal(ctx context.Context, batch []writeq.Record) (*rows.Plan, error) {
	tx, err := s.files.ops.write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }() // nothing to do after a commit
	days, err := listDays(ctx, tx)
	if err != nil {
		return nil, err
	}
	open := map[storage.TypeDay]bool{}
	for i := range days {
		open[storage.TypeDay{Type: days[i].Type, Day: days[i].Day}] = rows.Open(&days[i])
	}
	p, err := rows.NewPlan(batch, storage.DateOf(s.o.Clock.Now()), open, values)
	if err != nil {
		return nil, err
	}
	// Calls go last: a call that can be read has its detail.
	slices.SortStableFunc(p.Tables, func(a, b *rows.Table) int {
		return int(flag(a.Type == storage.TypeCall)) - int(flag(b.Type == storage.TypeCall))
	})
	for _, t := range p.Tables {
		t.Columns = t.Columns[1:] // the day is the file
		if err := encodeTable(t, func(b []byte) error {
			_, err := tx.ExecContext(ctx, "INSERT INTO batch_journal (format, data) VALUES (?, ?)", journalFormat, b)
			return err
		}); err != nil {
			return nil, err
		}
	}
	for k, r := range p.Starts {
		if _, err := tx.ExecContext(ctx, "UPDATE storage_day SET min_start = min(coalesce(min_start, ?1), ?1), max_start = max(coalesce(max_start, ?2), ?2)"+
			" WHERE type = ?3 AND day = ?4", micros(r[0]), micros(r[1]), string(k.Type), k.Day.String()); err != nil {
			return nil, err
		}
	}
	if err := s.step(stepJournal, 0); err != nil {
		return nil, err
	}
	s.pending = true
	return p, tx.Commit()
}

// byFile groups tables that are stored in the same file.
func byFile(tables []*rows.Table) (out [][]*rows.Table) {
	for _, t := range tables {
		i := slices.IndexFunc(out, func(g []*rows.Table) bool { return g[0].Type == t.Type && g[0].Day == t.Day })
		if i < 0 {
			out = append(out, nil)
			i = len(out) - 1
		}
		out[i] = append(out[i], t)
	}
	return out
}

// filesAtOnce is how many files are written at the same time. Most of the time
// of a commit is waiting for the disk.
const filesAtOnce = 4

// applyAll writes the files of a batch, and those of calls after all the
// others.
func (s *Store) applyAll(ctx context.Context, groups [][]*rows.Table) ([]int64, error) {
	counts, errs := make([]int64, len(groups)), make([]error, len(groups))
	calls := slices.IndexFunc(groups, func(g []*rows.Table) bool { return g[0].Type == storage.TypeCall })
	if calls < 0 {
		calls = len(groups)
	}
	for _, part := range [2][2]int{{0, calls}, {calls, len(groups)}} {
		var wg sync.WaitGroup
		room := make(chan struct{}, filesAtOnce)
		for i := part[0]; i < part[1]; i++ {
			room <- struct{}{}
			wg.Go(func() {
				counts[i], errs[i] = s.apply(ctx, i, groups[i])
				<-room
			})
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			return nil, err
		}
	}
	return counts, nil
}

// apply inserts rows into one file, in one transaction, and returns how many
// were new.
func (s *Store) apply(ctx context.Context, n int, tables []*rows.Table) (stored int64, err error) {
	f, err := s.files.acquire(ctx, storage.TypeDay{Type: tables[0].Type, Day: tables[0].Day}, toCreate)
	if err != nil {
		return 0, err
	}
	defer s.files.release(f)
	tx, err := f.write.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }() // nothing to do after a commit
	for _, t := range tables {
		k, err := insert(ctx, tx, t)
		if err != nil {
			return 0, fmt.Errorf("%s of %s: %w", t.Name, t.Day, err)
		}
		stored += k
	}
	if err := s.step(stepFile, n); err != nil {
		return 0, err
	}
	return stored, tx.Commit()
}

// insert skips the rows whose identifier is already stored. Any other
// conflict is an error: a row must not disappear in silence.
func insert(ctx context.Context, tx *sql.Tx, t *rows.Table) (stored int64, err error) {
	key := "(" + t.Columns[0] + ") "
	if strings.HasPrefix(t.Name, "quality_") {
		key = "" // their only key has more columns: it is also the order of the table
	}
	stmt, err := tx.PrepareContext(ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES (?%s) ON CONFLICT %sDO NOTHING",
		t.Name, `"`+strings.Join(t.Columns, `", "`)+`"`, strings.Repeat(", ?", len(t.Columns)-1), key))
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, stmt.Close()) }()
	for _, r := range t.Rows {
		res, err := stmt.ExecContext(ctx, r...)
		if err != nil {
			return stored, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return stored, err
		}
		stored += n
	}
	return stored, nil
}

// clear empties the journal: every file has the batch.
func (s *Store) clear(ctx context.Context) error {
	if err := s.step(stepClear, 0); err != nil {
		return err
	}
	if _, err := s.files.ops.write.ExecContext(ctx, "DELETE FROM batch_journal"); err != nil {
		return err
	}
	s.pending = false
	return nil
}

// recover applies the batch that a stop or an error left in the journal. The
// caller holds mu.
func (s *Store) recover(ctx context.Context) error {
	ids, err := collect(ctx, s.files.ops.write, func(r scanner) (id int64, err error) { return id, r.Scan(&id) }, "SELECT id FROM batch_journal ORDER BY id")
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		s.pending = false
		return nil
	}
	for _, id := range ids {
		var format int
		var data []byte
		if err := s.files.ops.write.QueryRowContext(ctx, "SELECT format, data FROM batch_journal WHERE id = ?", id).Scan(&format, &data); err != nil {
			return err
		}
		if format != journalFormat {
			return fmt.Errorf("%w: format %d", errJournal, format)
		}
		t, err := decodeTable(data)
		if err != nil {
			return err
		}
		n, err := s.apply(ctx, int(id), []*rows.Table{t})
		if err != nil {
			return err
		}
		s.o.Metrics.Counter("collector_storage_rows_total", string(t.Type)).Add(uint64(n))
	}
	return s.clear(ctx)
}

// querier is a database or a transaction.
type querier interface {
	QueryContext(ctx context.Context, sql string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, sql string, args ...any) *sql.Row
}

// collect reads every row of a query.
func collect[T any](ctx context.Context, q querier, scan func(scanner) (T, error), query string, args ...any) (out []T, err error) {
	r, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	for r.Next() {
		v, err := scan(r)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, r.Err()
}
