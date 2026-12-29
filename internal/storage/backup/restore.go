// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/filelock"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

// Archive is a verified backup.
type Archive struct {
	Header  Header
	Entries []Entry // without the manifest
	Config  []byte  // the configuration file

	secrets map[string][]byte // by configuration key
	r       io.ReadSeeker
	ids     []age.Identity
}

// Bytes is the size of the content.
func (a *Archive) Bytes() (n int64) {
	for i := range a.Entries {
		n += a.Entries[i].Size
	}
	return n
}

// Verify reads a whole backup and compares it with its manifest. Nothing is
// written. The errors are AZ-1242 for a file that is damaged, incomplete or
// needs another key, and AZ-1243 for one of a newer version.
func Verify(ctx context.Context, r io.ReadSeeker, ids []age.Identity) (*Archive, error) {
	z, err := open(r, ids)
	if err != nil {
		return nil, code(err)
	}
	defer z.Close()
	a, err := verify(ctx, z)
	if err != nil {
		return nil, code(err)
	}
	a.r, a.ids = r, ids
	return a, nil
}

func code(err error) error {
	if errors.Is(err, ErrDamaged) || errors.Is(err, ErrKey) {
		return errcode.Wrap(errcode.StorageBackupDamaged, err)
	}
	return err
}

func verify(ctx context.Context, r io.Reader) (*Archive, error) {
	a := &Archive{secrets: map[string][]byte{}}
	e := newEntries(r)
	var m manifest
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := e.next(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		var err error
		switch {
		case e.name == headerName:
			if err = readJSON(e, &a.Header); err == nil {
				err = a.Header.check()
			}
		case e.name == manifestName:
			err = readJSON(e, &m)
		case e.name == configName:
			a.Config, err = io.ReadAll(e)
		case strings.HasPrefix(e.name, secretsPrefix):
			if len(a.secrets) == maxSecrets {
				return nil, damaged("more than %d secrets", maxSecrets)
			}
			a.secrets[strings.TrimPrefix(e.name, secretsPrefix)], err = io.ReadAll(e)
		default:
			_, err = io.Copy(io.Discard, e)
		}
		if err != nil {
			return nil, err
		}
		if e.name != manifestName {
			a.Entries = append(a.Entries, Entry{Part: storage.Part{Name: e.name, Size: e.size}, SHA256: e.hash()})
		}
	}
	if len(m.Entries) != len(a.Entries) {
		return nil, damaged("%d entries, %d in the manifest", len(a.Entries), len(m.Entries))
	}
	for i := range m.Entries {
		got, want := &a.Entries[i], &m.Entries[i]
		if got.Name != want.Name || got.Size != want.Size || got.SHA256 != want.SHA256 {
			return nil, damaged("%s differs from the manifest", got.Name)
		}
		*got = *want // with rows and columns
	}
	if a.Config == nil {
		return nil, damaged("it has no configuration")
	}
	return a, nil
}

func readJSON(r io.Reader, v any) error {
	b, err := io.ReadAll(r) // limited by limitOf
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return damaged("%v", err)
	}
	return nil
}

func (h *Header) check() error {
	known := 0
	switch h.Engine {
	case config.BackendPostgres:
		known = postgres.KnownSchema()
	case config.BackendSQLite:
		known = sqlite.KnownSchema()
	case config.BackendMemory:
	default:
		return damaged("unknown storage %q", h.Engine)
	}
	switch {
	case h.Format < 1 || h.Schema < 0 || (h.Schema == 0) != (h.Engine == config.BackendMemory):
		return damaged("header with format %d and schema version %d", h.Format, h.Schema)
	case h.Format > Version || h.Schema > known:
		return errcode.New(errcode.StorageBackupNewer, h.Schema, known)
	}
	return nil
}

// Env returns e with the credential files that the backup has and this host
// does not: c names them.
func (a *Archive) Env(e config.Env, c *config.Config) config.Env {
	files := map[string][]byte{}
	for _, f := range keyFiles(c) {
		if b, ok := a.secrets[f.Key]; ok {
			if _, err := os.Stat(f.Path); errors.Is(err, fs.ErrNotExist) {
				files[f.Path] = b
			}
		}
	}
	out := e
	out.ReadFile = func(p string) ([]byte, error) {
		if b, ok := files[p]; ok {
			return b, nil
		}
		return e.ReadFile(p)
	}
	if e.FileMode != nil {
		out.FileMode = func(p string) (fs.FileMode, error) {
			if _, ok := files[p]; ok {
				return 0o600, nil
			}
			return e.FileMode(p)
		}
	}
	return out
}

