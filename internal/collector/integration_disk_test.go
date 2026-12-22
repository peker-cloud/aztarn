// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage && !integration

package collector

import (
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

func postgresDB(t *testing.T) *testDB {
	r := pg.NewRoles(t)
	options := func(cfg *config.Config) postgres.Options {
		return postgres.FromConfig(func() *config.Config { return cfg }, config.HostEnv(), clock.Real(), metrics.New())
	}
	return &testDB{
		config: func(t *testing.T) (*config.Config, string) { return postgresConfig(t, r) },
		open: func(t *testing.T, cfg *config.Config, d storage.Date) (storage.Writer, func()) {
			s, err := postgres.Open(t.Context(), options(cfg), postgres.StartOptions{Maintain: true, Days: []storage.Date{d, storage.DateOf(time.Now())}})
			if err != nil {
				t.Fatal(err)
			}
			return s, s.Close
		},
		size: func(t *testing.T, cfg *config.Config) int64 {
			s := postgres.NewReader(options(cfg))
			defer s.Close()
			n, err := total(s.Measure(t.Context()))
			if err != nil {
				t.Fatal(err)
			}
			return n
		},
		sum: func(t *testing.T, expr, table, where string) int {
			schema := "calls."
			if table == "storage_day" {
				schema = "ops."
			}
			return count(t, r.Admin, "SELECT coalesce(sum("+expr+"), 0) FROM "+schema+table+" WHERE "+where)
		},
	}
}

// Requirements: 003/FR-012
func TestDiskFull(t *testing.T) { checkDiskFull(t, postgresDB(t)) }

// Requirements: 003/FR-012, 003/FR-033
func TestDiskReload(t *testing.T) { checkDiskReload(t, postgresDB(t)) }

// Requirements: 003/FR-035
func TestDiskEarlyDrop(t *testing.T) { checkDiskEarlyDrop(t, postgresDB(t)) }

// Requirements: 003/FR-026
func TestStoreNonInvite(t *testing.T) { checkStoreNonInvite(t, postgresDB(t)) }
