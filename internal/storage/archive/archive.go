// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package archive writes complete days as Parquet to an S3-compatible bucket
// and brings them back (spec 003 R-16, R-18). The files are a public format:
// contracts/archive-layout.md.
package archive

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/errcode"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/s3"
)

// Uploader writes days to the bucket. It can only store objects: it never
// reads, lists or deletes any.
type Uploader struct {
	// Uploaded is called with the bytes of each file that was stored; may be
	// nil.
	Uploaded func(bytes int64)

	c           *s3.Client
	clock       clock.Clock
	prefix      string
	compression string
	spool       string
	maxFile     int64
	maxGroup    int
	schema      bool // the schema of the details was sent
}

// NewUploader returns an uploader with the write credentials of a
// configuration, which are read again for each maintenance run.
func NewUploader(cfg *config.Config, env config.Env, clk clock.Clock) (*Uploader, error) {
	a := &cfg.Storage.Archive
	c, err := newClient(cfg, env, clk, a.AccessKeyEnv, a.AccessKeyFile, a.SecretKeyEnv, a.SecretKeyFile)
	if err != nil {
		return nil, err
	}
	u := &Uploader{c: c, clock: clk, prefix: prefixOf(a.Prefix), compression: a.Compression, spool: a.SpoolDir, maxFile: maxFile, maxGroup: maxGroup}
	if u.spool != "" {
		u.maxFile = min(u.maxFile, int64(a.SpoolMaxBytes))
		u.maxGroup = min(u.maxGroup, int(u.maxFile/2))
	}
	return u, nil
}

func prefixOf(p string) string {
	if p == "" {
		return ""
	}
	return p + "/"
}

func newClient(cfg *config.Config, env config.Env, clk clock.Clock, keyEnv, keyFile, secretEnv, secretFile string) (*s3.Client, error) {
	a := &cfg.Storage.Archive
	key, err := config.ReadSecret(env, keyEnv, keyFile)
	if err != nil {
		return nil, err
	}
	secret, err := config.ReadSecret(env, secretEnv, secretFile)
	if err != nil {
		return nil, err
	}
	return s3.New(s3.Config{
		Endpoint: a.Endpoint, Region: a.Region, Bucket: a.Bucket, PathStyle: a.PathStyle, Tags: a.ObjectTags, Clock: clk,
		Credentials: s3.Credentials{AccessKey: key, SecretKey: secret}, Backoff: backoff,
	})
}

// backoff replaces the first pause between tries in tests.
var backoff time.Duration

// Day uploads types of a frozen day, then the manifest, and then marks them
// as archived. The manifest keeps the types that were uploaded before, from
// what the storage remembers of them. Errors carry AZ-1213.
func (u *Uploader) Day(ctx context.Context, m storage.Maintainer, d storage.Date, types []storage.DayType) (size storage.DaySize, err error) {
	size.Rows = new(int64)
	if err := u.day(ctx, m, d, types, &size); err != nil {
		return size, errcode.Wrap(errcode.StorageArchiveFailed, err, d)
	}
	return size, nil
}

func (u *Uploader) day(ctx context.Context, m storage.Maintainer, d storage.Date, types []storage.DayType, size *storage.DaySize) error {
	if err := u.cleanSpool(); err != nil {
		return err
	}
	days, err := m.Days(ctx)
	if err != nil {
		return err
	}
	man := Manifest{V: Version, Day: d.String(), CreatedAt: u.clock.Now().UTC().Truncate(time.Second), Aztarn: storage.BinaryVersion(), Schema: calldetail.Schema, Types: map[string]Entry{}}
	frozen := map[storage.DayType]*int64{}
	for i := range days {
		x := &days[i]
		if x.Day != d {
			continue
		}
		frozen[x.Type] = x.Rows
		if x.ArchivedAt != nil && len(x.Entry) > 0 {
			if err := json.Unmarshal(x.Entry, &man.Types); err != nil {
				return fmt.Errorf("the stored entry of %s: %w", x.Type, err)
			}
		}
	}
	done := map[storage.DayType]map[string]Entry{}
	for _, t := range types {
		var rows int64
		entries := map[string]Entry{}
		for _, table := range storage.TablesOf(t) {
			e, n, err := u.table(ctx, m, table, d)
			if err != nil {
				return fmt.Errorf("%s: %w", table.Name, err)
			}
			entries[table.Name], man.Types[table.Name] = e, e
			rows += e.Rows
			size.Bytes += n
		}
		if n := frozen[t]; n != nil && *n != rows {
			return fmt.Errorf("%s: %d rows were read, %d are stored", t, rows, *n)
		}
		*size.Rows += rows
		done[t] = entries
	}
	if err := u.sendSchema(ctx); err != nil {
		return err
	}
	b, err := json.MarshalIndent(man, "", " ")
	if err != nil {
		return err
	}
	if err := u.c.Put(ctx, u.prefix+manifestKey(d), append(b, '\n'), "application/json"); err != nil {
		return err
	}
	for _, t := range types {
		entry, err := json.Marshal(done[t])
		if err != nil {
			return err
		}
		if err := m.MarkArchived(ctx, t, d, typeChecksum(t, done[t]), entry); err != nil {
			return err
		}
	}
	return nil
}