// Target is where a backup is restored.
type Target struct {
	Config     *config.Config
	ConfigPath string
	Env        config.Env // Archive.Env
	Replace    bool       // replace what is there
	Actor      state.Actor
	Clock      clock.Clock

	a  *Archive
	db storage.Restorer
}

// Result tells what a restore did beside loading the data.
type Result struct {
	// ConfigCopy is where the configuration of the backup went because this
	// host has another one, which stays in use.
	ConfigCopy string
	// Missing are the files that the configuration names and that do not
	// exist on this host.
	Missing []KeyFile
	// AuditKept is where the audit files that were there before went.
	AuditKept string
	// AccessKept is where the access record that was there before went.
	AccessKept string
	// TokensValid are the API tokens of the backup that can be used now, and
	// TokensRevoked those that were revoked here since and stay so.
	// TokensRenewed keep the newer secret that they have here, and
	// TokensExpired need a renewal because this server did not know them.
	TokensValid, TokensRevoked, TokensRenewed, TokensExpired []access.Token
	// AccountsDisabled and AccountsDeleted are names of the backup that stay
	// so, because they were disabled or deleted here since.
	AccountsDisabled, AccountsDeleted []string
	// AlertsEnded are how many alerts of the backup fired then.
	AlertsEnded int
}

// ErrEngine tells that a backup is of another kind of storage.
var ErrEngine = errors.New("the backup is of another kind of storage")

// Open connects to the target and takes its locks, so that no collector runs
// meanwhile (AZ-1204). Nothing is changed.
func (t *Target) Open(ctx context.Context, a *Archive) error {
	if t.Clock == nil {
		t.Clock = clock.Real()
	}
	t.a = a
	if a.Header.Engine != t.Config.Storage.Backend {
		return fmt.Errorf("%w: %s, and the configuration has %s", ErrEngine, a.Header.Engine, t.Config.Storage.Backend)
	}
	if c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", t.Config.Admin.Socket); err == nil {
		_ = c.Close()
		return errcode.New(errcode.StorageOtherWriter)
	}
	get := func() *config.Config { return t.Config }
	switch t.Config.Storage.Backend {
	case config.BackendPostgres:
		r, err := postgres.OpenRestorer(ctx, postgres.FromConfig(get, t.Env, t.Clock, metrics.New()))
		if err != nil {
			return err
		}
		t.db = r
	case config.BackendSQLite:
		r, err := sqlite.OpenRestorer(ctx, sqlite.FromConfig(get, t.Clock, metrics.New()))
		if err != nil {
			return err
		}
		t.db = r
	}
	return nil
}

// Close releases the target.
func (t *Target) Close() error {
	if t.db == nil {
		return nil
	}
	return t.db.Close()
}

// Empty reports that the target holds neither state nor stored data.
func (t *Target) Empty(ctx context.Context) (bool, error) {
	l, err := t.state()
	if err != nil || len(l) > 0 {
		return false, err
	}
	if t.db == nil {
		return true, nil
	}
	return t.db.Empty(ctx)
}

