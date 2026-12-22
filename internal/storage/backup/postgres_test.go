// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package backup

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

func TestMain(m *testing.M) { pg.Main(m) }

func init() {
	engines["postgres"] = func(t *testing.T, h *host) string {
		db := pg.NewRoles(t)
		h.Env.Getenv = func(k string) string {
			return map[string]string{"DB_W": db.Writer, "DB_R": db.Reader, "DB_M": db.Maintenance}[k]
		}
		h.open = func(t *testing.T, days ...storage.Date) *store {
			t.Helper()
			s, err := postgres.Open(t.Context(), postgres.FromConfig(func() *config.Config { return h.Config }, h.Env, clock.Real(), metrics.New()), postgres.StartOptions{Maintain: true, Days: days})
			if err != nil {
				t.Fatal(err)
			}
			return &store{Writer: s.Writer, Reader: s.Reader, close: s.Close}
		}
		h.jobs = func(t *testing.T) (kinds string) {
			t.Helper()
			c, err := pgx.Connect(t.Context(), db.Maintenance)
			if err == nil {
				defer c.Close(t.Context())
				err = c.QueryRow(t.Context(), strings.Replace(jobsSQL, "storage_job", "ops.storage_job", 1)).Scan(&kinds)
			}
			if err != nil {
				t.Fatal(err)
			}
			return kinds
		}
		return fmt.Sprintf("  postgres:\n    writer: {dsn_env: DB_W}\n    reader: {dsn_env: DB_R}\n    maintenance: {dsn_env: DB_M}\n    roles: {writer: %s, reader: %s}\n  disk: {max_bytes: 1GiB}\n", db.WriterRole, db.ReaderRole)
	}
}
