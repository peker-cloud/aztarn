// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/filelock"
	"github.com/peker-cloud/aztarn/internal/storage"
)

const (
	// A backup waits this long for the maintenance in progress and for the
	// batch that is being written.
	maintainWait = time.Minute
	batchWait    = time.Minute

	copyPrefix = ".backup-"
	opsPart    = "ops/" + opsName
	callsPart  = "calls/"
)

// Snapshot is the data directory at one moment. The pages of each file are
// read inside a transaction that was open at that moment; the files of
// complete days do not change and are opened one after another.
type Snapshot struct {
	r       *Reader
	calls   bool
	schema  int
	lock    *filelock.Lock // of maintenance: no day is closed or dropped
	ops     *sql.Tx
	files   []dayFile
	open    []*sql.DB
	compact string // copy of ops.db without call data
}

type dayFile struct {
	key  storage.TypeDay
	name string
	tx   *sql.Tx // nil for a complete day
}

var _ storage.Snapshot = (*Snapshot)(nil)

// OpenSnapshot opens a snapshot, also while a collector writes. Its writes
// wait for some milliseconds while the files that can change are opened.
func OpenSnapshot(ctx context.Context, o Options, calls bool) (*Snapshot, error) {
	o, err := o.withDefaults()
	if err != nil {
		return nil, err
	}
	if err := checkDir(o.Dir, false); err != nil {
		return nil, startError(err)
	}
	lock, err := filelock.Wait(ctx, filepath.Join(o.Dir, maintainName), maintainWait)
	if errors.Is(err, filelock.ErrHeld) {
		return nil, fmt.Errorf("%w: storage maintenance is running", storage.ErrUnavailable)
	}
	if err != nil {
		return nil, classify(err)
	}
	f, err := openFiles(ctx, o.Dir, false, o.Clock, o.migrations)
	if err != nil {
		_ = lock.Close()
		return nil, startError(err)
	}
	s := &Snapshot{r: newReader(o, f), calls: calls, lock: lock}
	if s.schema, err = userVersion(ctx, f.ops.read); err == nil {
		switch known := len(o.migrations[opsFamily]); {
		case s.schema > known:
			err = errcode.New(errcode.StorageSchemaNewer, s.schema, known)
		case s.schema == 0:
			err = fmt.Errorf("%w: %s holds no Aztarn schema", storage.ErrUnavailable, o.Dir)
		case calls:
			err = s.freeze(ctx)
		default:
			err = s.compactOps(ctx)
		}
	}
	if err != nil {
		_ = s.Close()
		return nil, classify(err)
	}
	return s, nil
}

// freeze opens a read transaction on every file that can still change while
// it holds the write lock of ops.db. Every batch begins and ends with a write
// to it, so the snapshot has whole batches; one that is being applied is in
// the journal, and the start after a restore finishes it.
func (s *Snapshot) freeze(ctx context.Context) error {
	var w *sql.Tx
	var err error
	for end := time.Now().Add(batchWait); ; { // each try waits for the busy_timeout
		if w, err = s.r.files.ops.write.BeginTx(ctx, nil); err == nil {
			break
		}
		if ctx.Err() != nil || time.Now().After(end) {
			return err
		}
	}
	defer func() { _ = w.Rollback() }() // nothing was written
	days, err := listDays(ctx, w)
	if err != nil {
		return err
	}
	if s.ops, err = s.begin(ctx, s.r.files.ops.read); err != nil {
		return err
	}
	for i := range days {
		d := &days[i]
		k := storage.TypeDay{Type: d.Type, Day: d.Day}
		p := s.r.files.path(k)
		if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) || d.State == storage.DayDropped {
			continue
		} else if err != nil {
			return err
		}
		x := dayFile{key: k, name: filepath.Base(p)}
		if d.State == storage.DayPrepared {
			if x.tx, err = s.openDay(ctx, p); err != nil {
				return fmt.Errorf("%s: %w", x.name, err)
			}
		}
		s.files = append(s.files, x)
	}
	return nil
}

