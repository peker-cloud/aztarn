// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/contracttest"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

// store is an open storage of either kind.
type store struct {
	storage.Writer
	storage.Reader
	close func()
}

// host is one installation: a configuration file, a state directory and a
// storage.
type host struct {
	Options
	dir  string
	open func(t *testing.T, days ...storage.Date) *store
	jobs func(t *testing.T) (kinds string) // recorded backups and restores
}

// engine writes the storage section of a new host.
type engine func(t *testing.T, h *host) string

var engines = map[string]engine{"sqlite": func(t *testing.T, h *host) string {
	h.open = func(t *testing.T, days ...storage.Date) *store {
		t.Helper()
		s, err := sqlite.Open(t.Context(), sqlite.FromConfig(func() *config.Config { return h.Config }, clock.Real(), metrics.New()), sqlite.StartOptions{Days: days})
		if err != nil {
			t.Fatal(err)
		}
		return &store{Writer: s, Reader: s, close: func() {
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		}}
	}
	h.jobs = func(t *testing.T) (kinds string) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(h.dir, "state", "data", "ops.db"))
		if err == nil {
			defer db.Close()
			err = db.QueryRowContext(t.Context(), jobsSQL).Scan(&kinds)
		}
		if err != nil {
			t.Fatal(err)
		}
		return kinds
	}
	return fmt.Sprintf("  backend: sqlite\n  sqlite: {dir: %q}\n  disk: {max_bytes: 1GiB, min_free_pct: 1}\n", filepath.Join(h.dir, "state", "data"))
}}

const jobsSQL = "SELECT coalesce(string_agg(kind, ' ' ORDER BY id), '') FROM storage_job WHERE kind IN ('backup', 'restore') AND result = 'ok' AND bytes > 0"

func eachEngine(t *testing.T, run func(t *testing.T, e engine)) {
	for name, e := range engines {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run(t, e)
		})
	}
}

func newHost(t *testing.T, e engine) *host {
	t.Helper()
	h := &host{dir: t.TempDir()}
	h.Env = config.Env{Getenv: func(string) string { return "" }, ReadFile: os.ReadFile, Hostname: func() (string, error) { return "host.example.com", nil }}
	h.ConfigPath = filepath.Join(h.dir, "collector.yaml")
	y := fmt.Sprintf("# host\nstate: {dir: %q}\nadmin: {socket: %q}\nhep:\n  sources:\n    - {name: gw-a, addresses: [192.0.2.0/24], key_file: %q}\nstorage:\n",
		filepath.Join(h.dir, "state"), filepath.Join(h.dir, "c.sock"), filepath.Join(h.dir, "hep.key")) + e(t, h)
	h.put(t, "collector.yaml", y)
	c, err := config.Parse([]byte(y), h.Env)
	if err != nil {
		t.Fatal(err)
	}
	h.Config = c
	return h
}

