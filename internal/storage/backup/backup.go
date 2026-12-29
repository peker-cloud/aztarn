// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/chain"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/filelock"
	"github.com/peker-cloud/aztarn/internal/search/deep"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

// Options of a backup.
type Options struct {
	Config     *config.Config
	ConfigPath string
	Env        config.Env
	Calls      bool // include the call data
	Secrets    bool // include the files that the configuration names
	Recipient  age.Recipient
	Clock      clock.Clock
	// Skip is a file inside the state directory that is not part of it: the
	// backup itself.
	Skip string
}

// Report tells what a backup has.
type Report struct {
	Header  Header
	Entries int
	Bytes   int64 // before compression
	// LeftOut are the files that the configuration names and the backup
	// does not have.
	LeftOut []KeyFile
}

// KeyFile is a file with a credential that a configuration key names.
type KeyFile struct{ Key, Path string }

// keyFiles lists the values of every key that ends with _file. An element of
// a list is known by its name, as in hep.sources.gw-a.key_file.
func keyFiles(c *config.Config) (out []KeyFile) {
	var walk func(prefix string, v reflect.Value)
	walk = func(prefix string, v reflect.Value) {
		for i := range v.NumField() {
			name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("yaml"), ",")
			f := v.Field(i)
			if name == "" || name == "-" {
				continue
			}
			key := strings.TrimPrefix(prefix+"."+name, ".")
			switch {
			case f.Kind() == reflect.Struct:
				walk(key, f)
			case f.Kind() == reflect.Pointer && f.Type().Elem().Kind() == reflect.Struct && !f.IsNil():
				walk(key, f.Elem())
			case f.Kind() == reflect.String && strings.HasSuffix(name, "_file") && f.String() != "":
				out = append(out, KeyFile{Key: key, Path: f.String()})
			case f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.Struct:
				for _, x := range f.Seq2() {
					if n := x.FieldByName("Name"); n.IsValid() {
						walk(key+"."+n.String(), x)
					}
				}
			}
		}
	}
	walk("", reflect.ValueOf(c).Elem())
	return out
}

// inside reports whether path is dir or below it.
func inside(path, dir string) bool {
	a, err1 := filepath.Abs(path)
	b, err2 := filepath.Abs(dir)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(b, a)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func openSnapshot(ctx context.Context, o *Options) (storage.Snapshot, error) {
	get := func() *config.Config { return o.Config }
	switch o.Config.Storage.Backend {
	case config.BackendPostgres:
		return orNil(postgres.OpenSnapshot(ctx, postgres.FromConfig(get, o.Env, o.Clock, metrics.New()), o.Calls))
	case config.BackendSQLite:
		return orNil(sqlite.OpenSnapshot(ctx, sqlite.FromConfig(get, o.Clock, metrics.New()), o.Calls))
	}
	return nil, nil // storage.backend memory
}

func orNil[T storage.Snapshot](s T, err error) (storage.Snapshot, error) {
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Write writes a backup to w while the collector runs. After an error, what w
// received is not a backup (AZ-1240).
func Write(ctx context.Context, w io.Writer, o Options) (*Report, error) {
	r, err := write(ctx, w, &o)
	if err != nil {
		if _, coded := errors.AsType[*errcode.Error](err); !coded {
			err = errcode.Wrap(errcode.StorageBackupIncomplete, err, err.Error())
		}
		return nil, err
	}
	return r, nil
}

func write(ctx context.Context, w io.Writer, o *Options) (rep *Report, err error) {
	if o.Clock == nil {
		o.Clock = clock.Real()
	}
	now := o.Clock.Now().UTC()
	rep = &Report{Header: Header{Format: Version, Aztarn: storage.BinaryVersion(), Engine: o.Config.Storage.Backend, CreatedAt: now}}
	h := &rep.Header
	h.Options.Calls, h.Options.Secrets, h.Options.Standalone = o.Calls, o.Secrets, o.Config.Standalone

	yaml, err := os.ReadFile(o.ConfigPath)
	if err != nil {
		return nil, err
	}
	snap, err := openSnapshot(ctx, o)
	if err != nil {
		return nil, err
	}
	if snap != nil {
		defer func() { err = errors.Join(err, snap.Close()) }()
		h.Schema = snap.Schema()
	}
	out, err := newWriter(w, o.Recipient, now)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(out.json(headerName, h), out.bytes(configName, yaml)); err != nil {
		return nil, err
	}
	for _, f := range keyFiles(o.Config) {
		if inside(f.Path, o.Config.State.Dir) {
			continue // part of the state
		}
		if !o.Secrets {
			rep.LeftOut = append(rep.LeftOut, f)
			continue
		}
		b, err := os.ReadFile(f.Path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Key, err)
		}
		if err := out.bytes(secretsPrefix+f.Key, b); err != nil {
			return nil, err
		}
	}
	if err := writeState(ctx, out, o); err != nil {
		return nil, fmt.Errorf("state directory: %w", err)
	}
	if snap != nil {
		err := snap.Write(ctx, func(p storage.Part, r io.Reader) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return out.entry(p, r)
		})
		if err != nil {
			return nil, err
		}
	}
	if err := out.close(); err != nil {
		return nil, err
	}
	rep.Entries = len(out.list.Entries)
	for i := range out.list.Entries {
		rep.Bytes += out.list.Entries[i].Size
	}
	if snap != nil {
		job := storage.Job{Kind: storage.JobBackup, StartedAt: now, EndedAt: o.Clock.Now(), Result: storage.JobOK, Bytes: &rep.Bytes}
		if err := snap.RecordJob(ctx, job); err != nil {
			return nil, err
		}
	}
	return rep, nil
}

