// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/collector/config"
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
