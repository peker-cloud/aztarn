// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package sqlite is the SQLite storage backend of standalone mode (spec 003
// research R-13).
//
// The data directory holds ops.db and one file per day and data type, such
// as calls-2026-01-31.db, all in WAL mode. A file is created by the first
// record of its day. Dropping a day deletes its file.
//
// SQLite commits one file at a time, and a batch touches several. So a batch
// is first committed to the journal in ops.db, then applied to the files, and
// then removed from the journal. A batch that is still there when the
// storage opens is applied again: records that are already stored are
// skipped by their identifiers.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // the driver, in Go

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/filelock"
	"github.com/peker-cloud/aztarn/internal/storage"
)

const (
	opsName  = "ops.db"
	lockName = "aztarn.lock"
	// maintainName is the lock of a process that closes or drops days, or
	// that needs them to stay, as a backup does.
	maintainName = "maintenance.lock"
	// A restore writes its files to stagingName. While it replaces the
	// stored files the directory has the name replacingName: the storage does
	// not open then.
	stagingName   = ".restore"
	replacingName = ".restoring"

	// maxOpen is the number of files that are open at once, ops.db included.
	maxOpen = 16
	// A file that nobody used for idleAfter is closed.
	idleAfter = 5 * time.Minute
	idleCheck = time.Minute
	// dropWait is how long a drop waits for the reads of its file.
	dropWait = 10 * time.Second
)

// file is an open database file: one connection writes, several read. The
// writing one is nil until something is written: opening it takes much longer.
type file struct {
	write, read *sql.DB

	refs int
	used time.Time
	free chan struct{} // set by remove: closed when refs is 0
}

func (f *file) close() error {
	err := f.read.Close()
	if f.write != nil {
		// The last connection writes the WAL into the file and deletes it.
		err = errors.Join(err, f.write.Close())
	}
	return err
}

// files opens the files of a data directory when they are needed.
type files struct {
	dir        string
	clock      clock.Clock
	migrations map[string][]migration
	ops        *file

	mu       sync.Mutex
	open     map[storage.TypeDay]*file
	removing map[storage.TypeDay]bool
	closed   bool
}

// checkModes is false where file modes do not carry permissions.
var checkModes = runtime.GOOS != "windows"

// checkDir makes sure that only its owner can enter the data directory. With
// create, a missing one is created.
func checkDir(dir string, create bool) error {
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	st, err := os.Stat(dir)
	switch {
	case err != nil:
		return err
	case !st.IsDir():
		return fmt.Errorf("%s is not a directory", dir)
	case checkModes && st.Mode().Perm()&0o077 != 0:
		return fmt.Errorf("%s has mode %04o; it must be 0700", dir, st.Mode().Perm())
	}
	return nil
}

// lockDir takes the lock of the only writer; nil without an error when
// another process has it.
func lockDir(dir string) (*filelock.Lock, error) {
	f, err := filelock.Try(filepath.Join(dir, lockName))
	if errors.Is(err, filelock.ErrHeld) {
		return nil, nil
	}
	return f, err
}

// openFiles opens ops.db. Without create it must exist.
func openFiles(ctx context.Context, dir string, create bool, clk clock.Clock, m map[string][]migration) (*files, error) {
	f := &files{dir: dir, clock: clk, migrations: m, open: map[storage.TypeDay]*file{}, removing: map[storage.TypeDay]bool{}}
	if _, err := os.Lstat(filepath.Join(dir, replacingName)); err == nil {
		return nil, fmt.Errorf("%s: a restore was interrupted; run aztarn restore again", dir)
	}
	p := filepath.Join(dir, opsName)
	if err := touch(p, create); err != nil {
		return nil, err
	}
	ops, err := openFile(p)
	if err != nil {
		return nil, err
	}
	if err := ops.openWrite(ctx, p); err != nil {
		_ = ops.close()
		return nil, err
	}
	f.ops = ops
	return f, nil
}

// touch makes sure that a file exists, with create, or returns
// fs.ErrNotExist. SQLite gives the WAL the mode of the file.
func touch(path string, create bool) error {
	if !create {
		_, err := os.Stat(path)
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

func dsn(path, params string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/dir
	}
	return (&url.URL{Scheme: "file", Path: p}).String() + "?mode=rw&_pragma=busy_timeout(5000)&" + params
}

// idleConn is how long a connection without use is kept.
const idleConn = 5 * time.Minute

// openFile opens an existing file for reads.
func openFile(path string) (*file, error) {
	r, err := sql.Open("sqlite", dsn(path, "_pragma=query_only(1)"))
	if err != nil {
		return nil, err
	}
	r.SetMaxOpenConns(maxReads + storage.MaxBackground)
	// A search beside a deep search must not open the file each time. What
	// nobody uses for a while gives its cache back.
	r.SetMaxIdleConns(2)
	r.SetConnMaxIdleTime(idleConn)
	return &file{read: r}, nil
}

// openWrite opens the writing connection. Every commit is synced: the
// journal must reach the disk before the files it describes, and those before
// the journal is emptied, or a power failure could leave a part of a batch.
func (f *file) openWrite(ctx context.Context, path string) error {
	if f.write != nil {
		return nil
	}
	w, err := sql.Open("sqlite", dsn(path, "_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=journal_size_limit(67108864)&_pragma=foreign_keys(1)"))
	if err != nil {
		return err
	}
	w.SetMaxOpenConns(1)
	if err := w.PingContext(ctx); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), errors.Join(err, w.Close()))
	}
	f.write = w
	return nil
}