func (s *Snapshot) openDay(ctx context.Context, path string) (*sql.Tx, error) {
	f, err := openFile(path)
	if err != nil {
		return nil, err
	}
	s.open = append(s.open, f.read)
	return s.begin(ctx, f.read)
}

// begin starts a read transaction; its first read decides what it sees.
func (s *Snapshot) begin(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&n); err != nil {
		return nil, errors.Join(err, tx.Rollback())
	}
	return tx, nil
}

// compactOps copies ops.db without the journal. The pages of the file itself
// would hold parts of old batches, which are call data.
func (s *Snapshot) compactOps(ctx context.Context) (err error) {
	dir := s.r.files.dir
	list, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range list { // of a backup that was killed; the lock is ours
		if strings.HasPrefix(e.Name(), copyPrefix) {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	f, err := os.CreateTemp(dir, copyPrefix+"*") // mode 0600
	if err != nil {
		return err
	}
	s.compact = f.Name()
	if err := f.Close(); err != nil {
		return err
	}
	if _, err := s.r.files.ops.write.ExecContext(ctx, "VACUUM INTO ?", s.compact); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", dsn(s.compact, "_pragma=secure_delete(1)&_pragma=journal_mode(MEMORY)"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, "DELETE FROM batch_journal")
	return err
}

// Schema implements storage.Snapshot.
func (s *Snapshot) Schema() int { return s.schema }

// Close implements storage.Snapshot.
func (s *Snapshot) Close() error {
	err := s.end()
	for _, db := range s.open {
		err = errors.Join(err, db.Close())
	}
	err = errors.Join(err, s.r.Close())
	if s.compact != "" {
		err = errors.Join(err, os.Remove(s.compact))
	}
	return errors.Join(err, s.lock.Close())
}

// end ends the read transactions.
func (s *Snapshot) end() (err error) {
	if s.ops != nil {
		err = s.ops.Rollback()
		s.ops = nil
	}
	for i := range s.files {
		if tx := s.files[i].tx; tx != nil {
			err = errors.Join(err, tx.Rollback())
			s.files[i].tx = nil
		}
	}
	return err
}

// Write implements storage.Snapshot.
func (s *Snapshot) Write(ctx context.Context, put func(storage.Part, io.Reader) error) error {
	for i := range s.files {
		if err := s.day(ctx, &s.files[i], put); err != nil {
			return classify(err)
		}
	}
	if s.calls {
		return classify(pages(ctx, s.ops, storage.Part{Name: opsPart}, put))
	}
	f, err := os.Open(s.compact)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	return put(storage.Part{Name: opsPart, Size: st.Size()}, f)
}

func (s *Snapshot) day(ctx context.Context, d *dayFile, put func(storage.Part, io.Reader) error) (err error) {
	tx := d.tx
	if tx == nil {
		f, err := openFile(filepath.Join(s.r.files.dir, d.name))
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, f.read.Close()) }()
		if tx, err = s.begin(ctx, f.read); err != nil {
			return fmt.Errorf("%s: %w", d.name, err)
		}
		defer func() { err = errors.Join(err, tx.Rollback()) }()
	}
	p := storage.Part{Name: callsPart + d.name}
	v, err := userVersion(ctx, tx)
	if err != nil {
		return err
	}
	if v > 0 { // otherwise the file was created at this moment
		for _, table := range dayTables[d.key.Type] {
			var n int64
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
				return fmt.Errorf("%s: %w", d.name, err)
			}
			p.Rows += n
		}
	}
	return pages(ctx, tx, p, put)
}

