// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package archive_test

import (
	"fmt"
	"testing"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

func TestMain(m *testing.M) { pg.Main(m) }

func init() {
	engines["postgres"] = engine{
		section: func(t *testing.T, s *site) string {
			db, get := pg.NewRoles(t), s.env.Getenv
			vars := map[string]string{"DB_W": db.Writer, "DB_R": db.Reader, "DB_M": db.Maintenance}
			s.env.Getenv = func(k string) string {
				if v := vars[k]; v != "" {
					return v
				}
				return get(k)
			}
			return fmt.Sprintf("  postgres:\n    writer: {dsn_env: DB_W}\n    reader: {dsn_env: DB_R}\n    maintenance: {dsn_env: DB_M}\n    roles: {writer: %s, reader: %s}\n", db.WriterRole, db.ReaderRole)
		},
		open: func(t *testing.T, s *site, days []storage.Date) {
			o := postgres.FromConfig(func() *config.Config { return s.cfg }, s.env, clock.Real(), metrics.New())
			db, err := postgres.Open(t.Context(), o, postgres.StartOptions{Maintain: true, Days: days})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(db.Close)
			m, err := postgres.OpenMaintenance(t.Context(), o)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Close)
			s.Writer, s.Reader, s.m = db.Writer, db.Reader, m
			s.reopen = func(t *testing.T, d storage.Date) (storage.Rehydrator, string) {
				t.Helper()
				r, err := postgres.OpenRehydrator(t.Context(), o, d)
				if err != nil {
					t.Fatal(err)
				}
				return r, t.TempDir()
			}
		},
	}
}