func (f *files) path(k storage.TypeDay) string {
	return filepath.Join(f.dir, families[k.Type]+"-"+k.Day.String()+".db")
}

// access is what a file is opened for.
type openMode int

const (
	toRead   openMode = iota
	toWrite           // an existing file
	toCreate          // to write, also a new file
)

// acquire returns the file of a day, which stays open until release. It is
// nil when there is none and a is not toCreate: a day without a file holds
// nothing.
func (f *files) acquire(ctx context.Context, k storage.TypeDay, a openMode) (*file, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, fmt.Errorf("%w: closed", storage.ErrUnavailable)
	}
	if f.removing[k] {
		if a == toCreate {
			return nil, fmt.Errorf("%w: %s of %s is being dropped", storage.ErrUnavailable, k.Type, k.Day)
		}
		return nil, nil
	}
	p := f.path(k)
	x := f.open[k]
	if x == nil {
		if err := touch(p, a == toCreate); err != nil {
			if errors.Is(err, fs.ErrNotExist) && a != toCreate {
				return nil, nil
			}
			return nil, err
		}
		if err := f.room(); err != nil {
			return nil, err
		}
		var err error
		if x, err = openFile(p); err != nil {
			return nil, err
		}
		if err := f.migrate(ctx, x, k); err != nil {
			_ = x.close()
			return nil, fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
		f.open[k] = x
	}
	if a != toRead {
		if err := x.openWrite(ctx, p); err != nil {
			return nil, err
		}
	}
	x.refs++
	return x, nil
}

// migrate brings a day file to the version of this program.
func (f *files) migrate(ctx context.Context, x *file, k storage.TypeDay) error {
	family := families[k.Type]
	list := f.migrations[family]
	if v, err := userVersion(ctx, x.read); err != nil || v == len(list) {
		return err
	}
	if err := x.openWrite(ctx, f.path(k)); err != nil {
		return err
	}
	_, err := migrate(ctx, x.write, family, list, f.clock.Now())
	return err
}

func (f *files) release(x *file) {
	f.mu.Lock()
	defer f.mu.Unlock()
	x.refs--
	x.used = f.clock.Now()
	if x.refs == 0 && x.free != nil {
		close(x.free)
		x.free = nil
	}
}

// room closes the file that was idle for the longest time when as many as
// allowed are open. The caller holds mu.
func (f *files) room() error {
	if len(f.open)+1 < maxOpen { // and ops.db
		return nil
	}
	var oldest storage.TypeDay
	var x *file
	for k, c := range f.open {
		if c.refs == 0 && (x == nil || c.used.Before(x.used)) {
			oldest, x = k, c
		}
	}
	if x == nil {
		return fmt.Errorf("%w: %d files are in use", storage.ErrUnavailable, maxOpen)
	}
	delete(f.open, oldest)
	return x.close()
}

// closeIdle closes the files that were not used since before.
func (f *files) closeIdle(before time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var err error
	for k, x := range f.open {
		if x.refs == 0 && !x.used.After(before) {
			delete(f.open, k)
			err = errors.Join(err, x.close())
		}
	}
	return err
}

// remove deletes the file of a day once its reads have ended. Meanwhile
// the day has no file for new reads.
func (f *files) remove(ctx context.Context, k storage.TypeDay) error {
	f.mu.Lock()
	f.removing[k] = true
	x := f.open[k]
	var wait chan struct{}
	if x != nil && x.refs > 0 {
		wait = make(chan struct{})
		x.free = wait
	}
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.removing, k)
		f.mu.Unlock()
	}()
	if wait != nil {
		t := f.clock.NewTimer(dropWait)
		defer t.Stop()
		select {
		case <-wait:
		case <-t.C():
			return fmt.Errorf("%w: %s is being read", storage.ErrUnavailable, filepath.Base(f.path(k)))
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if x != nil {
		delete(f.open, k)
		if err := x.close(); err != nil {
			return err
		}
	}
	// The file goes last: while it exists, the drop is not complete.
	p := f.path(k)
	for _, name := range []string{p + "-wal", p + "-shm", p} {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// sizes returns the bytes of each day, from the directory.
func (f *files) sizes() (map[storage.TypeDay]int64, error) {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return nil, err
	}
	out := map[storage.TypeDay]int64{}
	for _, e := range entries {
		name, ok := strings.CutSuffix(strings.TrimSuffix(e.Name(), "-wal"), ".db")
		family, day, dated := strings.Cut(name, "-")
		if !ok || !dated {
			continue
		}
		d, err := storage.ParseDate(day)
		if err != nil {
			continue
		}
		for t, n := range families {
			if n != family {
				continue
			}
			// os.Stat: a directory entry can hold an old size.
			if st, err := os.Stat(filepath.Join(f.dir, e.Name())); err == nil {
				out[storage.TypeDay{Type: t, Day: d}] += st.Size()
			}
		}
	}
	return out, nil
}

// close closes every file. Reads must have ended.
func (f *files) close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil
	}
	f.closed = true
	var err error
	for _, x := range f.open {
		err = errors.Join(err, x.close())
	}
	clear(f.open)
	return errors.Join(err, f.ops.close())
}
