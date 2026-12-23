// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

// The SQL of the installation page creates a database that the collector
// accepts, and repairs rights that somebody changed.
//
// Requirements: 003/FR-007
func TestDocumentedScripts(t *testing.T) {
	blocks := func(lang string) (sql []string) {
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", lang, "installation", "database.md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile("(?s)```sql\r?\n(.*?)```").FindAllStringSubmatch(string(b), -1) {
			sql = append(sql, strings.ReplaceAll(m[1], "\r", ""))
		}
		return sql
	}
	sql := blocks("en")
	if len(sql) != 2 || !slices.Equal(sql, blocks("es")) {
		t.Fatalf("%d SQL blocks, or the translation differs", len(sql))
	}

	today := storage.DateOf(time.Now())
	// Roles belong to the server: they get names of their own.
	var b [6]byte
	_, _ = rand.Read(b[:])
	suffix := "_" + hex.EncodeToString(b[:])
	names := strings.NewReplacer("aztarn_maintenance", "aztarn_m"+suffix, "aztarn_writer", "aztarn_w"+suffix, "aztarn_reader", "aztarn_r"+suffix, "DATABASE aztarn", "DATABASE aztarn_doc"+suffix)
	server := &database{Roles: pg.NewRoles(t)}
	admin := server.as(t, server.Admin)
	exec := func(c *pgx.Conn, script string) {
		t.Helper()
		// One statement after another, as psql does.
		for s := range strings.SplitSeq(names.Replace(script), ";") {
			if _, err := c.Exec(t.Context(), s); err != nil {
				t.Fatalf("%s: %v", s, err)
			}
		}
	}
	password := "pw-" + rand.Text()
	t.Cleanup(func() {
		ctx := context.Background()
		c, err := pgx.Connect(ctx, server.Admin)
		if err != nil {
			return
		}
		defer c.Close(ctx)
		for _, s := range []string{"DROP DATABASE IF EXISTS aztarn_doc" + suffix + " WITH (FORCE)", "DROP ROLE IF EXISTS aztarn_maintenance, aztarn_writer, aztarn_reader"} {
			if _, err := c.Exec(ctx, names.Replace(s)); err != nil {
				t.Error(err)
			}
		}
	})
	exec(admin, sql[0])
	dsn := map[Role]string{}
	for r, name := range map[Role]string{RoleMaintenance: "aztarn_maintenance", RoleWriter: "aztarn_writer", RoleReader: "aztarn_reader"} {
		name = names.Replace(name)
		if _, err := admin.Exec(t.Context(), "ALTER ROLE "+name+" PASSWORD '"+password+"'"); err != nil { // \password
			t.Fatal(err)
		}
		c := admin.Config()
		u := url.URL{Scheme: "postgres", User: url.UserPassword(name, password), Path: "/aztarn_doc" + suffix}
		u.RawQuery = url.Values{"host": {c.Host}, "port": {strconv.Itoa(int(c.Port))}, "sslmode": {"disable"}}.Encode()
		dsn[r] = u.String()
	}
	o := Options{
		DSN:        func(r Role) (string, error) { return dsn[r], nil },
		WriterRole: names.Replace("aztarn_writer"), ReaderRole: names.Replace("aztarn_reader"), Metrics: metrics.New(),
	}
	s, err := Open(t.Context(), o, StartOptions{Maintain: true, Days: []storage.Date{today}})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	differences := func() (n int) {
		for _, r := range []Role{RoleMaintenance, RoleWriter, RoleReader} {
			rep := CheckRole(t.Context(), o, r)
			if !rep.Connected {
				t.Fatalf("%s: %+v", r, rep)
			}
			n += len(rep.Rights)
		}
		return n
	}
	if n := differences(); n != 0 {
		t.Errorf("%d differences after the installation", n)
	}

	owner := server.as(t, dsn[RoleMaintenance])
	exec(owner, "REVOKE INSERT ON calls.call FROM aztarn_writer; REVOKE USAGE ON SCHEMA ops FROM aztarn_reader; GRANT CREATE ON SCHEMA calls TO aztarn_writer;"+
		"GRANT DELETE ON calls.call_detail TO aztarn_writer; GRANT UPDATE (state) ON ops.storage_day TO aztarn_writer; GRANT DELETE ON "+partition("call", today)+" TO PUBLIC;"+
		"REVOKE ALL ON ops.storage_day FROM aztarn_reader")
	if n := differences(); n < 7 {
		t.Errorf("only %d differences after the changes", n)
	}
	exec(owner, sql[1])
	if n := differences(); n != 0 {
		t.Errorf("%d differences after the script", n)
	}
}
