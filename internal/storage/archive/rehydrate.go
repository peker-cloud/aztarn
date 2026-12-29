// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/s3"
)

// Downloader reads archived days with the read credentials, which only
// rehydration uses.
type Downloader struct {
	c      *s3.Client
	prefix string
}

// ErrNoReadCredentials tells that the configuration has no read credentials.
var ErrNoReadCredentials = errors.New("no read credentials are configured (storage.archive.read_access_key_* and read_secret_key_*)")

// NewDownloader returns a downloader. The archive need not be enabled: a day
// can be read back after it was turned off.
func NewDownloader(cfg *config.Config, env config.Env, clk clock.Clock) (*Downloader, error) {
	a := &cfg.Storage.Archive
	if a.ReadAccessKeyEnv+a.ReadAccessKeyFile == "" || a.ReadSecretKeyEnv+a.ReadSecretKeyFile == "" || a.Endpoint == "" || a.Bucket == "" {
		return nil, ErrNoReadCredentials
	}
	c, err := newClient(cfg, env, clk, a.ReadAccessKeyEnv, a.ReadAccessKeyFile, a.ReadSecretKeyEnv, a.ReadSecretKeyFile)
	if err != nil {
		return nil, err
	}
	return &Downloader{c: c, prefix: prefixOf(a.Prefix)}, nil
}

// Rehydration brings one day back.
type Rehydration struct {
	Day   storage.Date
	Types []storage.DayType // nil for every archived type
	TTL   time.Duration
	Store storage.Rehydrator
	From  *Downloader
	// TempDir gets one downloaded file at a time.
	TempDir string
	Limits  storage.DiskLimits
	// Free returns the space of the volume of the storage; nil when it is not
	// known.
	Free  func() (storage.Volume, error)
	Clock clock.Clock
}

// Rehydrated is the result.
type Rehydrated struct {
	Types     []storage.Rehydrated
	Stored    []storage.DayType // types that did not have to be loaded
	Missing   []storage.DayType // types that were asked for and are not archived
	ExpiresAt time.Time
	Bytes     int64 // downloaded
}

// Run loads the day. Nothing of it can be read before every check has
// passed (FR-020). Errors carry AZ-1230 to AZ-1232.
func (r *Rehydration) Run(ctx context.Context) (*Rehydrated, error) {
	start := r.Clock.Now()
	res, err := r.run(ctx)
	if res != nil && len(res.Types) == 0 && err == nil {
		return res, nil
	}
	j := storage.Job{Kind: storage.JobRehydrate, Day: r.Day, StartedAt: start, EndedAt: r.Clock.Now(), Result: storage.JobOK}
	if err != nil {
		j.Result, j.Code = storage.JobFailed, errcode.StorageStepFailed.ID()
		if e, ok := errors.AsType[*errcode.Error](err); ok {
			j.Code = e.Code.ID()
		}
	} else {
		j.Rows, j.Bytes = new(int64), &res.Bytes
		for i := range res.Types {
			*j.Rows += res.Types[i].Rows
		}
	}
	if ctx.Err() == nil && !errors.Is(err, storage.ErrUnavailable) {
		if rerr := r.Store.RecordJob(ctx, j); rerr != nil && err == nil {
			return res, rerr
		}
	}
	return res, err
}

func (r *Rehydration) run(ctx context.Context) (*Rehydrated, error) {
	days, err := r.Store.Days(ctx)
	if err != nil {
		return nil, err
	}
	stored := map[storage.DayType]*storage.Day{}
	for i := range days {
		if d := &days[i]; d.Day == r.Day {
			stored[d.Type] = d
		}
	}
	m, err := r.From.manifest(ctx, r.Day)
	if err != nil {
		return nil, err
	}
	res := &Rehydrated{ExpiresAt: r.Clock.Now().Add(r.TTL).UTC().Truncate(time.Second)}
	archived := typesOf(m)
	var load []storage.DayType
	for _, t := range storage.DayTypes {
		_, ok := archived[t]
		switch d := stored[t]; {
		case r.Types != nil && !slices.Contains(r.Types, t) || !ok && r.Types == nil:
		case d != nil && d.State != storage.DayDropped:
			res.Stored = append(res.Stored, t)
		case !ok:
			res.Missing = append(res.Missing, t)
		default:
			// The storage remembers what it uploaded.
			if d != nil && len(d.Checksum) > 0 {
				if sum := typeChecksum(t, archived[t]); [32]byte(d.Checksum) != sum {
					return nil, errcode.Wrap(errcode.StorageArchiveMismatch, fmt.Errorf("%s is not what was uploaded", t), manifestKey(r.Day))
				}
			}
			load = append(load, t)
		}
	}
	if len(load) == 0 {
		if len(res.Stored) == 0 {
			return nil, errcode.Wrap(errcode.StorageNotArchived, errors.New("the manifest has none of the types"), r.Day)
		}
		return res, nil
	}
	if err := r.space(ctx, load, archived, stored); err != nil {
		return nil, err
	}
	for _, t := range load {
		x := storage.Rehydrated{Type: t, ArchivedAt: m.CreatedAt, Checksum: typeChecksum(t, archived[t]), ExpiresAt: res.ExpiresAt}
		if x.Entry, err = json.Marshal(archived[t]); err != nil {
			return nil, err
		}
		for _, table := range storage.TablesOf(t) {
			e := archived[t][table.Name]
			if err := r.table(ctx, table, &e, &x); err != nil {
				return nil, err
			}
			x.Rows += e.Rows
			for _, f := range e.Files {
				res.Bytes += f.Bytes
			}
		}
		res.Types = append(res.Types, x)
	}
	return res, r.Store.Attach(ctx, res.Types)
}

