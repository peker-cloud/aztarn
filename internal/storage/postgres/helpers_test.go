// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

func TestMain(m *testing.M) { pg.Main(m) }

type database struct {
	pg.Roles
	Options
}

// newDatabase returns an empty database with its roles.
func newDatabase(t *testing.T) *database {
	t.Helper()
	d := &database{Roles: pg.NewRoles(t)}
	d.Options = Options{
		DSN: func(r Role) (string, error) {
			return map[Role]string{RoleWriter: d.Writer, RoleReader: d.Reader, RoleMaintenance: d.Maintenance}[r], nil
		},
		WriterRole: d.Roles.WriterRole, ReaderRole: d.Roles.ReaderRole, Metrics: metrics.New(),
	}
	return d
}

// as opens a connection that ends with the test.
func (d *database) as(t *testing.T, dsn string) *pgx.Conn {
	t.Helper()
	c, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

func (d *database) maintenance(t *testing.T) *Maintenance {
	t.Helper()
	m, err := OpenMaintenance(t.Context(), d.Options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

// open migrates, prepares today and the given days, and opens the storage.
func (d *database) open(t *testing.T, days ...storage.Date) *Store {
	t.Helper()
	s, err := Open(t.Context(), d.Options, StartOptions{Maintain: true, Days: append(days, storage.DateOf(time.Now()))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func value[T any](t *testing.T, c *pgx.Conn, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := c.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}
