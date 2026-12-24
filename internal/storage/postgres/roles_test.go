// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package postgres

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Each role is tried with every statement on every table of the catalog;
// the class of the table tells which may pass. A table that a later
// migration adds is covered without a new test.
//
// Requirements: 003/FR-005, 003/FR-007, 003/FR-009
func TestRolesByClass(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	m := d.maintenance(t)
	withNext(m, "CREATE TABLE ops.log (x int); COMMENT ON TABLE ops.log IS 'append-only: test'")
	if _, err := m.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	day := storage.DateOf(time.Now())
	if err := m.Prepare(t.Context(), day); err != nil {
		t.Fatal(err)
	}
	admin := d.as(t, d.Admin)
	tables, err := parentTables(t.Context(), admin)
	if err != nil || len(tables) != 10 {
		t.Fatalf("%d tables, %v", len(tables), err)
	}
	for _, day := range []string{partition("call", day), partition("call_detail", day)} {
		tables = append(tables, tableInfo{name: day, class: "single day"})
	}
	for role, dsn := range map[Role]string{RoleWriter: d.Writer, RoleReader: d.Reader} {
		conn := d.as(t, dsn)
		for _, tab := range tables {
			column := value[string](t, admin, "SELECT attname::text FROM pg_attribute WHERE attrelid = $1::text::regclass AND attnum > 0 AND attidentity = '' ORDER BY attnum LIMIT 1", tab.name)
			for right, sql := range map[string]string{
				"SELECT":   "SELECT * FROM " + tab.name + " LIMIT 0",
				"INSERT":   "INSERT INTO " + tab.name + " DEFAULT VALUES",
				"UPDATE":   fmt.Sprintf("UPDATE %s SET %s = NULL WHERE false", tab.name, column),
				"DELETE":   "DELETE FROM " + tab.name,
				"TRUNCATE": "TRUNCATE " + tab.name,
				"DROP":     "DROP TABLE " + tab.name,
				"ALTER":    "ALTER TABLE " + tab.name + " ADD COLUMN y int",
			} {
				_, err := conn.Exec(t.Context(), sql)
				refused := sqlState(err) == codeNoPrivilege
				if want := slices.Contains(classRights[tab.class][role], right); want == refused {
					t.Errorf("%s: %s on %s (%s): %v", role, right, tab.name, tab.class, err)
				}
			}
		}
		if _, err := conn.Exec(t.Context(), "CREATE TABLE calls.mine (x int)"); sqlState(err) != codeNoPrivilege {
			t.Errorf("%s created a table: %v", role, err)
		}
	}

	// The writer extends the start range of a day and cannot change more.
	w := d.as(t, d.Writer)
	if tag, err := w.Exec(t.Context(), "UPDATE ops.storage_day SET min_start = now(), max_start = now() WHERE type = 'call' AND day = $1", pgDate(day)); err != nil || tag.RowsAffected() != 1 {
		t.Errorf("start range: %v", err)
	}
	for _, set := range []string{"state = 'archived'", "archived_at = now()", "origin = 'rehydrated'", "expires_at = now()", "day = day - 1"} {
		if _, err := w.Exec(t.Context(), "UPDATE ops.storage_day SET "+set); sqlState(err) != codeNoPrivilege {
			t.Errorf("the writer set %s: %v", set, err)
		}
	}
	if _, err := w.Exec(t.Context(), "UPDATE ops.storage_day SET min_start = now() WHERE type = 'call' RETURNING *"); err != nil {
		t.Errorf("reading days: %v", err)
	}
}