func (h *host) put(t *testing.T, name, content string) {
	t.Helper()
	p := filepath.Join(h.dir, filepath.FromSlash(name))
	if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o700), os.WriteFile(p, []byte(content), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func (h *host) get(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func today() storage.Date { return storage.DateOf(time.Now()) }

// fill stores batches 0 to n-1 on two days and adds a state directory.
func (h *host) fill(t *testing.T, n int) {
	t.Helper()
	h.put(t, "state/ca/ca.key", "a private key")
	h.put(t, "state/nodes.json", `{"nodes":["edge-a"]}`)
	h.put(t, "state/.tmp-left", "left over")
	h.put(t, "hep.key", "a shared key")
	h.record(t, admin.ActionTokenCreate)
	s := h.open(t, today()-1, today())
	defer s.close()
	for i := range n {
		if err := s.Write(t.Context(), contracttest.Batch(t, i, today()-storage.Date(i%2))); err != nil {
			t.Fatal(err)
		}
	}
}

func (h *host) record(t *testing.T, action string) {
	t.Helper()
	a, err := admin.OpenAudit(filepath.Join(h.dir, "state"))
	if err == nil {
		err = a.Write(admin.Record{At: time.Now(), Actor: state.Actor{User: "operator"}, Action: action, Target: "x", Result: admin.ResultOK})
	}
	if err != nil {
		t.Fatal(err)
	}
}

func (h *host) backup(t *testing.T, change func(*Options)) ([]byte, *Report) {
	t.Helper()
	var b bytes.Buffer
	o := h.Options
	o.Calls = true
	if change != nil {
		change(&o)
	}
	rep, err := Write(t.Context(), &b, o)
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), rep
}

func (h *host) restore(t *testing.T, b []byte, replace bool) (*Result, error) {
	t.Helper()
	a, err := Verify(t.Context(), bytes.NewReader(b), nil)
	if err != nil {
		return nil, err
	}
	target := &Target{Config: h.Config, ConfigPath: h.ConfigPath, Env: a.Env(h.Env, h.Config), Replace: replace, Actor: state.Actor{User: "operator"}}
	defer func() {
		if err := target.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := target.Open(t.Context(), a); err != nil {
		return nil, err
	}
	return target.Restore(t.Context())
}

// calls reads everything back and checks that only whole batches are there:
// each has two calls with their details, one addition and the count 2.
// It returns the calls.
func (h *host) calls(t *testing.T) (out []string) {
	t.Helper()
	s := h.open(t)
	defer s.close()
	from, to := today()-2, today()+1
	q := storage.CallRange{From: from.Time(), To: to.Time(), Limit: storage.MaxList}
	additions := 0
	for {
		p, err := s.ListCalls(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		for i := range p.Rows {
			c := &p.Rows[i]
			got, err := s.ReadCall(t.Context(), storage.CallRef{UUID: c.UUID, Day: c.Day}, access.Everything())
			if err != nil || got.State != storage.StateFound || got.Detail == nil {
				t.Fatalf("%s: %+v %v", c.CallID, got, err)
			}
			additions += len(got.Additions)
			out = append(out, c.CallID)
		}
		if p.Next == nil {
			break
		}
		q.After = p.Next
	}
	if len(out) != 2*additions {
		t.Errorf("%d calls and %d additions", len(out), additions)
	}
	var sum uint64
	a, err := s.ReadAggregates(t.Context(), storage.AggregateRange{Type: storage.TypeMinute, From: from.Time(), To: to.Time(), Limit: storage.MaxList})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range a.Values {
		sum += r.Count
	}
	if a.Next == nil && sum != uint64(additions)*2 {
		t.Errorf("%d counted in %d batches", sum, additions)
	}
	slices.Sort(out)
	return out
}

func entry(t *testing.T, b []byte, name string) (*Archive, *Entry) {
	t.Helper()
	a, err := Verify(t.Context(), bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range a.Entries {
		if a.Entries[i].Name == name {
			return a, &a.Entries[i]
		}
	}
	return a, nil
}

// Requirements: 003/FR-005, 003/FR-023, 004/FR-033, 005/FR-028, 006/FR-041
func TestBackupContents(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		h := newHost(t, e)
		h.fill(t, 3)
		h.put(t, "state/deep/8b6f1c1e-0000-4000-8000-000000000001/matches.jsonl", "{}\n")
		h.put(t, "state/"+state.FileSavedSearches, "[]\n")
		h.put(t, "state/"+state.FilePreferences, "[]\n")
		h.put(t, "state/"+state.FileDefinitions, "{}\n")
		h.put(t, "state/"+state.FileSuppressions, "[]\n")
		b, rep := h.backup(t, nil)
		a, _ := entry(t, b, "")
		if string(a.Config) != h.get(t, "collector.yaml") || a.Header.Format != 1 || a.Header.Schema < 1 || !a.Header.Options.Calls || a.Header.Options.Secrets {
			t.Errorf("header %+v", a.Header)
		}
		var names []string
		var rows int64
		for i := range a.Entries {
			n := a.Entries[i].Name
			names = append(names, n)
			if strings.HasPrefix(n, callsPrefix) {
				rows += a.Entries[i].Rows
			}
			if strings.Contains(n, ".tmp-") || strings.HasPrefix(n, "state/data") || strings.HasPrefix(n, "state/deep") || strings.HasSuffix(n, ".lock") {
				t.Errorf("%s is in the backup", n)
			}
		}
		// 2 calls with details, 1 addition, 2 counts and 1 transaction each.
		if rows != 3*8 {
			t.Errorf("%d rows of calls, want 24", rows)
		}
		ops, day := "ops/storage_day.copy", "calls/call/"+today().String()+".copy"
		if a.Header.Engine == config.BackendSQLite {
			ops, day = "ops/ops.db", "calls/calls-"+today().String()+".db"
		}
		for _, want := range []string{headerName, configName, "state/ca/ca.key", "state/nodes.json", "state/" + state.FileSavedSearches, "state/" + state.FilePreferences, "state/" + state.FileDefinitions, "state/" + state.FileSuppressions, "state/audit/audit-0001.jsonl", ops, day} {
			if !slices.Contains(names, want) {
				t.Errorf("%s is missing in %q", want, names)
			}
		}
		if len(rep.LeftOut) == 0 || rep.LeftOut[0].Key != "hep.sources.gw-a.key_file" || rep.LeftOut[0].Path != filepath.Join(h.dir, "hep.key") {
			t.Errorf("left out: %+v", rep.LeftOut)
		}

		b, rep = h.backup(t, func(o *Options) { o.Calls, o.Secrets = false, true })
		a, secret := entry(t, b, "secrets/hep.sources.gw-a.key_file")
		if secret == nil || string(a.secrets["hep.sources.gw-a.key_file"]) != "a shared key" || len(rep.LeftOut) != 0 {
			t.Errorf("with secrets: %+v, left out %+v", secret, rep.LeftOut)
		}
		for i := range a.Entries {
			if strings.HasPrefix(a.Entries[i].Name, callsPrefix) {
				t.Errorf("%s without --with-calls", a.Entries[i].Name)
			}
		}
		if n := len(h.calls(t)); n != 6 {
			t.Errorf("%d calls after the backups", n)
		}
	})
}

// The operational data must not carry parts of calls: SQLite keeps the
// batch journal in the same file.
//
// Requirements: 003/FR-023
func TestBackupWithoutCallsHasNoCallData(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		h := newHost(t, e)
		h.fill(t, 4)
		b, _ := h.backup(t, func(o *Options) { o.Calls = false })
		z, err := open(bytes.NewReader(b), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		var plain bytes.Buffer
		if _, err := plain.ReadFrom(z); err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{"5550002", "@example.com", "192.0.2.10"} {
			if bytes.Contains(plain.Bytes(), []byte(s)) {
				t.Errorf("%s is in a backup without calls", s)
			}
		}
		if l, _ := filepath.Glob(filepath.Join(h.dir, "state", "data", ".backup-*")); len(l) > 0 {
			t.Errorf("left behind: %q", l)
		}
	})
}

// Backups are taken while batches are written: each has whole batches and
// at least those committed before it began.
//
// Requirements: 003/FR-023
func TestBackupWhileWriting(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		h := newHost(t, e)
		h.fill(t, 1)
		s := h.open(t, today()-1, today())
		ctx, stop := context.WithCancel(t.Context())
		written, slowest := 0, time.Duration(0)
		ready, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			for n := 1; ctx.Err() == nil; n++ {
				batch := contracttest.Batch(t, n, today()-storage.Date(n%2))
				start := time.Now()
				if err := s.Write(t.Context(), batch); err != nil {
					t.Error(err)
					return
				}
				slowest = max(slowest, time.Since(start))
				if written = n; n == 3 {
					close(ready)
				}
			}
		}()
		select {
		case <-ready:
		case <-done:
			t.FailNow()
		}
		var backups [][]byte
		for range 3 {
			start := time.Now()
			b, _ := h.backup(t, nil)
			if d := time.Since(start); d > 30*time.Second {
				t.Errorf("the backup took %v", d)
			}
			backups = append(backups, b)
		}
		stop()
		<-done
		s.close()
		if slowest > 10*time.Second {
			t.Errorf("a write waited %v for the backup", slowest)
		}
		last := 0
		for i, b := range backups {
			to := newHost(t, e)
			if _, err := to.restore(t, b, false); err != nil {
				t.Fatal(err)
			}
			n := len(to.calls(t))
			if n < 8 || n < last || n > 2*(written+1) {
				t.Errorf("backup %d has %d calls, the one before %d, written %d", i, n, last, 2*(written+1))
			}
			last = n
		}
	})
}

