// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package postgres

import (
	"bytes"
	"io"
	"strings"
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

func (p *parts) put(x storage.Part, r io.Reader) error {
	b, err := io.ReadAll(r)
	p.list, p.data = append(p.list, x), append(p.data, b)
	return err
}

func (p *parts) next() storage.NextPart {
	i := -1
	return func() (*storage.Part, io.Reader, error) {
		if i++; i == len(p.list) {
			return nil, nil, io.EOF
		}
		return &p.list[i], bytes.NewReader(p.data[i]), nil
	}
}

// A backup with the schema of an older version is loaded with that schema
// and migrated; the tables come in several parts.
//
// Requirements: 003/FR-022, 003/FR-023
func TestRestoreOlderSchema(t *testing.T) {
	t.Parallel()
	from, to := newDatabase(t), newDatabase(t)
	day := storage.DateOf(time.Now())
	s := from.open(t, day)
	const calls = 40
	var batch []writeq.Record
	for i := range calls {
		batch = append(batch, callAt(byte(i+1), day.Time().Add(time.Hour)))
	}
	if err := s.Write(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	snap, err := OpenSnapshot(t.Context(), from.Options, true)
	if err != nil {
		t.Fatal(err)
	}
	snap.part = 1000
	// Maintenance waits for the backup and the other way round.
	if _, ok, err := from.maintenance(t).Lock(t.Context()); ok || err != nil {
		t.Errorf("maintenance during a backup: %v %v", ok, err)
	}
	var p parts
	if err := snap.Write(t.Context(), p.put); err != nil {
		t.Fatal(err)
	}
	if err := snap.Close(); err != nil {
		t.Fatal(err)
	}
	several, rows := 0, int64(0)
	for i := range p.list {
		if len(p.data[i]) != int(p.list[i].Size) {
			t.Errorf("%s: %d bytes, %d announced", p.list[i].Name, len(p.data[i]), p.list[i].Size)
		}
		if strings.HasPrefix(p.list[i].Name, "calls/call/") {
			several++
			rows += p.list[i].Rows
		}
	}
	if several < 3 || rows != calls {
		t.Errorf("%d parts with %d calls", several, rows)
	}

	r, err := OpenRestorer(t.Context(), to.Options)
	if err != nil {
		t.Fatal(err)
	}
	known := len(r.m.migrations)
	if err := r.Load(t.Context(), storage.Load{Schema: known + 1, Calls: true, Next: p.next()}); !errcode.Is(err, errcode.StorageBackupNewer) {
		t.Errorf("newer schema: %v", err)
	}
	if empty, err := r.Empty(t.Context()); !empty || err != nil {
		t.Errorf("empty: %v %v", empty, err)
	}
	withNext(r.m, "ALTER TABLE calls.call ADD COLUMN extra text DEFAULT 'later'")
	if err := r.Load(t.Context(), storage.Load{Schema: known, Calls: true, Next: p.next()}); err != nil {
		t.Fatal(err)
	}
	if empty, err := r.Empty(t.Context()); empty || err != nil {
		t.Errorf("empty after a restore: %v %v", empty, err)
	}
	// A collector cannot start meanwhile.
	if w, err := OpenWriter(t.Context(), to.Options); !errcode.Is(startError(err), errcode.StorageOtherWriter) {
		if w != nil {
			w.Close()
		}
		t.Errorf("a collector during a restore: %v", err)
	}
	// Jobs get new numbers after those of the backup.
	if err := r.RecordJob(t.Context(), storage.Job{Kind: storage.JobRestore, StartedAt: time.Now(), EndedAt: time.Now(), Result: storage.JobOK}); err != nil {
		t.Error(err)
	}
	if err := r.Close(); err != nil {
		t.Error(err)
	}
	admin := to.as(t, to.Admin)
	if v := value[int](t, admin, "SELECT max(version) FROM ops.schema_version"); v != known+1 {
		t.Errorf("schema version %d, want %d", v, known+1)
	}
	if n := value[int](t, admin, "SELECT count(*) FROM calls.call JOIN calls.call_detail USING (day, call_uuid) WHERE extra = 'later'"); n != calls {
		t.Errorf("%d calls, want %d", n, calls)
	}
	// A backup of the newer database is refused by this version.
	if s, err := OpenSnapshot(t.Context(), to.Options, true); !errcode.Is(err, errcode.StorageSchemaNewer) {
		if s != nil {
			_ = s.Close()
		}
		t.Errorf("backup of a newer schema: %v", err)
	}
}

// When a restore stops in the middle, no collector starts on what is there.
//
// Requirements: 003/FR-023
func TestRestoreInterrupted(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	day := storage.DateOf(time.Now())
	if err := d.open(t, day).Write(t.Context(), []writeq.Record{callAt(1, time.Now())}); err != nil {
		t.Fatal(err)
	}
	snap, err := OpenSnapshot(t.Context(), d.Options, true)
	if err != nil {
		t.Fatal(err)
	}
	var p parts
	if err := snap.Write(t.Context(), p.put); err != nil {
		t.Fatal(err)
	}
	if err := snap.Close(); err != nil {
		t.Fatal(err)
	}
	to := newDatabase(t)
	load := func(p parts) error {
		r, err := OpenRestorer(t.Context(), to.Options)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		return r.Load(t.Context(), storage.Load{Schema: snap.Schema(), Calls: true, Next: p.next()})
	}
	n := len(p.list) - 1 // without the table of the version
	if err := load(parts{list: p.list[:n], data: p.data[:n]}); err == nil {
		t.Fatal("an incomplete backup was restored")
	}
	if s, err := Open(t.Context(), to.Options, StartOptions{}); err == nil {
		s.Close()
		t.Error("the collector starts on a partial restore")
	}
	if err := load(p); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), to.Options, StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}
