// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

//go:embed migrations/*.sql
var embedded embed.FS

// migration is one numbered SQL file.
type migration struct {
	version int
	name    string
	sql     string
}

// loadMigrations reads migrations/NNNN_name.sql, numbered from 1 without
// gaps.
func loadMigrations(f fs.FS) ([]migration, error) {
	files, err := fs.Glob(f, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	var out []migration
	for i, p := range files {
		num, name, _ := strings.Cut(strings.TrimSuffix(path.Base(p), ".sql"), "_")
		v, err := strconv.Atoi(num)
		if err != nil || v != i+1 {
			return nil, fmt.Errorf("migration %s: expected number %d", p, i+1)
		}
		b, err := fs.ReadFile(f, p)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: v, name: name, sql: string(b)})
	}
	return out, nil
}

// querier is a connection or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// storedVersion returns the applied schema version, 0 for a database
// without one. The catalog is read directly: to_regclass would fail for a
// role without rights on the schema.
func storedVersion(ctx context.Context, q querier) (int, error) {
	var exists bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'ops' AND c.relname = 'schema_version')").Scan(&exists)
	if err != nil || !exists {
		return 0, err
	}
	var v int
	err = q.QueryRow(ctx, "SELECT coalesce(max(version), 0) FROM ops.schema_version").Scan(&v)
	return v, err
}

// Maintenance is a connection of the maintenance role. It is opened for
// one job and then closed.
type Maintenance struct {
	o          Options
	conn       *pgx.Conn
	migrations []migration
}

var _ storage.Maintainer = (*Maintenance)(nil)

// OpenMaintenance connects with the maintenance role.
func OpenMaintenance(ctx context.Context, o Options) (*Maintenance, error) {
	o = o.withDefaults()
	ms, err := loadMigrations(embedded)
	if err != nil {
		return nil, err
	}
	conn, err := o.connect(ctx, RoleMaintenance)
	if err != nil {
		return nil, err
	}
	return &Maintenance{o: o, conn: conn, migrations: ms}, nil
}

// Close ends the connection.
func (m *Maintenance) Close() { closeConn(m.conn) }

// Version implements storage.Maintainer.
func (m *Maintenance) Version(ctx context.Context) (stored, known int, err error) {
	stored, err = storedVersion(ctx, m.conn)
	return stored, len(m.migrations), classify(err)
}

// locked runs fn in a transaction that excludes other changes to the
// schema and to the days, by this or another process.
func (m *Maintenance) locked(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, m.conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, $2)", lockClass, lockMigrate); err != nil {
			return err
		}
		return fn(tx)
	})
}

// Migrate implements storage.Maintainer. Each migration is one transaction
// together with its row in ops.schema_version and the rights of the roles.
func (m *Maintenance) Migrate(ctx context.Context) (int, error) {
	applied := 0
	for {
		more := false
		pending := 0
		err := m.locked(ctx, func(tx pgx.Tx) error {
			v, err := storedVersion(ctx, tx)
			if err != nil {
				return err
			}
			if v > len(m.migrations) {
				return errcode.New(errcode.StorageSchemaNewer, v, len(m.migrations))
			}
			if v == len(m.migrations) {
				return nil
			}
			next := m.migrations[v]
			pending = next.version
			if _, err := tx.Exec(ctx, next.sql); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO ops.schema_version (version, name, binary_version) VALUES ($1, $2, $3)", next.version, next.name, storage.BinaryVersion()); err != nil {
				return err
			}
			if err := grant(ctx, tx, m.o.WriterRole, m.o.ReaderRole); err != nil {
				return err
			}
			more = true
			return nil
		})
		switch _, coded := errors.AsType[*errcode.Error](err); {
		case err != nil && !coded && pending > 0:
			return applied, errcode.Wrap(errcode.StorageMigrationFailed, err, pending)
		case err != nil:
			return applied, classify(err)
		case !more:
			return applied, nil
		}
		applied++
	}
}
