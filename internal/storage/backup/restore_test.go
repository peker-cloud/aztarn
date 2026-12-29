// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage/contracttest"
)

// hashes are the entries of a backup with call data.
func hashes(a *Archive, prefix string) map[string]hash {
	out := map[string]hash{}
	for i := range a.Entries {
		if e := &a.Entries[i]; strings.HasPrefix(e.Name, prefix) {
			out[e.Name] = e.SHA256
		}
	}
	return out
}

// Requirements: 003/FR-023, 003/FR-033
func TestRestoreIntoEmpty(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		from, to := newHost(t, e), newHost(t, e)
		from.fill(t, 5)
		b, _ := from.backup(t, func(o *Options) { o.Secrets = true })
		res, err := to.restore(t, b, false)
		if err != nil {
			t.Fatal(err)
		}
		// The new host has its own configuration, which stays.
		if res.ConfigCopy != to.ConfigPath+".from-backup" || to.get(t, "collector.yaml.from-backup") != from.get(t, "collector.yaml") || res.AuditKept != "" {
			t.Errorf("result %+v", res)
		}
		for _, name := range []string{"state/ca/ca.key", "state/nodes.json", "hep.key"} {
			if to.get(t, name) != from.get(t, name) {
				t.Errorf("%s differs", name)
			}
		}
		old := from.get(t, "state/audit/audit-0001.jsonl")
		now := to.get(t, "state/audit/audit-0001.jsonl")
		if added, ok := strings.CutPrefix(now, old); !ok || strings.Count(added, "\n") != 1 || !strings.Contains(added, admin.ActionStorageRestore) {
			t.Errorf("audit: %s", now)
		}
		if v := admin.VerifyAudit(filepath.Join(to.dir, "state")); !v.Verified || v.Records != 2 {
			t.Errorf("audit chain: %+v", v)
		}
		// Taken before anything else opens the storage.
		again, _ := to.backup(t, nil)
		a1, _ := entry(t, b, "")
		a2, _ := entry(t, again, "")
		h1, h2 := hashes(a1, callsPrefix), hashes(a2, callsPrefix)
		if len(h1) == 0 || len(h1) != len(h2) {
			t.Fatalf("%d and %d entries of calls", len(h1), len(h2))
		}
		for n, h := range h1 {
			if h2[n] != h {
				t.Errorf("%s differs after the restore", n)
			}
		}
		if got, want := to.calls(t), from.calls(t); len(want) != 10 || !slices.Equal(got, want) {
			t.Errorf("calls %q, want %q", got, want)
		}
		// The restored storage takes new records.
		s := to.open(t, today())
		err = s.Write(t.Context(), contracttest.Batch(t, 100, today()))
		s.close()
		if err != nil {
			t.Error(err)
		}
		if n := len(to.calls(t)); n != 12 {
			t.Errorf("%d calls after another batch", n)
		}
	})
}

// Requirements: 003/FR-023
func TestRestoreWithoutCalls(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		from, to := newHost(t, e), newHost(t, e)
		from.fill(t, 2)
		b, _ := from.backup(t, func(o *Options) { o.Calls = false })
		if _, err := to.restore(t, b, false); err != nil {
			t.Fatal(err)
		}
		s := to.open(t)
		days, err := s.Days(t.Context())
		s.close()
		if err != nil || len(days) != 0 {
			t.Errorf("days without data: %+v %v", days, err)
		}
		s = to.open(t, today()-1, today())
		err = s.Write(t.Context(), contracttest.Batch(t, 1, today()))
		s.close()
		if err != nil {
			t.Fatal(err)
		}
		if n := len(to.calls(t)); n != 2 {
			t.Errorf("%d calls", n)
		}
	})
}