// Sizes of a day that this storage never had: a table with its indexes
// against its compressed files. The details stay compressed.
const (
	tableGrowth  = 6
	detailGrowth = 1.5
)

// space refuses a day that would take the storage to its limits (AZ-1232).
func (r *Rehydration) space(ctx context.Context, load []storage.DayType, archived map[storage.DayType]map[string]Entry, stored map[storage.DayType]*storage.Day) error {
	var need, largest int64
	for _, t := range load {
		var files int64
		for _, e := range archived[t] {
			for _, f := range e.Files {
				files += f.Bytes
				largest = max(largest, f.Bytes)
			}
		}
		growth := float64(tableGrowth)
		if t == storage.TypeDetail || t == storage.TypeNonInviteTx {
			growth = detailGrowth
		}
		n := int64(float64(files) * growth)
		if d := stored[t]; d != nil && d.Bytes != nil { // the size that it had
			n = max(files, *d.Bytes)
		}
		need += n
	}
	refuse := func(cause error) error {
		return errcode.Wrap(errcode.StorageNoSpace, cause, r.Day, fmt.Sprintf("%d MiB", max(need>>20, 1)))
	}
	if r.Free != nil {
		v, err := r.Free()
		if err != nil {
			return err
		}
		left := float64(v.Free) - float64(need+largest)
		if v.Total > 0 && 100*left/float64(v.Total) < float64(r.Limits.MinFreePct) {
			return refuse(fmt.Errorf("%d MiB are free, and %d%% stay free", v.Free>>20, r.Limits.MinFreePct))
		}
	}
	if r.Limits.MaxBytes > 0 {
		sizes, err := r.Store.Measure(ctx)
		if err != nil {
			return err
		}
		var have int64
		for _, n := range sizes {
			have += n
		}
		if have+need > r.Limits.MaxBytes {
			return refuse(fmt.Errorf("%d MiB are stored, and the limit is %d MiB", have>>20, r.Limits.MaxBytes>>20))
		}
	}
	return nil
}

