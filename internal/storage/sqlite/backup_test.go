// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// parts keeps a snapshot in memory.
type parts struct {
	list []storage.Part
	data [][]byte
}

func snapshot(t *testing.T, o Options) (p parts, schema int) {
	t.Helper()
	s, err := OpenSnapshot(t.Context(), o, true)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Write(t.Context(), func(x storage.Part, r io.Reader) error {
		b, err := io.ReadAll(r)
		if len(b) != int(x.Size) {
			t.Errorf("%s: %d bytes, %d announced", x.Name, len(b), x.Size)
		}
		p.list, p.data = append(p.list, x), append(p.data, b)
		return err
	})
	if err := errors.Join(err, s.Close()); err != nil {
		t.Fatal(err)
	}
	return p, s.Schema()
}

func (p *parts) load(t *testing.T, o Options, schema int) error {
	t.Helper()
	r, err := OpenRestorer(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	i := -1
	err = r.Load(t.Context(), storage.Load{Schema: schema, Calls: true, Next: func() (*storage.Part, io.Reader, error) {
		if i++; i == len(p.list) {
			return nil, nil, io.EOF
		}
		return &p.list[i], bytes.NewReader(p.data[i]), nil
	}})
	return errors.Join(err, r.Close())
}

// A backup can be taken between two files of a batch. The journal is part of
// it, and the restore finishes the batch.
//
// Requirements: 003/FR-004, 003/FR-023
func TestBackupOfInterruptedBatch(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	today := storage.DateOf(time.Now())
	s := openStore(t, o)
	s.fault = func(step string, i int) error {
		if step == stepFile && i == 1 {
			s.fault = nil
			return errors.New("no space")
		}
		return nil
	}
	call := callAt(1, today.Time())
	if err := s.Write(t.Context(), []writeq.Record{call}); err == nil {
		t.Fatal("no error")
	}
	p, schema := snapshot(t, o)
	to := testOptions(t)
	if err := p.load(t, to, schema); err != nil {
		t.Fatal(err)
	}
	restored := openStore(t, to)
	if c := readCall(t, restored, call); c.State == storage.StateNotFound { // its detail is a stand-in
		t.Errorf("the call of the interrupted batch: %s", c.State)
	}
}

// Requirements: 003/FR-022, 003/FR-023
func TestRestoreOlderSchema(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	today := storage.DateOf(time.Now())
	s := openStore(t, o)
	call := callAt(1, today.Time())
	if err := s.Write(t.Context(), []writeq.Record{call}); err != nil {
		t.Fatal(err)
	}
	p, schema := snapshot(t, o)

	next := testOptions(t)
	base, err := loadMigrations(embedded)
	if err != nil {
		t.Fatal(err)
	}
	next.migrations = map[string][]migration{}
	for k, l := range base {
		next.migrations[k] = slices.Clone(l)
	}
	next.migrations[opsFamily] = append(next.migrations[opsFamily], migration{version: schema + 1, name: "empty"})
	next.migrations["calls"] = append(next.migrations["calls"], migration{version: len(base["calls"]) + 1, name: "more", sql: "ALTER TABLE call ADD COLUMN more TEXT"})
	if err := p.load(t, next, schema); err != nil {
		t.Fatal(err)
	}
	restored := openStore(t, next)
	if restored.Schema != schema+1 {
		t.Errorf("schema version %d, want %d", restored.Schema, schema+1)
	}
	if c := readCall(t, restored, call); c.State == storage.StateNotFound { // its detail is a stand-in
		t.Errorf("the call: %s", c.State)
	}
	closeStore(t, restored)

	older := next
	older.migrations = nil
	if _, err := OpenSnapshot(t.Context(), older, true); !errcode.Is(err, errcode.StorageSchemaNewer) {
		t.Errorf("backup of a newer schema: %v", err)
	}
	if err := p.load(t, testOptions(t), schema+1); !errcode.Is(err, errcode.StorageBackupNewer) {
		t.Errorf("restore of a newer schema: %v", err)
	}
}

// A restore that stops while it moves the files leaves a directory that
// does not open until another restore ends.
//
// Requirements: 003/FR-023
func TestRestoreInterrupted(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	today := storage.DateOf(time.Now())
	s := openStore(t, o)
	call := callAt(1, today.Time())
	if err := s.Write(t.Context(), []writeq.Record{call}); err != nil {
		t.Fatal(err)
	}
	p, schema := snapshot(t, o)
	closeStore(t, s)
	if err := os.Mkdir(filepath.Join(o.Dir, replacingName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(t.Context(), o, StartOptions{}); err == nil {
		t.Fatal("a partly restored directory was opened")
	}
	if err := p.load(t, o, schema); err != nil {
		t.Fatal(err)
	}
	if c := readCall(t, openStore(t, o), call); c.State == storage.StateNotFound { // its detail is a stand-in
		t.Errorf("the call: %s", c.State)
	}
	// Names that are not files of the storage are not written.
	for _, name := range []string{"calls/x.db", "calls/../x.db", "calls/calls-2026-1-2.db", "ops/other.db", "calls/ops.db"} {
		if _, err := partFile(name); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