// sendSchema stores the Protobuf schema of the details once in the life of
// an uploader. It is the same with every upload: a bucket that refuses to
// overwrite it has it.
func (u *Uploader) sendSchema(ctx context.Context) error {
	if u.schema {
		return nil
	}
	err := u.c.Put(ctx, u.prefix+schemaKey, callv1.Source, "text/plain; charset=utf-8")
	if e, ok := errors.AsType[*s3.Error](err); err != nil && !(ok && e.Refused()) {
		return err
	}
	u.schema = true
	return nil
}

// table uploads the files of a table and returns its entry and their size.
func (u *Uploader) table(ctx context.Context, m storage.Maintainer, t *storage.DayTable, d storage.Date) (e Entry, bytes int64, err error) {
	e.Files = []File{}
	sum := newContent()
	var w *writer
	var to sink
	defer func() {
		if to != nil {
			to.Abort()
		}
	}()
	end := func() error {
		if err := errors.Join(w.close(), to.Close()); err != nil {
			return err
		}
		h := to.Sum()
		e.Files = append(e.Files, File{Key: fileKey(t.Name, d, len(e.Files)), Bytes: to.Size(), Rows: w.rows, SHA256: hex.EncodeToString(h[:])})
		e.Rows += w.rows
		bytes += to.Size()
		if u.Uploaded != nil {
			u.Uploaded(to.Size())
		}
		w, to = nil, nil
		return nil
	}
	err = m.ReadDay(ctx, t, d, true, func(row []any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if w != nil && !w.room(u.maxFile) {
			if err := end(); err != nil {
				return err
			}
		}
		if w == nil {
			if len(e.Files) == maxFiles {
				return fmt.Errorf("more than %d files", maxFiles)
			}
			if to, err = u.sink(ctx, u.prefix+fileKey(t.Name, d, len(e.Files))); err != nil {
				return err
			}
			w = newWriter(to, t, u.compression, u.maxGroup)
		}
		if t.Sort == "" { // the rows come in the order of the key
			if err := sum.add(row); err != nil {
				return err
			}
		}
		return w.write(row)
	})
	if err == nil && w != nil {
		err = end()
	}
	if err == nil && t.Sort != "" {
		err = m.ReadDay(ctx, t, d, false, sum.add)
	}
	if err != nil {
		return e, 0, err
	}
	if sum.rows != e.Rows {
		return e, 0, fmt.Errorf("the day changed while it was read: %d and %d rows", e.Rows, sum.rows)
	}
	h := sum.sum()
	e.Content = hex.EncodeToString(h[:])
	return e, bytes, nil
}

// sink stores a file when it is closed.
type sink interface {
	io.WriteCloser
	Abort()
	Size() int64
	Sum() [32]byte
}

func (u *Uploader) sink(ctx context.Context, key string) (sink, error) {
	up := u.c.Upload(ctx, key, "application/vnd.apache.parquet")
	if u.spool == "" {
		return up, nil
	}
	f, err := os.CreateTemp(u.spool, spoolName+"*") // mode 0600
	if err != nil {
		return nil, err
	}
	return &spooled{Upload: up, f: f}, nil
}

const spoolName = ".aztarn-archive-"

// cleanSpool deletes the files of a run that was killed: only one runs.
func (u *Uploader) cleanSpool() error {
	if u.spool == "" {
		return nil
	}
	if err := os.MkdirAll(u.spool, 0o700); err != nil {
		return err
	}
	return removeAll(u.spool, spoolName)
}

func removeAll(dir, prefix string) (err error) {
	old, _ := filepath.Glob(filepath.Join(dir, prefix+"*")) // the pattern is valid
	for _, p := range old {
		err = errors.Join(err, os.RemoveAll(p))
	}
	return err
}

// spooled writes a file to the disk first, so the day is read as fast as
// the disk allows and not the network.
type spooled struct {
	*s3.Upload
	f *os.File
}

func (s *spooled) Write(b []byte) (int, error) { return s.f.Write(b) }

func (s *spooled) Close() error {
	_, err := s.f.Seek(0, io.SeekStart)
	if err == nil {
		_, err = io.Copy(s.Upload, s.f)
	}
	if err == nil {
		err = s.Upload.Close()
	}
	return errors.Join(err, s.remove())
}

func (s *spooled) remove() error {
	if s.f == nil {
		return nil
	}
	name := s.f.Name()
	err := errors.Join(s.f.Close(), os.Remove(name))
	s.f = nil
	return err
}

func (s *spooled) Abort() {
	s.Upload.Abort()
	_ = s.remove() // the next run tries again
}