// pages puts the file as the transaction sees it.
func pages(ctx context.Context, tx *sql.Tx, p storage.Part, put func(storage.Part, io.Reader) error) (err error) {
	var count, size int64
	if err := errors.Join(tx.QueryRowContext(ctx, "PRAGMA page_count").Scan(&count), tx.QueryRowContext(ctx, "PRAGMA page_size").Scan(&size)); err != nil {
		return fmt.Errorf("%s: %w", p.Name, err)
	}
	p.Size = count * size
	rows, err := tx.QueryContext(ctx, "SELECT data FROM sqlite_dbpage ORDER BY pgno")
	if err != nil {
		return fmt.Errorf("%s: %w", p.Name, err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	return put(p, &pageReader{rows: rows})
}

type pageReader struct {
	rows *sql.Rows
	page sql.RawBytes
}

func (r *pageReader) Read(b []byte) (int, error) {
	for len(r.page) == 0 {
		if !r.rows.Next() {
			if err := r.rows.Err(); err != nil {
				return 0, err
			}
			return 0, io.EOF
		}
		if err := r.rows.Scan(&r.page); err != nil {
			return 0, err
		}
	}
	n := copy(b, r.page)
	r.page = r.page[n:]
	return n, nil
}

// RecordJob ends the snapshot and records the backup.
func (s *Snapshot) RecordJob(ctx context.Context, j storage.Job) error {
	if err := s.end(); err != nil {
		return classify(err)
	}
	return (&Maintenance{s: &Store{Reader: s.r}}).RecordJob(ctx, j)
}

// Restorer replaces the files of a data directory.
type Restorer struct {
	o     Options
	locks []*filelock.Lock
}

var _ storage.Restorer = (*Restorer)(nil)

// OpenRestorer takes the locks of the collector and of maintenance
// (AZ-1204). A directory that does not exist is created by Load.
func OpenRestorer(_ context.Context, o Options) (*Restorer, error) {
	o, err := o.withDefaults()
	if err != nil {
		return nil, err
	}
	r := &Restorer{o: o}
	err = checkDir(o.Dir, false)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err == nil {
		err = r.takeLocks()
	}
	if err != nil {
		_ = r.Close()
		return nil, startError(err)
	}
	return r, nil
}

func (r *Restorer) takeLocks() error {
	for _, name := range []string{lockName, maintainName} {
		f, err := filelock.Try(filepath.Join(r.o.Dir, name))
		if errors.Is(err, filelock.ErrHeld) {
			return errcode.Wrap(errcode.StorageOtherWriter, storage.ErrUnavailable)
		}
		if err != nil {
			return err
		}
		r.locks = append(r.locks, f)
	}
	return nil
}

// Close implements storage.Restorer.
func (r *Restorer) Close() (err error) {
	for _, f := range r.locks {
		err = errors.Join(err, f.Close())
	}
	r.locks = nil
	return err
}

// stored lists the database files of a directory with their WAL.
func stored(dir string) (out []string, err error) {
	list, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, e := range list {
		base := strings.TrimSuffix(strings.TrimSuffix(e.Name(), "-wal"), "-shm")
		if strings.HasSuffix(base, ".db") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out, err
}

// Empty implements storage.Restorer.
func (r *Restorer) Empty(context.Context) (bool, error) {
	l, err := stored(r.o.Dir)
	if err != nil {
		return false, err
	}
	_, err = os.Lstat(filepath.Join(r.o.Dir, replacingName))
	return len(l) == 0 && err != nil, nil
}

// Load implements storage.Restorer. Every file is written and synced before
// the first stored one is replaced.
func (r *Restorer) Load(ctx context.Context, l storage.Load) error {
	if known := len(r.o.migrations[opsFamily]); l.Schema < 1 || l.Schema > known {
		return errcode.New(errcode.StorageBackupNewer, l.Schema, known)
	}
	if err := checkDir(r.o.Dir, true); err != nil {
		return err
	}
	if err := filelock.MatchOwner(r.o.Dir); err != nil {
		return err
	}
	if len(r.locks) == 0 {
		if err := r.takeLocks(); err != nil {
			return err
		}
	}
	if v, err := storage.FreeSpace(r.o.Dir); err == nil && int64(v.Free) < l.Bytes {
		return fmt.Errorf("%w: the backup needs %d MiB and %s has %d MiB free", storage.ErrUnavailable, l.Bytes>>20, r.o.Dir, v.Free>>20)
	}
	staging := filepath.Join(r.o.Dir, stagingName)
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	if err := os.Mkdir(staging, 0o700); err != nil {
		return err
	}
	if err := r.stage(ctx, staging, l); err != nil {
		return errors.Join(err, os.RemoveAll(staging))
	}
	if err := r.replace(staging); err != nil {
		return err
	}
	// The locks are taken again by the store, which migrates and finishes
	// the batch of the journal.
	if err := r.Close(); err != nil {
		return err
	}
	s, err := Open(ctx, r.o, StartOptions{})
	if err != nil {
		return err
	}
	return errors.Join(s.Close(), r.takeLocks())
}

// stage writes the parts to a directory of their own.
func (r *Restorer) stage(ctx context.Context, dir string, l storage.Load) error {
	ops := false
	for {
		p, body, err := l.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name, err := partFile(p.Name)
		if err != nil {
			return err
		}
		if err := writeFile(ctx, filepath.Join(dir, name), body); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		ops = ops || name == opsName
	}
	if !ops {
		return errors.New("the operational data is missing")
	}
	db, err := sql.Open("sqlite", dsn(filepath.Join(dir, opsName), ""))
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	v, err := userVersion(ctx, db)
	if err == nil && v != l.Schema {
		err = fmt.Errorf("the backup has schema version %d and its files %d", l.Schema, v)
	}
	if err == nil && !l.Calls {
		err = forgetDays(ctx, db, r.o.Clock.Now())
	}
	return errors.Join(err, db.Close())
}

// partFile returns the file of a part: ops.db or that of a day.
func partFile(part string) (string, error) {
	if part == opsPart {
		return opsName, nil
	}
	if name, ok := strings.CutPrefix(part, callsPart); ok {
		base, isDB := strings.CutSuffix(name, ".db")
		family, day, _ := strings.Cut(base, "-")
		for _, f := range families {
			if d, err := storage.ParseDate(day); isDB && f == family && err == nil && d.String() == day {
				return name, nil
			}
		}
	}
	return "", fmt.Errorf("unexpected part %s", part)
}

func writeFile(ctx context.Context, path string, body io.Reader) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	for err == nil {
		var n int
		if n, err = io.ReadFull(body, buf); n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				err = werr
			}
		}
		if err == nil {
			err = ctx.Err()
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// replace deletes the stored files and moves the new ones in. The name of
// the directory tells that this was interrupted.
func (r *Restorer) replace(staging string) error {
	replacing := filepath.Join(r.o.Dir, replacingName)
	if err := os.RemoveAll(replacing); err != nil {
		return err
	}
	if err := os.Rename(staging, replacing); err != nil {
		return err
	}
	old, err := stored(r.o.Dir)
	if err != nil {
		return err
	}
	for _, p := range old {
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	list, err := os.ReadDir(replacing)
	if err != nil {
		return err
	}
	for _, e := range list {
		p := filepath.Join(r.o.Dir, e.Name())
		if err := os.Rename(filepath.Join(replacing, e.Name()), p); err != nil {
			return err
		}
		if err := filelock.MatchOwner(p); err != nil {
			return err
		}
	}
	return os.Remove(replacing)
}

// forgetDays adapts the days to a restore without call data: none is stored.
// An archived day stays known, because it can be read back.
func forgetDays(ctx context.Context, db *sql.DB, now time.Time) error {
	if _, err := db.ExecContext(ctx, "DELETE FROM storage_day WHERE state <> 'dropped' AND archived_at IS NULL"); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, "UPDATE storage_day SET state = 'dropped', origin = 'live', dropped_at = ?, expires_at = NULL WHERE state <> 'dropped'", now.UnixMicro())
	return err
}

// RecordJob records the restore.
func (r *Restorer) RecordJob(ctx context.Context, j storage.Job) error {
	f, err := openFiles(ctx, r.o.Dir, false, r.o.Clock, r.o.migrations)
	if err != nil {
		return classify(err)
	}
	reader := newReader(r.o, f)
	return errors.Join((&Maintenance{s: &Store{Reader: reader}}).RecordJob(ctx, j), reader.Close())
}