// Requirements: 003/FR-023
func TestBackupFile(t *testing.T) {
	t.Parallel()
	h := newHost(t, engines["sqlite"])
	h.fill(t, 1)
	path := filepath.Join(h.dir, "state", "nightly.tar.zst") // not part of itself
	if _, err := WriteFile(t.Context(), path, h.Options); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if m := st.Mode().Perm(); runtime.GOOS != "windows" && m != 0o600 {
		t.Errorf("mode %v", m)
	}
	first := h.get(t, "state/nightly.tar.zst")
	if a, _ := entry(t, []byte(first), ""); slices.ContainsFunc(a.Entries, func(e Entry) bool { return strings.Contains(e.Name, "nightly") }) {
		t.Error("the backup holds itself")
	}
	if _, err := WriteFile(t.Context(), path, h.Options); !errcode.Is(err, errcode.StorageBackupIncomplete) {
		t.Errorf("over an existing file: %v", err)
	}
	if h.get(t, "state/nightly.tar.zst") != first {
		t.Error("the existing file changed")
	}
	h.Config.Storage.SQLite.Dir = filepath.Join(h.dir, "nothing")
	if _, err := WriteFile(t.Context(), filepath.Join(h.dir, "other"), h.Options); err == nil {
		t.Error("a backup without a storage")
	}
	l, err := fs.Glob(os.DirFS(h.dir), "*tmp-*")
	if err != nil || len(l) > 0 || fileExists(filepath.Join(h.dir, "other")) {
		t.Errorf("left behind: %q %v", l, err)
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// Requirements: 003/FR-023
func TestBackupEncrypted(t *testing.T) {
	t.Parallel()
	h := newHost(t, engines["sqlite"])
	h.fill(t, 1)
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	const phrase = "correct-horse-battery"
	scrypt := func(p string) (*age.ScryptRecipient, age.Identity) {
		r, err := age.NewScryptRecipient(p)
		if err != nil {
			t.Fatal(err)
		}
		r.SetWorkFactor(10) // quick
		i, err := age.NewScryptIdentity(p)
		if err != nil {
			t.Fatal(err)
		}
		return r, i
	}
	pr, pi := scrypt(phrase)
	_, wrong := scrypt("another phrase")
	plain, _ := h.backup(t, nil)
	for name, c := range map[string]struct {
		to         age.Recipient
		key, wrong age.Identity
	}{
		"key": {id.Recipient(), id, other}, "passphrase": {pr, pi, wrong},
	} {
		b, _ := h.backup(t, func(o *Options) { o.Recipient = c.to })
		if bytes.Contains(b, []byte(phrase)) || !bytes.HasPrefix(b, []byte(ageMagic)) {
			t.Errorf("%s: not encrypted or with the phrase in it", name)
		}
		if _, err := Verify(t.Context(), bytes.NewReader(b), []age.Identity{c.key}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for _, ids := range [][]age.Identity{nil, {c.wrong}} {
			if _, err := Verify(t.Context(), bytes.NewReader(b), ids); !errcode.Is(err, errcode.StorageBackupDamaged) || !errors.Is(err, ErrKey) {
				t.Errorf("%s with %d other keys: %v", name, len(ids), err)
			}
		}
		cut := bytes.Clone(b)
		cut[len(cut)-40] ^= 1
		if _, err := Verify(t.Context(), bytes.NewReader(cut), []age.Identity{c.key}); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s, one bit changed: %v", name, err)
		}
	}
	// Someone replaced the encrypted file with one of their own.
	if _, err := Verify(t.Context(), bytes.NewReader(plain), []age.Identity{id}); !errors.Is(err, ErrDamaged) {
		t.Errorf("not encrypted, with a key: %v", err)
	}
}
