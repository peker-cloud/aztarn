// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// small is a backup without a database; h changes it before the manifest.
func small(t testing.TB, change func(*tar.Writer)) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := newWriter(&b, nil, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	h := Header{Format: Version, Engine: config.BackendMemory}
	if err := errors.Join(w.json(headerName, h), w.bytes(configName, []byte("storage: {backend: memory}\n")), w.bytes("state/nodes.json", []byte("{}"))); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(w.tar)
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Requirements: 003/FR-023
func TestBackupEntriesRefused(t *testing.T) {
	t.Parallel()
	if _, err := Verify(t.Context(), bytes.NewReader(small(t, nil)), nil); err != nil {
		t.Fatal(err)
	}
	for _, h := range []tar.Header{
		{Name: "/etc/passwd"},
		{Name: "state/../../x"},
		{Name: "../x"},
		{Name: "state/.."},
		{Name: "state//x"},
		{Name: "state/"},
		{Name: `state/..\x`},
		{Name: `C:\x`},
		{Name: "state/c:x"},
		{Name: "other/x"},
		{Name: "x"},
		{Name: "secrets/../x"},
		{Name: "secrets/a/b"},
		{Name: "state/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		{Name: "state/hard", Typeflag: tar.TypeLink, Linkname: "state/nodes.json"},
		{Name: "state/dev", Typeflag: tar.TypeChar},
		{Name: "state/fifo", Typeflag: tar.TypeFifo},
		{Name: "state/dir/", Typeflag: tar.TypeDir},
		{Name: "state/nodes.json"},    // twice
		{Name: "state/not-in-list"},   // not in the manifest
		{Name: "ops/not-a-list.copy"}, // neither
	} {
		h.Mode = 0o600
		b := small(t, func(w *tar.Writer) {
			if err := w.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
		})
		if _, err := Verify(t.Context(), bytes.NewReader(b), nil); !errors.Is(err, ErrDamaged) {
			t.Errorf("%c %q: %v", h.Typeflag, h.Name, err)
		}
	}
	for name, size := range map[string]int64{configName: maxConfig, "state/x": maxState, "secrets/x": maxSecret, "ops/x.copy": maxCopy, manifestName: maxManifest, headerName: maxHeader} {
		if limit, err := limitOf(name); err != nil || limit != size {
			t.Errorf("%s: limit %d %v", name, limit, err)
		}
	}
	// 1 GiB of zeros in some KiB: the size is refused before it is read.
	var b bytes.Buffer
	z, _ := zstd.NewWriter(&b)
	w := tar.NewWriter(z)
	head, _ := json.Marshal(Header{Format: Version, Engine: config.BackendMemory})
	_ = w.WriteHeader(&tar.Header{Name: headerName, Size: int64(len(head)), Mode: 0o600})
	_, _ = w.Write(head)
	_ = w.WriteHeader(&tar.Header{Name: "state/big", Size: 1 << 30, Mode: 0o600})
	_, _ = w.Write(make([]byte, 1<<20))
	_ = z.Close()
	if _, err := Verify(t.Context(), bytes.NewReader(b.Bytes()), nil); !errors.Is(err, ErrDamaged) || !strings.Contains(err.Error(), "more than") {
		t.Errorf("oversized entry: %v", err)
	}
}

// sparse is a tar stream whose entry has 4 EiB in some KiB: only a map of
// holes. Its type is that of a regular file.
func sparse(t testing.TB) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	head, err := json.Marshal(Header{Format: Version, Engine: config.BackendMemory})
	if err != nil {
		t.Fatal(err)
	}
	body := append([]byte("0\n"), make([]byte, 510)...)
	err = errors.Join(
		w.WriteHeader(&tar.Header{Name: headerName, Size: int64(len(head)), Mode: 0o600}), add(w, head),
		// The library does not write sparse files: the key is changed below.
		w.WriteHeader(&tar.Header{Name: "ops/ops.db", Size: int64(len(body)), Mode: 0o600, Format: tar.FormatPAX, PAXRecords: map[string]string{
			"GNX.sparse.major": "1", "GNX.sparse.minor": "0", "GNX.sparse.name": "ops/ops.db", "GNX.sparse.realsize": "4611686018427387904",
		}}), add(w, body), w.Close())
	if err != nil {
		t.Fatal(err)
	}
	return bytes.ReplaceAll(b.Bytes(), []byte("GNX.sparse"), []byte("GNU.sparse"))
}

func add(w io.Writer, b []byte) error { _, err := w.Write(b); return err }

// Requirements: 003/FR-023
func TestBackupSparseEntryRefused(t *testing.T) {
	t.Parallel()
	b := sparse(t)
	r := tar.NewReader(bytes.NewReader(b))
	_, _ = r.Next()
	if h, err := r.Next(); err != nil || h.Size != 1<<62 || h.Typeflag != tar.TypeReg {
		t.Fatalf("the test needs a sparse entry: %+v %v", h, err)
	}
	if _, err := verify(t.Context(), bytes.NewReader(b)); !errors.Is(err, ErrDamaged) {
		t.Errorf("%v", err)
	}
}

// FuzzReadBackup reads any tar stream: what is accepted has only known names,
// and everything it holds is in its manifest.
//
// Requirements: 003/FR-023
func FuzzReadBackup(f *testing.F) {
	plain := func(b []byte) []byte {
		z, err := zstd.NewReader(bytes.NewReader(b))
		if err != nil {
			f.Fatal(err)
		}
		defer z.Close()
		out, err := io.ReadAll(z)
		if err != nil {
			f.Fatal(err)
		}
		return out
	}
	f.Add(plain(small(f, nil)))
	f.Add(plain(small(f, func(w *tar.Writer) { _ = w.WriteHeader(&tar.Header{Name: "../x", Mode: 0o600}) })))
	f.Add(plain(small(f, func(w *tar.Writer) {
		_ = w.WriteHeader(&tar.Header{Name: "state/l", Typeflag: tar.TypeSymlink, Linkname: "/etc"})
	})))
	f.Add(sparse(f))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = Verify(t.Context(), bytes.NewReader(b), nil) // as a compressed file
		a, err := verify(t.Context(), bytes.NewReader(b))
		if err != nil {
			return
		}
		seen := map[string]bool{}
		for i := range a.Entries {
			n := a.Entries[i].Name
			if _, err := limitOf(n); err != nil || seen[n] || strings.Contains("/"+n+"/", "/../") || strings.HasPrefix(n, "/") {
				t.Errorf("accepted %q", n)
			}
			seen[n] = true
		}
		// Reading it again gives the same.
		s := &source{e: newEntries(bytes.NewReader(b)), want: a.Entries}
		for {
			var p *storage.Part
			p, body, err := s.next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err == nil {
				_, err = io.Copy(io.Discard, body)
			}
			if err != nil {
				t.Fatalf("%+v: %v", p, err)
			}
		}
	})
}