const tempPrefix = ".tmp-" // of the state package

// stateFile is a file of the state directory; its content is nil for a
// record file: those of the audit, of the access record and of the history of
// the alerts only grow, and
// the ones that a restore set aside do not change.
type stateFile struct {
	name string
	size int64
	mod  time.Time
	data []byte
}

// rootFile returns the name of a file that is directly in root.
func rootFile(root, p string) string {
	if filepath.Dir(p) != filepath.Clean(root) {
		return ""
	}
	return filepath.Base(p)
}

// listState lists the regular files of the state directory.
func listState(o *Options) (out []stateFile, err error) {
	root := o.Config.State.Dir
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (strings.HasPrefix(d.Name(), tempPrefix) || o.Config.Storage.Backend == config.BackendSQLite && inside(p, o.Config.Storage.SQLite.Dir)) {
				return fs.SkipDir
			}
			if p == filepath.Join(root, deep.Dir) { // deep searches are temporary (004 FR-033)
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), tempPrefix) || d.Name() == admin.AuditLock || isEnd(root, p) || rootFile(root, p) == state.FileSessions || o.Skip != "" && inside(p, o.Skip) {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out = append(out, stateFile{name: filepath.ToSlash(rel), size: st.Size(), mod: st.ModTime()})
		return nil
	})
	return out, err
}

// isEnd reports whether a file is the end of a chain, which changes with
// each record. The restored files get their own.
func isEnd(root, p string) bool {
	return p == filepath.Join(root, admin.AuditDir, chain.EndFile) || p == filepath.Join(root, accesslog.Dir, chain.EndFile)
}

func isAudit(name string) bool  { return strings.HasPrefix(name, admin.AuditDir+"/") }
func isAccess(name string) bool { return strings.HasPrefix(name, accesslog.Dir+"/") }

// isLines reports whether a file has a line for each record, and only grows:
// the access record and the history of the alerts.
func isLines(name string) bool { return isAccess(name) || alerts.IsHistory(name) }

// setAside reports whether a restore gave this name to records that were
// there before.
func setAside(name string) bool {
	return strings.HasPrefix(name, keptAudit) || strings.HasPrefix(name, keptAccess)
}

// readState reads the state directory as it was at one moment: a running
// collector replaces its files. The audit files are listed under their lock,
// so that they end with a whole record. The access record has no lock, grows
// with every search and loses its oldest files: writeState cuts it after a
// whole record.
func readState(ctx context.Context, o *Options) ([]stateFile, error) {
	if _, err := os.Stat(o.Config.State.Dir); err != nil {
		return nil, err
	}
	for try := 1; ; try++ {
		list, err := lockedList(ctx, o)
		for i := 0; err == nil && i < len(list); i++ {
			f := &list[i]
			if isAudit(f.name) || isLines(f.name) || setAside(f.name) {
				continue
			}
			if f.size > maxState {
				return nil, fmt.Errorf("%s has %d MiB, more than %d", f.name, f.size>>20, maxState>>20)
			}
			if f.data, err = os.ReadFile(filepath.Join(o.Config.State.Dir, filepath.FromSlash(f.name))); err == nil {
				f.size = int64(len(f.data))
			}
		}
		if err == nil {
			again, lerr := lockedList(ctx, o)
			if lerr != nil {
				return nil, lerr
			}
			if sameState(list, again) {
				return list, nil
			}
			err = errChanging
		}
		if try == 10 || !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errChanging) {
			return nil, err
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

var errChanging = errors.New("the files keep changing")

func sameState(a, b []stateFile) bool {
	a, b = withoutGrowing(a), withoutGrowing(b)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].name != b[i].name || a[i].size != b[i].size || !a[i].mod.Equal(b[i].mod) {
			return false
		}
	}
	return true
}