// Requirements: 003/FR-023, 003/FR-033
func TestRestoreOverData(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		from, to := newHost(t, e), newHost(t, e)
		from.fill(t, 2)
		to.fill(t, 5)
		to.put(t, "state/only-here", "x")
		b, _ := from.backup(t, nil)
		if _, err := to.restore(t, b, false); !errcode.Is(err, errcode.StorageTargetNotEmpty) {
			t.Fatalf("over data: %v", err)
		}
		if n := len(to.calls(t)); n != 10 || to.get(t, "state/only-here") != "x" {
			t.Fatalf("the target changed: %d calls", n)
		}
		s := to.open(t)
		_, err := to.restore(t, b, true)
		s.close()
		if !errcode.Is(err, errcode.StorageOtherWriter) {
			t.Errorf("while a collector runs: %v", err)
		}
		res, err := to.restore(t, b, true)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := to.calls(t), from.calls(t); !slices.Equal(got, want) {
			t.Errorf("calls %q, want %q", got, want)
		}
		if fileExists(filepath.Join(to.dir, "state", "only-here")) {
			t.Error("the old state is still there")
		}
		// The replaced audit files are kept and tell who replaced them.
		kept, err := os.ReadFile(filepath.Join(res.AuditKept, "audit-0001.jsonl"))
		if err != nil || !strings.Contains(string(kept), admin.ActionStorageRestore) {
			t.Errorf("replaced audit files: %s %v", kept, err)
		}
	})
}

// Requirements: 003/FR-033
func TestRestoreNeedsAudit(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		from, to := newHost(t, e), newHost(t, e)
		from.fill(t, 1)
		to.fill(t, 2)
		b, _ := from.backup(t, nil)
		// A directory where the next audit file would be: nothing can be added.
		if err := os.RemoveAll(filepath.Join(to.dir, "state", "audit")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(to.dir, "state", "audit", "audit-0001.jsonl"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := to.restore(t, b, true); !errcode.Is(err, errcode.CollectorAuditUnwritable) {
			t.Fatalf("without an audit record: %v", err)
		}
		if n := len(to.calls(t)); n != 4 {
			t.Errorf("%d calls: the target changed", n)
		}
	})
}