// Requirements: 003/FR-007
func TestRoleRights(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	d.open(t).Close()
	admin := d.as(t, d.Admin)
	w, r := pgx.Identifier{d.Roles.WriterRole}.Sanitize(), pgx.Identifier{d.Roles.ReaderRole}.Sanitize()
	for _, c := range []struct{ change, undo, want string }{
		{"REVOKE INSERT ON calls.call FROM " + w, "GRANT INSERT ON calls.call TO " + w, "cannot INSERT on calls.call"},
		{"REVOKE UPDATE (max_start) ON ops.storage_day FROM " + w, "GRANT UPDATE (max_start) ON ops.storage_day TO " + w, "cannot UPDATE ops.storage_day.max_start"},
		{"REVOKE SELECT ON calls.call_detail FROM " + r, "GRANT SELECT ON calls.call_detail TO " + r, "cannot SELECT on calls.call_detail"},
		{"REVOKE USAGE ON SCHEMA calls FROM " + r, "GRANT USAGE ON SCHEMA calls TO " + r, "cannot use schema calls"},
		{"REVOKE USAGE ON SCHEMA ops FROM " + w, "GRANT USAGE ON SCHEMA ops TO " + w, "cannot use schema ops"},
		{"GRANT DELETE ON calls.call TO " + w, "REVOKE DELETE ON calls.call FROM " + w, "can DELETE on calls.call"},
		{"GRANT UPDATE (state) ON ops.storage_day TO " + w, "REVOKE UPDATE (state) ON ops.storage_day FROM " + w, "can UPDATE ops.storage_day.state"},
		{"GRANT INSERT ON calls.call TO " + r, "REVOKE INSERT ON calls.call FROM " + r, "can INSERT on calls.call"},
		{"GRANT CREATE ON SCHEMA calls TO " + r, "REVOKE CREATE ON SCHEMA calls FROM " + r, "can create tables in schema calls"},
		{"GRANT DELETE ON " + partition("call", storage.DateOf(time.Now())) + " TO " + w, "REVOKE DELETE ON " + partition("call", storage.DateOf(time.Now())) + " FROM " + w, "has rights on 1 tables of single days"},
		{"ALTER ROLE " + w + " SUPERUSER", "ALTER ROLE " + w + " NOSUPERUSER", "it is a superuser"},
	} {
		if _, err := admin.Exec(t.Context(), c.change); err != nil {
			t.Fatal(err)
		}
		_, err := openNext(t, d.Options)
		if !errcode.Is(err, errcode.StorageRoleRights) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.change, err)
		}
		if _, err := admin.Exec(t.Context(), c.undo); err != nil {
			t.Fatal(err)
		}
	}
	for _, role := range []Role{RoleWriter, RoleReader, RoleMaintenance} {
		if rep := CheckRole(t.Context(), d.Options, role); !rep.Connected || len(rep.Rights) != 0 || rep.Error != "" || rep.Schema != KnownSchema() {
			t.Errorf("%+v", rep)
		}
	}
	d.Maintenance = d.Writer
	if rep := CheckRole(t.Context(), d.Options, RoleMaintenance); len(rep.Rights) != 2 {
		t.Errorf("writer as maintenance: %+v", rep)
	}

	missing := newDatabase(t)
	missing.Options.ReaderRole = "aztarn_nobody"
	if _, err := missing.maintenance(t).Migrate(t.Context()); !errcode.Is(err, errcode.StorageRoleRights) || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing role: %v", err)
	}
	if got := ddl(t, missing); got != "" {
		t.Errorf("a refused migration left %s", got)
	}
}

// openNext opens a storage whose writer just closed it: the server ends the
// session, which holds the lock of the writer, a moment later.
func openNext(t *testing.T, o Options) (*Store, error) {
	t.Helper()
	for start := time.Now(); ; {
		s, err := Open(t.Context(), o, StartOptions{})
		if !errcode.Is(err, errcode.StorageOtherWriter) || time.Since(start) > 10*time.Second {
			return s, err
		}
		time.Sleep(20 * time.Millisecond) //aztarn:allow-sleep a real server ends a session
	}
}

// Requirements: 003/FR-034
func TestOneWriter(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	s := d.open(t)
	if _, err := Open(t.Context(), d.Options, StartOptions{Maintain: true}); !errcode.Is(err, errcode.StorageOtherWriter) {
		t.Errorf("second writer: %v", err)
	}
	if err := s.Ready(t.Context()); err != nil {
		t.Errorf("the first one is not ready: %v", err)
	}
	s.Close()
	next, err := openNext(t, d.Options)
	if err != nil {
		t.Fatalf("after the first one stopped: %v", err)
	}
	next.Close()
}

// Requirements: 003/FR-032
func TestConnectionRefusals(t *testing.T) {
	t.Parallel()
	const secret = "do-not-print-me"
	for name, dsn := range map[string]string{
		"remote without verification": "postgres://u:" + secret + "@db.example.com/aztarn?sslmode=require",
		"nobody listens":              "postgres://u:" + secret + "@127.0.0.1:1/aztarn?sslmode=disable",
		"not valid":                   "postgres://u:" + secret + "@[::1/x",
	} {
		o := Options{DSN: func(Role) (string, error) { return dsn, nil }}
		_, err := Open(t.Context(), o, StartOptions{})
		if !errcode.Is(err, errcode.StorageUnreachable) || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: accepted, or the password is in the message", name)
		}
		if _, err := NewReader(o).Days(t.Context()); !errors.Is(err, storage.ErrUnavailable) {
			t.Errorf("%s: read: %v", name, err)
		}
	}
	// A changed credential is used by the next connection.
	d := newDatabase(t)
	s := d.open(t)
	good := d.Writer
	d.Writer = "postgres://nobody:" + secret + "@127.0.0.1:1/x?sslmode=disable"
	closeConn(s.Writer.conn)
	if err := s.Ready(t.Context()); !errors.Is(err, storage.ErrUnavailable) {
		t.Errorf("old credential: %v", err)
	}
	d.Writer = good
	if err := s.Ready(t.Context()); err != nil {
		t.Errorf("new credential: %v", err)
	}
}
