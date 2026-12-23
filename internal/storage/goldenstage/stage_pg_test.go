// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package goldenstage

import (
	"testing"

	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

func TestMain(m *testing.M) { pg.Main(m) }

// Requirements: 003/FR-001, 003/FR-002, 003/FR-025
func TestGoldenCallsReadBack(t *testing.T) {
	db := pg.NewRoles(t)
	o := postgres.Options{
		DSN: func(r postgres.Role) (string, error) {
			return map[postgres.Role]string{postgres.RoleWriter: db.Writer, postgres.RoleReader: db.Reader, postgres.RoleMaintenance: db.Maintenance}[r], nil
		},
		WriterRole: db.WriterRole, ReaderRole: db.ReaderRole,
	}
	readBack(t, func(days []storage.Date) store {
		s, err := postgres.Open(t.Context(), o, postgres.StartOptions{Maintain: true, Days: days})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s
	})
}
