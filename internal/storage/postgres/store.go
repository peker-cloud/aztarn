// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"

	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Store is the storage of a running collector.
type Store struct {
	*Writer
	*Reader
	Schema int // applied version
}

// Close ends every connection and releases the writer lock.
func (s *Store) Close() {
	s.Writer.Close()
	s.Reader.Close()
}

// StartOptions are what Open does besides connecting.
type StartOptions struct {
	// Maintain tells that a maintenance credential is configured: pending
	// migrations are applied and Days are prepared.
	Maintain bool
	Days     []storage.Date
	// Run, when it is set, does this work instead.
	Run func(ctx context.Context, m *Maintenance) error
}

// Open opens the storage before the collector listens (R-21): it connects,
// takes the writer lock, checks the schema version, migrates and prepares
// days with the maintenance role, and tests the rights of the roles.
// Errors carry AZ-1201 to AZ-1206.
func Open(ctx context.Context, o Options, s StartOptions) (*Store, error) {
	o = o.withDefaults()
	w, err := OpenWriter(ctx, o)
	if err != nil {
		return nil, startError(err)
	}
	st := &Store{Writer: w, Reader: NewReader(o)}
	if err := st.start(ctx, s); err != nil {
		st.Close()
		return nil, startError(err)
	}
	return st, nil
}

func (s *Store) start(ctx context.Context, o StartOptions) error {
	if o.Maintain {
		if err := s.maintain(ctx, o); err != nil {
			return err
		}
	}
	ms, err := loadMigrations(embedded)
	if err != nil {
		return err
	}
	stored, err := s.Writer.version(ctx)
	if err != nil {
		if sqlState(err) == codeNoPrivilege {
			return s.Writer.checkRights(ctx)
		}
		return err
	}
	if stored > len(ms) {
		return errcode.New(errcode.StorageSchemaNewer, stored, len(ms))
	}
	if stored < len(ms) {
		return errcode.New(errcode.StorageMigrationsPending, len(ms)-stored)
	}
	s.Schema = stored
	if err := s.Writer.checkRights(ctx); err != nil {
		return err
	}
	return s.Reader.checkRights(ctx)
}

func (s *Store) maintain(ctx context.Context, o StartOptions) error {
	m, err := OpenMaintenance(ctx, s.Writer.o)
	if err != nil {
		return err
	}
	defer m.Close()
	if o.Run != nil {
		return o.Run(ctx, m)
	}
	if _, err := m.Migrate(ctx); err != nil {
		return err
	}
	return m.Prepare(ctx, o.Days...)
}

// RoleReport is what storage check tells about one role.
type RoleReport struct {
	Role      Role     `json:"role"`
	User      string   `json:"user,omitempty"`
	Connected bool     `json:"connected"`
	Schema    int      `json:"schema"`
	Rights    []string `json:"rights"` // differences from the expected rights
	Error     string   `json:"error,omitempty"`
}

// CheckRole connects with a role and compares its rights, without the
// writer lock and without changing anything.
func CheckRole(ctx context.Context, o Options, role Role) RoleReport {
	rep := RoleReport{Role: role, Rights: []string{}}
	conn, err := o.withDefaults().connect(ctx, role)
	if err != nil {
		rep.Error = err.Error()
		return rep
	}
	defer closeConn(conn)
	rep.Connected = true
	name, diffs, err := roleProblems(ctx, conn, role)
	rep.User = name
	rep.Rights = append(rep.Rights, diffs...)
	if err == nil {
		rep.Schema, err = storedVersion(ctx, conn)
	}
	if err != nil {
		rep.Error = err.Error()
	}
	return rep
}

// KnownSchema is the schema version of this binary.
func KnownSchema() int {
	ms, err := loadMigrations(embedded)
	if err != nil {
		panic(err) // embedded files; covered by a test
	}
	return len(ms)
}