// table loads a table and compares what the storage then has with the
// manifest.
func (r *Rehydration) table(ctx context.Context, t *storage.DayTable, e *Entry, x *storage.Rehydrated) error {
	in := &source{r: r, ctx: ctx, t: t, files: e.Files}
	defer in.close()
	if err := r.Store.Load(ctx, t, in.next); err != nil {
		return err
	}
	start := slices.IndexFunc(t.Columns, func(c storage.Column) bool { return c.Name == t.Sort })
	// A file of an earlier version lacks the columns that came later, and so
	// does its checksum.
	type version struct {
		had   int // columns
		sum   *content
		added bool // a row has something in the columns that came later
	}
	versions := []*version{{had: len(t.Columns), sum: newContent()}}
	for _, old := range t.Older() {
		versions = append(versions, &version{had: len(old.Columns), sum: newContent()})
	}
	err := r.Store.Read(ctx, t, func(row []any) error {
		if start >= 0 {
			if us, ok := row[start].(int64); ok {
				at := time.UnixMicro(us).UTC()
				if x.Starts == nil {
					x.Starts = &[2]time.Time{at, at}
				}
				if at.Before(x.Starts[0]) {
					x.Starts[0] = at
				}
				if at.After(x.Starts[1]) {
					x.Starts[1] = at
				}
			}
		}
		for _, v := range versions {
			v.added = v.added || slices.ContainsFunc(row[v.had:], func(v any) bool { return v != nil })
			if err := v.sum.add(row[:v.had]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	is := func(v *version) bool {
		s := v.sum.sum()
		return !v.added && hex.EncodeToString(s[:]) == e.Content
	}
	if versions[0].sum.rows != e.Rows || !slices.ContainsFunc(versions, is) {
		return errcode.Wrap(errcode.StorageArchiveMismatch, errors.New("the content checksum of the rows differs"), root+t.Name+"/day="+r.Day.String())
	}
	return nil
}

// source gives the rows of the files of a table.
type source struct {
	r     *Rehydration
	ctx   context.Context
	t     *storage.DayTable
	files []File
	f     *os.File
	rows  func() ([]any, error)
	done  func()
	n     int64
}

func (s *source) next() ([]any, error) {
	for {
		if s.f == nil {
			if len(s.files) == 0 {
				return nil, nil
			}
			if err := s.open(); err != nil {
				return nil, err
			}
		}
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}
		row, err := s.rows()
		if err != nil {
			return nil, errcode.Wrap(errcode.StorageArchiveMismatch, err, s.files[0].Key)
		}
		if row != nil {
			s.n++
			return row, nil
		}
		if s.n != s.files[0].Rows {
			return nil, errcode.Wrap(errcode.StorageArchiveMismatch, fmt.Errorf("%d rows", s.n), s.files[0].Key)
		}
		s.close()
		s.files = s.files[1:]
	}
}

func (s *source) open() (err error) {
	x := &s.files[0]
	if s.f, err = os.CreateTemp(s.r.TempDir, spoolName+"*"); err != nil { // mode 0600
		return err
	}
	if err := s.r.From.file(s.ctx, x, s.f); err != nil {
		return err
	}
	s.n = 0
	if s.rows, s.done, err = openRows(s.f, x.Bytes, s.t); err != nil {
		return errcode.Wrap(errcode.StorageArchiveMismatch, err, x.Key)
	}
	return nil
}

func (s *source) close() {
	if s.done != nil {
		s.done()
		s.done = nil
	}
	if s.f != nil {
		name := s.f.Name()
		_ = s.f.Close()
		_ = os.Remove(name) // the directory is deleted later too
		s.f = nil
	}
}

// manifest reads the manifest of a day (AZ-1230 without one). Without the
// right to list, S3 answers "denied" for an object that does not exist.
func (d *Downloader) manifest(ctx context.Context, day storage.Date) (*Manifest, error) {
	key := manifestKey(day)
	var b []byte
	err := again(ctx, func() error {
		body, _, err := d.c.Get(ctx, d.prefix+key)
		if err != nil {
			return err
		}
		defer body.Close()
		b, err = io.ReadAll(io.LimitReader(body, maxManifest+1))
		return err
	})
	if e, ok := errors.AsType[*s3.Error](err); ok && e.Refused() {
		return nil, errcode.Wrap(errcode.StorageNotArchived, err, day)
	}
	if err != nil {
		return nil, err
	}
	m, err := parseManifest(b, day)
	if err != nil {
		return nil, errcode.Wrap(errcode.StorageArchiveMismatch, err, key)
	}
	return m, nil
}

// file downloads a file and checks its size and checksum (AZ-1231).
func (d *Downloader) file(ctx context.Context, f *File, to *os.File) error {
	var n int64
	h := sha256.New()
	err := again(ctx, func() error {
		body, size, err := d.c.Get(ctx, d.prefix+f.Key)
		if err != nil {
			return err
		}
		defer body.Close()
		if size >= 0 && size != f.Bytes {
			n = size
			return nil
		}
		if _, err := to.Seek(0, io.SeekStart); err != nil {
			return err
		}
		h.Reset()
		// One byte more than expected tells that the object is longer.
		n, err = io.Copy(io.MultiWriter(to, h), io.LimitReader(body, f.Bytes+1))
		return err
	})
	if e, ok := errors.AsType[*s3.Error](err); ok && e.Refused() {
		return errcode.Wrap(errcode.StorageArchiveMismatch, err, f.Key)
	}
	if err != nil {
		return err
	}
	if n != f.Bytes {
		return errcode.Wrap(errcode.StorageArchiveMismatch, fmt.Errorf("%d bytes instead of %d", n, f.Bytes), f.Key)
	}
	if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return errcode.Wrap(errcode.StorageArchiveMismatch, errors.New("the SHA-256 differs"), f.Key)
	}
	return nil
}

// again repeats a download that was cut. The client has already repeated
// requests that had no answer.
func again(ctx context.Context, fn func() error) (err error) {
	for range 3 {
		if err = fn(); err == nil || ctx.Err() != nil {
			return err
		}
		if _, ok := errors.AsType[*s3.Error](err); ok {
			return err
		}
	}
	return err
}

// Temp creates a private directory for downloads in dir and deletes those of
// commands that were killed. The caller holds the lock of maintenance.
func Temp(dir string) (path string, remove func() error, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	const name = ".aztarn-rehydrate-"
	if err := removeAll(dir, name); err != nil {
		return "", nil, err
	}
	if path, err = os.MkdirTemp(dir, name+"*"); err != nil { // mode 0700
		return "", nil, err
	}
	return path, func() error { return os.RemoveAll(path) }, nil
}