func withoutGrowing(l []stateFile) (out []stateFile) {
	for _, f := range l {
		if !isAudit(f.name) && !isLines(f.name) {
			out = append(out, f)
		}
	}
	return out
}

func lockedList(ctx context.Context, o *Options) ([]stateFile, error) {
	dir := filepath.Join(o.Config.State.Dir, admin.AuditDir)
	if _, err := os.Stat(dir); err == nil {
		lock, err := filelock.Wait(ctx, filepath.Join(dir, admin.AuditLock), 10*time.Second)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
	}
	return listState(o)
}

func writeState(ctx context.Context, out *writer, o *Options) error {
	list, err := readState(ctx, o)
	if err != nil {
		return err
	}
	for i := range list {
		f := &list[i]
		p := storage.Part{Name: statePrefix + f.name, Size: f.size}
		if isLines(f.name) {
			r, n, err := wholeRecords(filepath.Join(o.Config.State.Dir, filepath.FromSlash(f.name)), f.size)
			if errors.Is(err, fs.ErrNotExist) {
				continue // the retention deleted it since
			}
			if err != nil {
				return err
			}
			p.Size = n
			if err := errors.Join(out.entry(p, r), r.Close()); err != nil {
				return err
			}
			continue
		}
		if f.data != nil || f.size == 0 {
			if err := out.entry(p, bytes.NewReader(f.data)); err != nil {
				return err
			}
			continue
		}
		a, err := os.Open(filepath.Join(o.Config.State.Dir, filepath.FromSlash(f.name)))
		if err != nil {
			return err
		}
		err = errors.Join(out.entry(p, io.LimitReader(a, f.size)), a.Close())
		if err != nil {
			return err
		}
	}
	return nil
}

type limited struct {
	io.Reader
	io.Closer
}

// wholeRecords opens a file of lines that can be growing: what it had at
// limit bytes without a line that is not complete.
func wholeRecords(path string, limit int64) (io.ReadCloser, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		return nil, 0, errors.Join(err, f.Close())
	}
	end := min(limit, st.Size()) // smaller after a write that failed and was taken back
	b := make([]byte, 64<<10)
	for end > 0 {
		n := min(end, int64(len(b)))
		if _, err := f.ReadAt(b[:n], end-n); err != nil {
			return nil, 0, errors.Join(err, f.Close())
		}
		i := bytes.LastIndexByte(b[:n], '\n')
		end -= n
		if i >= 0 {
			end += int64(i) + 1
			break
		}
	}
	return limited{io.LimitReader(f, end), f}, end, nil
}

// WriteFile writes a backup to a new file with mode 0600. It has a temporary
// name until it is complete, and an existing file is kept.
func WriteFile(ctx context.Context, path string, o Options) (rep *Report, err error) {
	incomplete := func(err error) error { return errcode.Wrap(errcode.StorageBackupIncomplete, err, err.Error()) }
	exists := func() error {
		if _, err := os.Lstat(path); err == nil {
			return incomplete(fmt.Errorf("%s exists already", path))
		}
		return nil
	}
	if err := exists(); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*") // mode 0600
	if err != nil {
		return nil, incomplete(err)
	}
	defer func() {
		if err != nil {
			_ = f.Close() // the file goes away
			_ = os.Remove(f.Name())
		}
	}()
	o.Skip = f.Name()
	if rep, err = Write(ctx, f, o); err != nil {
		return nil, err
	}
	if err := errors.Join(f.Sync(), f.Close(), exists()); err != nil {
		return nil, incomplete(err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return nil, incomplete(err)
	}
	return rep, nil
}
