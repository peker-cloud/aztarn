// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package postgres

import (
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func ddl(t *testing.T, d *database) string {
	t.Helper()
	return value[string](t, d.as(t, d.Admin), "SELECT coalesce(string_agg(n.nspname || '.' || c.relname || ':' || (SELECT count(*) FROM pg_attribute a WHERE a.attrelid = c.oid), ',' ORDER BY n.nspname, c.relname), '')"+
		" FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname IN ('calls', 'ops')")
}

// Requirements: 003/FR-022
func TestMigrateEmpty(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	m := d.maintenance(t)
	stored, known, err := m.Version(t.Context())
	if err != nil || stored != 0 || known != KnownSchema() || known < 1 {
		t.Fatalf("version %d of %d, %v", stored, known, err)
	}
	if n, err := m.Migrate(t.Context()); err != nil || n != known {
		t.Fatalf("%d applied, %v", n, err)
	}
	if n, err := m.Migrate(t.Context()); err != nil || n != 0 {
		t.Errorf("again: %d applied, %v", n, err)
	}
	admin := d.as(t, d.Admin)
	if got := value[string](t, admin, "SELECT name || ' ' || (binary_version <> '')::text FROM ops.schema_version WHERE version = 1"); got != "initial true" {
		t.Errorf("history %q", got)
	}
	// The blocks are stored as they are, and days inherit it.
	if err := m.Prepare(t.Context(), storage.DateOf(time.Now())); err != nil {
		t.Fatal(err)
	}
	if n := value[int](t, admin, "SELECT count(*) FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace"+
		" WHERE n.nspname = 'calls' AND a.attname = 'block' AND c.relkind IN ('r', 'p') AND a.attstorage <> 'e'"); n != 0 {
		t.Errorf("%d tables would compress their blocks again", n)
	}
}

// withNext adds a test-only migration to a maintenance connection.
func withNext(m *Maintenance, sql string) {
	m.migrations = append(m.migrations, migration{version: len(m.migrations) + 1, name: "test", sql: sql})
}

// Requirements: 003/FR-022
func TestMigratePopulated(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	yesterday := storage.DateOf(time.Now()).Add(-1)
	s := d.open(t, yesterday)
	r := callAt(1, yesterday.Time())
	if err := s.Write(t.Context(), []writeq.Record{r, callAt(2, time.Now())}); err != nil {
		t.Fatal(err)
	}
	before := ddl(t, d)
	m := d.maintenance(t)

	// A migration that ends with an error leaves nothing.
	known := len(m.migrations)
	withNext(m, "ALTER TABLE calls.call ADD COLUMN extra text; CREATE TABLE ops.other (x int); SELECT 1/0")
	if _, err := m.Migrate(t.Context()); !errcode.Is(err, errcode.StorageMigrationFailed) || !strings.Contains(err.Error(), "division by zero") {
		t.Errorf("failed migration: %v", err)
	}
	if after := ddl(t, d); after != before {
		t.Errorf("the failed migration left something:\n%s\n%s", before, after)
	}
	// So does one whose connection ends in the middle.
	m.migrations = m.migrations[:known]
	withNext(m, "ALTER TABLE calls.call ADD COLUMN extra text; SELECT pg_terminate_backend(pg_backend_pid())")
	if _, err := m.Migrate(t.Context()); !errcode.Is(err, errcode.StorageMigrationFailed) {
		t.Errorf("interrupted migration: %v", err)
	}
	if after := ddl(t, d); after != before {
		t.Errorf("the interrupted migration left something:\n%s\n%s", before, after)
	}

	m = d.maintenance(t)
	withNext(m, "ALTER TABLE calls.call ADD COLUMN extra text; CREATE TABLE ops.log (x int); COMMENT ON TABLE ops.log IS 'append-only: test'")
	if n, err := m.Migrate(t.Context()); err != nil || n != 1 {
		t.Fatalf("%d applied, %v", n, err)
	}
	c, err := s.ReadCall(t.Context(), storage.CallRef{UUID: r.UUID}, access.Everything())
	if err != nil || c.Row.CallID != r.CallID {
		t.Errorf("after the migration: %v %+v", err, c)
	}
	if err := s.Write(t.Context(), []writeq.Record{callAt(3, time.Now())}); err != nil {
		t.Errorf("writing after the migration: %v", err)
	}

	// This binary does not know that version: nothing starts or changes.
	before = ddl(t, d)
	if _, err := d.maintenance(t).Migrate(t.Context()); !errcode.Is(err, errcode.StorageSchemaNewer) {
		t.Errorf("newer schema: %v", err)
	}
	s.Close()
	for _, maintain := range []bool{true, false} {
		if _, err := Open(t.Context(), d.Options, StartOptions{Maintain: maintain, Days: []storage.Date{yesterday.Add(9)}}); !errcode.Is(err, errcode.StorageSchemaNewer) {
			t.Errorf("start on a newer schema: %v", err)
		}
	}
	if after := ddl(t, d); after != before {
		t.Error("a start on a newer schema changed it")
	}
}

// Requirements: 003/FR-022
func TestMigrateTogether(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	day := storage.DateOf(time.Now())
	ms := []*Maintenance{d.maintenance(t), d.maintenance(t), d.maintenance(t)}
	total := make([]int, len(ms))
	var wg sync.WaitGroup
	for i, m := range ms {
		wg.Go(func() {
			n, err := m.Migrate(t.Context())
			if err != nil {
				t.Error(err)
			}
			total[i] = n
			if err := m.Prepare(t.Context(), day, day.Add(1)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if total[0]+total[1]+total[2] != KnownSchema() {
		t.Errorf("applied %v", total)
	}
	if days, err := ms[0].Days(t.Context()); err != nil || len(days) != 2*len(storage.DayTypes) {
		t.Errorf("%d days, %v", len(days), err)
	}
}

// Requirements: 003/FR-022, 003/FR-037
func TestPendingWithoutCredential(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	if _, err := Open(t.Context(), d.Options, StartOptions{}); !errcode.Is(err, errcode.StorageMigrationsPending) {
		t.Errorf("start: %v", err)
	}
	if got := ddl(t, d); got != "" {
		t.Errorf("created %s", got)
	}
	m := d.maintenance(t)
	if _, err := m.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), d.Options, StartOptions{})
	if err != nil {
		t.Fatalf("migrated by the other role: %v", err)
	}
	s.Close()
}

// Requirements: 003/FR-022
func TestMigrationFiles(t *testing.T) {
	t.Parallel()
	if _, err := loadMigrations(fstest.MapFS{"migrations/0002_x.sql": &fstest.MapFile{}}); err == nil {
		t.Error("a gap was accepted")
	}
	files, _ := fs.Glob(embedded, "migrations/*.sql")
	for _, f := range files {
		if b, _ := fs.ReadFile(embedded, f); !strings.HasPrefix(string(b), "-- SPDX-FileCopyrightText") {
			t.Errorf("%s has no license header", f)
		}
	}
}