// state lists what a restore replaces in the state directory.
func (t *Target) state() (out []string, err error) {
	list, err := os.ReadDir(t.Config.State.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, e := range list {
		p := filepath.Join(t.Config.State.Dir, e.Name())
		data := t.Config.Storage.Backend == config.BackendSQLite && inside(t.Config.Storage.SQLite.Dir, p)
		if !data && !strings.HasPrefix(e.Name(), tempPrefix) {
			out = append(out, e.Name())
		}
	}
	return out, err
}

const stagingName = tempPrefix + "restore"

// Restore replaces the target with the backup. Before anything changes it
// adds a record to the audit files: to those of the target and to the
// restored ones, whose chain goes on with it (R-20).
func (t *Target) Restore(ctx context.Context) (res *Result, err error) {
	empty, err := t.Empty(ctx)
	if err != nil {
		return nil, err
	}
	if !empty && !t.Replace {
		return nil, errcode.New(errcode.StorageTargetNotEmpty)
	}
	start := t.Clock.Now()
	z, err := open(t.a.r, t.a.ids)
	if err != nil {
		return nil, code(err)
	}
	defer z.Close()
	src := &source{e: newEntries(z), want: t.a.Entries}

	dir := t.Config.State.Dir
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := errors.Join(os.MkdirAll(dir, 0o700), filelock.MatchOwner(dir)); err != nil {
			return nil, err
		}
	}
	staging := filepath.Join(dir, stagingName)
	if err := os.RemoveAll(staging); err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()
	if err := os.Mkdir(staging, 0o700); err != nil {
		return nil, err
	}
	p, body, err := t.stageState(src, staging)
	if err != nil {
		return nil, code(err)
	}
	res = &Result{}
	if err := t.tokens(staging, start, res); err != nil {
		return nil, err
	}
	if err := t.accounts(staging, start, res); err != nil {
		return nil, err
	}
	if err := t.alerts(staging, start, res); err != nil {
		return nil, err
	}
	if err := t.audit(staging, start); err != nil {
		return nil, err
	}

	if t.db != nil {
		first := true
		load := storage.Load{Schema: t.a.Header.Schema, Calls: t.a.Header.Options.Calls, Next: func() (*storage.Part, io.Reader, error) {
			if first {
				first = false
				if p == nil {
					return nil, nil, io.EOF
				}
				return p, body, nil
			}
			return src.next()
		}}
		for i := range t.a.Entries {
			if e := &t.a.Entries[i]; strings.HasPrefix(e.Name, opsPrefix) || strings.HasPrefix(e.Name, callsPrefix) {
				load.Bytes += e.Size
			}
		}
		if err := t.db.Load(ctx, load); err != nil {
			return nil, code(err)
		}
	}
	if err := t.replaceState(staging, start, res); err != nil {
		return nil, err
	}
	if err := t.files(res); err != nil {
		return nil, err
	}
	if t.db != nil {
		n := t.a.Bytes()
		if err := t.db.RecordJob(ctx, storage.Job{Kind: storage.JobRestore, StartedAt: start, EndedAt: t.Clock.Now(), Result: storage.JobOK, Bytes: &n}); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// source reads the verified entries again and compares each one: the file
// could have changed since.
type source struct {
	e    *entries
	want []Entry
	i    int
}

func (s *source) next() (*storage.Part, io.Reader, error) {
	if s.i == len(s.want) {
		return nil, nil, io.EOF
	}
	if err := s.e.next(); err != nil {
		return nil, nil, err
	}
	w := &s.want[s.i]
	s.i++
	if s.e.name != w.Name || s.e.size != w.Size {
		return nil, nil, damaged("%s changed since it was verified", w.Name)
	}
	return &w.Part, &checked{s.e, w}, nil
}

// checked reports a changed entry at its end.
type checked struct {
	e *entries
	w *Entry
}

func (c *checked) Read(b []byte) (int, error) {
	n, err := c.e.Read(b)
	if errors.Is(err, io.EOF) && c.e.hash() != c.w.SHA256 {
		err = damaged("%s changed since it was verified", c.w.Name)
	}
	return n, err
}

// stageState writes the files of the state to a directory of their own and
// returns the first part of the stored data; nil without one.
func (t *Target) stageState(src *source, dir string) (*storage.Part, io.Reader, error) {
	for {
		p, body, err := src.next()
		if errors.Is(err, io.EOF) {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		name, ok := strings.CutPrefix(p.Name, statePrefix)
		switch {
		case ok:
			path := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return nil, nil, err
			}
			f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return nil, nil, err
			}
			_, err = io.Copy(f, body)
			if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
				return nil, nil, err
			}
		case strings.HasPrefix(p.Name, opsPrefix) || strings.HasPrefix(p.Name, callsPrefix):
			return p, body, nil
		default: // read before
			if _, err := io.Copy(io.Discard, body); err != nil {
				return nil, nil, err
			}
		}
	}
}

// tokens joins the API tokens of the backup with what is known of them here
// (004 FR-036, 005 FR-032). Without that nothing is restored.
func (t *Target) tokens(staging string, at time.Time, res *Result) error {
	here, backup, err := t.both(staging, state.FileAPITokens)
	if err != nil {
		return err
	}
	m, err := access.MergeRestored(here, backup, at)
	if err != nil {
		return err
	}
	res.TokensValid, res.TokensRevoked, res.TokensRenewed, res.TokensExpired = m.Valid, m.StillRevoked, m.KeptNewer, m.Expired
	return joined(staging, state.FileAPITokens, m.File)
}

// accounts joins the people of the backup with what is known of them here
// (008 FR-029). Without that nothing is restored.
func (t *Target) accounts(staging string, at time.Time, res *Result) error {
	here, backup, err := t.both(staging, state.FileAccounts)
	if err != nil {
		return err
	}
	m, err := accounts.MergeRestored(here, backup, at)
	if err != nil {
		return err
	}
	res.AccountsDisabled, res.AccountsDeleted = m.Disabled, m.Deleted
	return joined(staging, state.FileAccounts, m.File)
}