// tree is every file of a host with its content.
func (h *host) tree(t *testing.T) map[string]hash {
	t.Helper()
	out := map[string]hash{}
	err := filepath.WalkDir(h.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		out[p] = sha256.Sum256(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// repack writes the entries of a backup again after change.
func repack(t *testing.T, b []byte, change func(name string, data []byte) (string, []byte, bool)) []byte {
	t.Helper()
	z, err := open(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var out bytes.Buffer
	w, err := zstd.NewWriter(&out)
	if err != nil {
		t.Fatal(err)
	}
	r, tw := tar.NewReader(z), tar.NewWriter(w)
	for {
		h, err := r.Next()
		if err != nil {
			break
		}
		var data bytes.Buffer
		if _, err := data.ReadFrom(r); err != nil {
			t.Fatal(err)
		}
		name, content, keep := change(h.Name, data.Bytes())
		if !keep {
			continue
		}
		h.Name, h.Size = name, int64(len(content))
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// header returns a change of the header with a matching manifest: only its
// meaning is refused.
func header(t *testing.T, b []byte, edit func(*Header)) []byte {
	t.Helper()
	var h []byte
	return repack(t, b, func(name string, data []byte) (string, []byte, bool) {
		switch name {
		case headerName:
			var x Header
			if err := json.Unmarshal(data, &x); err != nil {
				t.Fatal(err)
			}
			edit(&x)
			h, _ = json.Marshal(x)
			return name, h, true
		case manifestName:
			var m manifest
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			m.Entries[0].Size, m.Entries[0].SHA256 = int64(len(h)), sha256.Sum256(h)
			data, _ = json.Marshal(m)
		}
		return name, data, true
	})
}

// flip changes one bit near the middle of a backup. The compressed format
// has a few bits without a meaning: it takes one that changes the content.
func flip(t *testing.T, b []byte) []byte {
	t.Helper()
	d, err := zstd.NewReader(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	content, err := d.DecodeAll(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := len(b) / 2; i < len(b); i++ {
		out := bytes.Clone(b)
		out[i] ^= 0x10
		if got, err := d.DecodeAll(out, nil); err != nil || !bytes.Equal(got, content) {
			return out
		}
	}
	t.Fatal("no bit changes the content")
	return nil
}

// Requirements: 003/FR-023
func TestRestoreRefused(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		from, to := newHost(t, e), newHost(t, e)
		from.fill(t, 1)
		to.fill(t, 2)
		b, _ := from.backup(t, nil)
		flipped := flip(t, b)
		drop := func(prefix string) []byte {
			return repack(t, b, func(name string, data []byte) (string, []byte, bool) {
				return name, data, !strings.HasPrefix(name, prefix)
			})
		}
		before := to.tree(t)
		for name, c := range map[string]struct {
			b    []byte
			code errcode.Code
		}{
			"empty":             {nil, errcode.StorageBackupDamaged},
			"another file":      {[]byte(strings.Repeat("not a backup\n", 100)), errcode.StorageBackupDamaged},
			"cut":               {b[:len(b)-9], errcode.StorageBackupDamaged},
			"cut in the middle": {b[:len(b)/2], errcode.StorageBackupDamaged},
			"one bit changed":   {flipped, errcode.StorageBackupDamaged},
			"more at the end":   {append(bytes.Clone(b), b...), errcode.StorageBackupDamaged},
			"without manifest":  {drop(manifestName), errcode.StorageBackupDamaged},
			"without an entry":  {drop("state/nodes.json"), errcode.StorageBackupDamaged},
			"changed content": {repack(t, b, func(name string, data []byte) (string, []byte, bool) {
				if name == "state/nodes.json" {
					data = bytes.ToUpper(data)
				}
				return name, data, true
			}), errcode.StorageBackupDamaged},
			"newer format": {header(t, b, func(h *Header) { h.Format++ }), errcode.StorageBackupNewer},
			"newer schema": {header(t, b, func(h *Header) { h.Schema = 1000 }), errcode.StorageBackupNewer},
			"other engine": {header(t, b, func(h *Header) { h.Engine = "other" }), errcode.StorageBackupDamaged},
		} {
			if _, err := to.restore(t, c.b, true); !errcode.Is(err, c.code) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if _, err := to.restore(t, header(t, b, func(h *Header) { h.Engine, h.Schema = config.BackendMemory, 0 }), true); err == nil || !strings.Contains(err.Error(), ErrEngine.Error()) {
			t.Errorf("another kind of storage: %v", err)
		}
		after := to.tree(t)
		for p, h := range before {
			if after[p] != h {
				t.Errorf("%s changed", p)
			}
		}
		if len(after) != len(before) {
			t.Errorf("%d files, before %d", len(after), len(before))
		}
		if n := len(to.calls(t)); n != 4 {
			t.Errorf("%d calls", n)
		}
	})
}

// A backup whose tables do not match its header passes the checks of the
// file and stops while it loads. The storage must not start after that, and
// a second restore repairs it.
//
// Requirements: 003/FR-023
func TestRestoreAgainAfterFailure(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		from, to := newHost(t, e), newHost(t, e)
		from.fill(t, 2)
		to.fill(t, 1)
		b, _ := from.backup(t, nil)
		var m manifest
		wrong := repack(t, b, func(name string, data []byte) (string, []byte, bool) {
			if strings.HasPrefix(name, opsPrefix) {
				data = nil
			}
			if name == manifestName {
				if err := json.Unmarshal(data, &m); err != nil {
					t.Fatal(err)
				}
				for i := range m.Entries {
					if x := &m.Entries[i]; strings.HasPrefix(x.Name, opsPrefix) {
						x.Size, x.SHA256 = 0, sha256.Sum256(nil)
					}
				}
				data, _ = json.Marshal(m)
			}
			return name, data, true
		})
		if _, err := to.restore(t, wrong, true); err == nil {
			t.Fatal("a backup without operational data was restored")
		}
		if _, err := to.restore(t, b, true); err != nil {
			t.Fatal(err)
		}
		if got, want := to.calls(t), from.calls(t); !slices.Equal(got, want) {
			t.Errorf("calls %q, want %q", got, want)
		}
	})
}

// Without a configuration file on the new host, the one of the backup is
// written; credential files come with --with-secrets.
//
// Requirements: 003/FR-023
func TestRestoreConfiguration(t *testing.T) {
	t.Parallel()
	h := newHost(t, engines["sqlite"])
	h.fill(t, 1)
	b, _ := h.backup(t, nil)
	withSecrets, _ := h.backup(t, func(o *Options) { o.Secrets = true })
	want, calls := h.get(t, "collector.yaml"), h.calls(t)
	lose := func() {
		for _, n := range []string{"state", "collector.yaml", "hep.key"} {
			if err := os.RemoveAll(filepath.Join(h.dir, n)); err != nil {
				t.Fatal(err)
			}
		}
	}
	lose()
	res, err := h.restore(t, b, false)
	if err != nil || h.get(t, "collector.yaml") != want || res.ConfigCopy != "" || len(res.Missing) != 1 || !slices.Equal(h.calls(t), calls) {
		t.Errorf("without secrets: %+v %v", res, err)
	}
	lose()
	res, err = h.restore(t, withSecrets, false)
	if err != nil || h.get(t, "hep.key") != "a shared key" || len(res.Missing) != 0 {
		t.Errorf("with secrets: %+v %v", res, err)
	}
}

// Requirements: 003/FR-023
func TestBackupAndRestoreAreJobs(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		from, to := newHost(t, e), newHost(t, e)
		from.fill(t, 1)
		b, _ := from.backup(t, nil)
		if _, err := to.restore(t, b, false); err != nil {
			t.Fatal(err)
		}
		if f, r := from.jobs(t), to.jobs(t); f != "backup" || r != "restore" {
			t.Errorf("jobs %q and %q", f, r)
		}
	})
}

// tokens opens the API tokens of a host.
func (h *host) tokens(t *testing.T) *access.Tokens {
	t.Helper()
	st, err := state.Open(filepath.Join(h.dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := access.OpenTokens(st, func() int { return 200 }, clock.Real(), metrics.New())
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (h *host) token(t *testing.T, name string) (id, text string) {
	t.Helper()
	tok, text, err := h.tokens(t).Create(access.NewToken{Name: name}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return tok.ID, text
}

// search leaves an access record.
func (h *host) search(t *testing.T, query string) {
	t.Helper()
	l, err := accesslog.Open(accesslog.Options{
		StateDir: filepath.Join(h.dir, "state"), Retention: func() time.Duration { return 24 * time.Hour }, MaxBytes: func() int64 { return 1 << 30 },
		Clock: clock.Real(), Metrics: metrics.New(), Event: func(observe.Event) {},
	})
	if err == nil {
		err = l.Write(accesslog.Record{Action: accesslog.Search, Object: &accesslog.Object{Query: &query}, Result: accesslog.OK})
		ended, cancel := context.WithCancel(t.Context())
		cancel()
		l.Run(ended) // closes the file
	}
	if err != nil {
		t.Fatal(err)
	}
}

// under returns the content of every file below a directory.
func under(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		c, err := os.ReadFile(p)
		b.Write(c)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func verified(t *testing.T, h *host) {
	t.Helper()
	if v := accesslog.Verify(filepath.Join(h.dir, "state")); !v.Verified || v.Records == 0 {
		t.Errorf("chain of the access record: %+v", v)
	}
}

// Requirements: 004/FR-030, 004/FR-033, 004/FR-036
func TestRestoreTokensAndAccessRecord(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		h, other := newHost(t, e), newHost(t, e)
		h.fill(t, 1)
		lost, lostText := h.token(t, "lost")
		_, keptText := h.token(t, "kept")
		h.search(t, "to:5551000")
		b, _ := h.backup(t, nil)
		if _, _, err := h.tokens(t).Revoke(lost, state.Actor{User: "operator"}, nil); err != nil {
			t.Fatal(err)
		}
		h.search(t, "to:5552000")

		res, err := h.restore(t, b, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.TokensValid) != 1 || res.TokensValid[0].Name != "kept" || len(res.TokensRevoked) != 1 || res.TokensRevoked[0].ID != lost {
			t.Errorf("valid %+v, revoked %+v", res.TokensValid, res.TokensRevoked)
		}
		if _, ok := h.tokens(t).Authenticate(lostText); ok {
			t.Error("the restore brought a revoked token back")
		}
		if _, ok := h.tokens(t).Authenticate(keptText); !ok {
			t.Error("the other token is not valid")
		}
		if now := under(t, filepath.Join(h.dir, "state", accesslog.Dir)); !strings.Contains(now, "to:5551000") || strings.Contains(now, "to:5552000") {
			t.Errorf("access record: %s", now)
		}
		if old := under(t, res.AccessKept); !strings.HasPrefix(filepath.Base(res.AccessKept), "access-replaced-") || !strings.Contains(old, "to:5552000") {
			t.Errorf("%s: %s", res.AccessKept, old)
		}
		verified(t, h)
		h.search(t, "to:5553000") // the chain goes on
		verified(t, h)

		// Once more at once: what was set aside before stays, also in backups.
		again, err := h.restore(t, b, true)
		if err != nil || again.AccessKept == res.AccessKept || again.AuditKept == res.AuditKept {
			t.Fatalf("%+v %v", again, err)
		}
		if !strings.Contains(under(t, res.AccessKept), "to:5552000") || !strings.Contains(under(t, again.AccessKept), "to:5553000") {
			t.Error("a record that was set aside is gone")
		}
		if _, ok := h.tokens(t).Authenticate(lostText); ok {
			t.Error("the second restore brought a revoked token back")
		}
		b2, _ := h.backup(t, nil)
		a, err := Verify(t.Context(), bytes.NewReader(b2), nil)
		if err != nil || len(hashes(a, "state/access-replaced-")) != 6 { // each opening began a file, and each directory has its end
			t.Errorf("%v %v", hashes(a, "state/access-replaced-"), err)
		}

		// A new server cannot know of the revocation: they come back expired,
		// and the caller is told.
		res, err = other.restore(t, b, false)
		if err != nil || len(res.TokensValid) != 0 || len(res.TokensExpired) != 2 || len(res.TokensRevoked) != 0 || res.AccessKept != "" {
			t.Errorf("on a new server: %+v %v", res, err)
		}
		verified(t, other)
	})
}

// people opens the accounts of a host.
func (h *host) people(t *testing.T) *accounts.Store {
	t.Helper()
	st, err := state.Open(filepath.Join(h.dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	s := accounts.Open(accounts.Options{State: st, Config: func() config.SignIn { return config.Defaults().SignIn }, Clock: clock.Real(), Metrics: metrics.New()})
	if err := s.Unreadable(); err != nil {
		t.Fatal(err)
	}
	return s
}

// Whoever was disabled or deleted on this host stays so; on a new one the
// accounts are those of the backup.
//
// Requirements: 008/FR-001, 008/FR-029
func TestRestoreAccounts(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		h, other := newHost(t, e), newHost(t, e)
		h.fill(t, 1)
		empty, _ := h.backup(t, nil)
		by := accounts.By{Actor: state.Actor{User: "operator"}}
		ids, first := map[string]string{}, map[string]string{}
		for _, n := range []string{"ann", "off", "gone"} {
			u, one, err := h.people(t).CreateUser(t.Context(), by, accounts.UserValues{Name: n, Roles: []string{accounts.RoleViewer}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			ids[n], first[n] = u.ID, one
		}
		b, _ := h.backup(t, nil)
		s := h.people(t)
		for _, n := range []string{"off", "gone"} {
			if _, _, err := s.SetState(by, ids[n], accounts.Disabled, nil); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.DeleteUser(ids["gone"], nil); err != nil {
			t.Fatal(err)
		}
		names := func(h *host) (out []string) {
			for _, u := range h.people(t).Users() {
				out = append(out, u.Name+" "+string(u.State))
			}
			return out
		}
		// A backup without accounts between both does not forget them.
		for _, backup := range [][]byte{b, empty, b} {
			res, err := h.restore(t, backup, true)
			if err != nil {
				t.Fatal(err)
			}
			if &backup[0] == &empty[0] {
				if h.people(t).Count() != 0 {
					t.Error("accounts that the backup does not have")
				}
				continue
			}
			// After the second one, "off" is not known as disabled but as gone.
			if got := names(h); !slices.Contains(got, "ann active") || slices.Contains(got, "off active") || slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "gone") }) || !slices.Contains(res.AccountsDeleted, "gone") {
				t.Errorf("%q %+v", got, res)
			}
		}
		res, err := other.restore(t, b, false)
		if got := names(other); err != nil || len(got) != 3 || slices.ContainsFunc(got, func(s string) bool { return !strings.HasSuffix(s, " active") }) || len(res.AccountsDeleted)+len(res.AccountsDisabled) != 0 {
			t.Errorf("a new host: %q %v", got, err)
		}
		if _, err := other.people(t).SignIn(t.Context(), "gone", first["gone"]); err != nil {
			t.Errorf("with the password of the backup: %v", err)
		}
	})
}

// The alerts of a backup are of the past: they end, nobody is told, and the
// silences and the history are back.
//
// Requirements: 009/FR-028
func TestRestoreAlerts(t *testing.T) {
	eachEngine(t, func(t *testing.T, e engine) {
		h := newHost(t, e)
		h.fill(t, 1)
		const (
			file = "state/" + alerts.Directory + "/" + alerts.FileState
			line = `{"id":"x"}` + "\n"
		)
		h.put(t, file, `{"format":1,"alerts":[
			{"id":"a","severity":"critical","state":"firing","change":3,"started_at":"2026-12-01T00:00:00Z","sent":{"noc":{"change":3,"severity":"critical","at":"2026-12-01T00:00:00Z","result":"delivered"}}},
			{"id":"b","severity":"warning","state":"ended","change":2,"started_at":"2026-12-01T00:00:00Z","ended_at":"2026-12-02T00:00:00Z","end_reason":"recovered","sent":{"noc":{"change":1,"severity":"warning","at":"2026-12-01T00:00:00Z","result":"delivered"}}}],
			"silences":[{"id":"s","everything":true}]}`)
		h.put(t, "state/"+alerts.Directory+"/history-2026-12-02.jsonl", line+`{"id":"cut`)
		b, _ := h.backup(t, nil)
		h.put(t, file, `{"format":1}`)
		res, err := h.restore(t, b, true)
		if err != nil || res.AlertsEnded != 1 {
			t.Fatalf("%+v %v", res, err)
		}
		var got struct {
			Alerts   []alerts.Alert
			Silences []alerts.Silence
		}
		if err := json.Unmarshal([]byte(h.get(t, file)), &got); err != nil {
			t.Fatal(err)
		}
		if a, x := got.Alerts[0], got.Alerts[1]; !a.Ended() || a.EndReason != alerts.EndRestored || a.Change != 4 || a.Sent != nil || x.EndReason != alerts.EndRecovered || x.Sent != nil || len(got.Silences) != 1 {
			t.Errorf("%+v", got)
		}
		if got := h.get(t, "state/"+alerts.Directory+"/history-2026-12-02.jsonl"); got != line {
			t.Errorf("history %q", got)
		}
		// A file of another version goes as it is: the start says so.
		h.put(t, file, `{"format":99}`)
		b, _ = h.backup(t, nil)
		if res, err := h.restore(t, b, true); err != nil || res.AlertsEnded != 0 || h.get(t, file) != `{"format":99}` {
			t.Errorf("%+v %v", res, err)
		}
	})
}

// A backup has no sessions, and a restore ends those that there are. It
// names the tokens that need something.
//
// Requirements: 005/FR-023, 005/FR-031, 005/FR-032, 006/FR-041
func TestRestoreSessionsAndRenewedTokens(t *testing.T) {
	t.Parallel()
	h, other := newHost(t, engines["sqlite"]), newHost(t, engines["sqlite"])
	h.fill(t, 1)
	renewed, before := h.token(t, "renewed")
	kept, keptText := h.token(t, "kept")
	h.put(t, "state/"+state.FileSessions, `[{"id":"session-of-somebody"}]`)
	chosen := `[{"identity":{"kind":"token","id":"` + kept + `"},"theme":"dark"}]`
	h.put(t, "state/"+state.FilePreferences, chosen)
	kepts := map[string]string{state.FileDefinitions: `{"format": 1, "version": 7, "profile": "strict"}`, state.FileSuppressions: `[]`}
	for name, text := range kepts {
		h.put(t, "state/"+name, text)
	}
	b, _ := h.backup(t, nil)
	a, err := Verify(t.Context(), bytes.NewReader(b), nil)
	if err != nil || len(hashes(a, "state/"+state.FileAPITokens)) != 1 || len(hashes(a, "state/"+state.FileSessions)) != 0 {
		t.Fatalf("%v %v", hashes(a, "state/"), err)
	}
	_, after, _, err := h.tokens(t).Renew(renewed, 0, state.Actor{User: "operator"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(list []access.Token) (out []string) {
		for _, x := range list {
			out = append(out, x.ID)
		}
		slices.Sort(out)
		return out
	}
	res, err := h.restore(t, b, true)
	if err != nil || !slices.Equal(ids(res.TokensRenewed), []string{renewed}) || len(res.TokensExpired) != 0 {
		t.Errorf("over the installation: %+v %v", res, err)
	}
	if fileExists(filepath.Join(h.dir, "state", state.FileSessions)) {
		t.Error("the sessions are still there")
	}
	tokens := h.tokens(t)
	for text, want := range map[string]bool{before: false, after: true, keptText: true} {
		if _, ok := tokens.Authenticate(text); ok != want {
			t.Errorf("a token is valid: %t", ok)
		}
	}

	both := []string{renewed, kept}
	slices.Sort(both)
	if res, err = other.restore(t, b, false); err != nil || !slices.Equal(ids(res.TokensExpired), both) || len(res.TokensValid)+len(res.TokensRenewed) != 0 {
		t.Errorf("on a new server: %+v %v", res, err)
	}
	if got := other.get(t, "state/"+state.FilePreferences); got != chosen {
		t.Errorf("the preferences on a new server: %s", got)
	}
	for name, text := range kepts {
		if got := other.get(t, "state/"+name); got != text {
			t.Errorf("%s on a new server: %s", name, got)
		}
	}
	tokens = other.tokens(t)
	if _, ok := tokens.Authenticate(keptText); ok {
		t.Error("a token of the backup is valid on a new server")
	}
	if _, text, _, err := tokens.Renew(kept, 0, state.Actor{User: "operator"}, nil); err != nil {
		t.Error(err)
	} else if _, ok := tokens.Authenticate(text); !ok {
		t.Error("not valid after its renewal")
	}
}

// Requirements: 004/FR-030
func TestAsideNeverReplaces(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	for _, want := range []string{"access-replaced-20261223-120000", "access-replaced-20261223-120000-2", "access-replaced-20261223-120000-3"} {
		if err := os.Mkdir(filepath.Join(dir, accesslog.Dir), 0o700); err != nil {
			t.Fatal(err)
		}
		if got, err := aside(dir, accesslog.Dir, keptAccess, at); err != nil || got != filepath.Join(dir, want) || !fileExists(got) {
			t.Errorf("%s, want %s: %v", got, want, err)
		}
	}
}

// Without the revocations that this host knows, nothing is restored.
//
// Requirements: 004/FR-036
func TestRestoreNeedsTheRevocations(t *testing.T) {
	t.Parallel()
	h := newHost(t, engines["sqlite"])
	h.fill(t, 1)
	h.token(t, "one")
	b, _ := h.backup(t, nil)
	h.put(t, "state/api-tokens.json", "[")
	before := h.tree(t)
	if _, err := h.restore(t, b, true); err == nil || !strings.Contains(err.Error(), "api-tokens.json") {
		t.Errorf("restored: %v", err)
	}
	if after := h.tree(t); !maps.Equal(before, after) {
		t.Error("the target changed")
	}
}

// Every search adds to the access record, and the oldest files go away: a
// backup in the meantime has whole records and does not wait for a pause.
//
// Requirements: 004/FR-030
func TestBackupWhileTheAccessRecordGrows(t *testing.T) {
	t.Parallel()
	h := newHost(t, engines["sqlite"])
	h.fill(t, 1)
	h.search(t, "to:5551000")
	state := filepath.Join(h.dir, "state")
	list, err := readState(t.Context(), &h.Options)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(f stateFile) bool { return isAccess(f.name) })
	if i < 0 || list[i].data != nil {
		t.Fatalf("list %+v", list)
	}
	path := filepath.Join(state, filepath.FromSlash(list[i].name))
	whole := under(t, path)
	for name, c := range map[string]struct{ add, want string }{
		"a record that is being written": {`{"at":"2026`, whole},
		"another record":                 {"{}\n", whole},
	} {
		if err := os.WriteFile(path, []byte(whole+c.add), 0o600); err != nil {
			t.Fatal(err)
		}
		f := list[i]
		if !strings.HasSuffix(c.add, "\n") {
			f.size += int64(len(c.add))
		}
		r, n, err := wholeRecords(path, f.size)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err = errors.Join(err, r.Close()); err != nil || string(got) != c.want || n != int64(len(c.want)) {
			t.Errorf("%s: %d bytes %q %v", name, n, got, err)
		}
	}
	long := strings.Repeat("x", 200<<10)
	h.put(t, "state/access/long", "{}\n"+long)
	if r, n, err := wholeRecords(filepath.Join(state, "access", "long"), 3+200<<10); err != nil || n != 3 || r.Close() != nil {
		t.Errorf("after a long line: %d %v", n, err)
	}
	h.put(t, "state/access/none", long)
	if r, n, err := wholeRecords(filepath.Join(state, "access", "none"), 200<<10); err != nil || n != 0 || r.Close() != nil {
		t.Errorf("without a whole record: %d %v", n, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wholeRecords(path, 10); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file that the retention deleted: %v", err)
	}
	if !sameState(list, slices.Delete(slices.Clone(list), i, i+1)) {
		t.Error("a deleted access file counts as a change")
	}
}
