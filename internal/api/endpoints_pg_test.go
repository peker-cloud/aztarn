// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package api

import (
	"testing"

	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

func TestMain(m *testing.M) { pg.Main(m) }

func openPostgres(t *testing.T, days ...storage.Date) (backend, storage.Maintainer) {
	t.Helper()
	r := pg.NewRoles(t)
	o := postgres.Options{
		DSN: func(x postgres.Role) (string, error) {
			return map[postgres.Role]string{postgres.RoleWriter: r.Writer, postgres.RoleReader: r.Reader, postgres.RoleMaintenance: r.Maintenance}[x], nil
		},
		WriterRole: r.WriterRole, ReaderRole: r.ReaderRole,
	}
	s, err := postgres.Open(t.Context(), o, postgres.StartOptions{Maintain: true, Days: days})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	m, err := postgres.OpenMaintenance(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return s, m
}

// Requirements: 004/FR-010, 004/FR-014, 004/FR-020, 004/FR-021, 004/FR-030, 004/FR-035, 006/FR-015, 006/FR-037
func TestEndpointsOnPostgres(t *testing.T) {
	for name, test := range map[string]func(*testing.T, opener){"Search": testCalls, "Open": testOpen, "Transactions": testTransactions, "Aggregates": testAggregates, "Analysis": testAnalysis, "Quality": testQuality, "Concurrency": testConcurrency, "Findings": testFindings} {
		t.Run(name, func(t *testing.T) { t.Parallel(); test(t, openPostgres) })
	}
}