// alerts ends those of the backup: nobody hears of the past (009 FR-028).
func (t *Target) alerts(staging string, at time.Time, res *Result) error {
	name := filepath.Join(alerts.Directory, alerts.FileState)
	b, err := os.ReadFile(filepath.Join(staging, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if b, res.AlertsEnded, err = alerts.EndAll(b, at); err != nil {
		return err
	}
	return joined(staging, name, b)
}

// both reads a file of the state as it is here and in the backup; nil is one
// that does not exist.
func (t *Target) both(staging, name string) (here, backup []byte, err error) {
	var files [2][]byte
	for i, dir := range []string{t.Config.State.Dir, staging} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, err
		}
		if err == nil {
			files[i] = append([]byte{}, b...) // not nil when it is empty
		}
	}
	return files[0], files[1], nil
}

// joined writes a file that was joined in place of the one of the backup.
func joined(staging, name string, content []byte) error {
	path := filepath.Join(staging, name)
	if content == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	return errors.Join(err, f.Sync(), f.Close())
}

// audit records the restore in the files that are replaced and in those of
// the backup. Without both records nothing is restored (FR-033).
func (t *Target) audit(staging string, at time.Time) error {
	rec := admin.Record{
		At: at, Actor: t.Actor, Action: admin.ActionStorageRestore,
		Target: t.a.Header.Engine + " " + t.a.Header.CreatedAt.Format(time.RFC3339), Result: admin.ResultOK,
	}
	dirs := []string{staging}
	if _, err := os.Stat(filepath.Join(t.Config.State.Dir, admin.AuditDir)); err == nil {
		dirs = []string{t.Config.State.Dir, staging}
	}
	for _, dir := range dirs {
		s, err := admin.OpenAudit(dir)
		if err != nil {
			return errcode.Wrap(errcode.CollectorAuditUnwritable, err, err.Error())
		}
		if err := s.Write(rec); err != nil {
			return err
		}
	}
	return nil
}

// Names of the records that a restore sets aside, with its time.
const (
	keptAudit  = admin.AuditDir + "-replaced-"
	keptAccess = accesslog.Dir + "-replaced-"
)

// aside gives a directory another name, which it returns.
func aside(dir, name, prefix string, at time.Time) (string, error) {
	base := filepath.Join(dir, prefix+at.UTC().Format("20060102-150405"))
	to := base
	for i := 2; ; i++ {
		if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
			return to, os.Rename(filepath.Join(dir, name), to)
		} else if err != nil {
			return "", err
		}
		to = fmt.Sprintf("%s-%d", base, i)
	}
}

// replaceState moves the staged files in. The audit files and the access
// record that were there stay under another name.
func (t *Target) replaceState(staging string, at time.Time, res *Result) error {
	dir := t.Config.State.Dir
	old, err := t.state()
	if err != nil {
		return err
	}
	// First the tokens and accounts, over the files that are there: an
	// interrupted restore never leaves the host without the revocations that
	// it knew.
	for _, name := range []string{state.FileAPITokens, state.FileAccounts} {
		if err := os.Rename(filepath.Join(staging, name), filepath.Join(dir, name)); err == nil {
			old = slices.DeleteFunc(old, func(n string) bool { return n == name })
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for _, name := range old {
		p := filepath.Join(dir, name)
		switch {
		case name == admin.AuditDir:
			res.AuditKept, err = aside(dir, name, keptAudit, at)
		case name == accesslog.Dir:
			res.AccessKept, err = aside(dir, name, keptAccess, at)
		case setAside(name):
		default:
			err = os.RemoveAll(p)
		}
		if err != nil {
			return err
		}
	}
	list, err := os.ReadDir(staging)
	if err != nil {
		return err
	}
	for _, e := range list {
		p := filepath.Join(dir, e.Name())
		if err := errors.Join(os.RemoveAll(p), os.Rename(filepath.Join(staging, e.Name()), p)); err != nil {
			return err
		}
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		if d.IsDir() && t.Config.Storage.Backend == config.BackendSQLite && inside(p, t.Config.Storage.SQLite.Dir) {
			return fs.SkipDir
		}
		return filelock.MatchOwner(p)
	})
}

// files writes the configuration and the credential files that are missing.
// Files that exist stay: they are the choice of this host.
func (t *Target) files(res *Result) error {
	for _, f := range keyFiles(t.Config) {
		if _, err := os.Stat(f.Path); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		b, ok := t.a.secrets[f.Key]
		if !ok {
			res.Missing = append(res.Missing, f)
			continue
		}
		if err := writeNew(f.Path, b); err != nil {
			return err
		}
	}
	have, err := os.ReadFile(t.ConfigPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return writeNew(t.ConfigPath, t.a.Config)
	case err != nil:
		return err
	case string(have) == string(t.a.Config):
		return nil
	}
	res.ConfigCopy = t.ConfigPath + ".from-backup"
	if err := os.Remove(res.ConfigCopy); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return writeNew(res.ConfigCopy, t.a.Config)
}

func writeNew(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Sync(), f.Close(), filelock.MatchOwner(path))
}
