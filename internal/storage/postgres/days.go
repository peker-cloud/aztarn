// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peker-cloud/aztarn/internal/storage"
)

// dayTables are the tables of each data type, all partitioned by day.
var dayTables = map[storage.DayType][]string{
	storage.TypeCall:        {"call"},
	storage.TypeDetail:      {"call_detail", "call_addition"},
	storage.TypeMinute:      {"minute_aggregate"},
	storage.TypeNonInvite:   {"non_invite_aggregate"},
	storage.TypeNonInviteTx: {"non_invite_tx"},
}

// partition is the table of one day. Its name needs no quotes.
func partition(table string, d storage.Date) string {
	return "calls." + table + "_" + d.Time().Format("20060102")
}

func pgDate(d storage.Date) pgtype.Date { return pgtype.Date{Time: d.Time(), Valid: true} }

func dayStrings(days []storage.Date) []string {
	out := make([]string, len(days))
	for i, d := range days {
		out[i] = d.String()
	}
	return out
}

// Prepare implements storage.Maintainer. A day is created in one
// transaction for every type. Attaching a table does not block writers.
func (m *Maintenance) Prepare(ctx context.Context, days ...storage.Date) error {
	for _, d := range days {
		err := m.locked(ctx, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, "SELECT type FROM ops.storage_day WHERE day = $1", pgDate(d))
			if err != nil {
				return err
			}
			have, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			for _, t := range storage.DayTypes {
				if slices.Contains(have, string(t)) {
					continue
				}
				for _, table := range dayTables[t] {
					if err := createPartition(ctx, tx, table, d); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, "INSERT INTO ops.storage_day (type, day, state, origin, prepared_at) VALUES ($1, $2, 'prepared', 'live', $3)", string(t), pgDate(d), m.o.Clock.Now()); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return classify(fmt.Errorf("preparing %s: %w", d, err))
		}
	}
	return nil
}

func createPartition(ctx context.Context, tx pgx.Tx, table string, d storage.Date) error {
	p := partition(table, d)
	// Autovacuum would freeze a growing day again and again; a complete
	// day is frozen once. Statistics are still collected.
	_, err := tx.Exec(ctx, fmt.Sprintf(
		"CREATE TABLE %[1]s (LIKE calls.%[2]s INCLUDING DEFAULTS INCLUDING CONSTRAINTS INCLUDING STORAGE)"+
			" WITH (autovacuum_vacuum_insert_threshold = -1, toast.autovacuum_vacuum_insert_threshold = -1);\n"+
			"ALTER TABLE calls.%[2]s ATTACH PARTITION %[1]s FOR VALUES IN ('%[3]s')", p, table, d))
	return err
}

// Freeze implements storage.Maintainer.
func (m *Maintenance) Freeze(ctx context.Context, t storage.DayType, d storage.Date) error {
	var rows, bytes int64
	for _, table := range dayTables[t] {
		p := partition(table, d)
		if _, err := m.conn.Exec(ctx, "VACUUM (FREEZE, ANALYZE) "+p); err != nil {
			return classify(err)
		}
		var n, b int64
		if err := m.conn.QueryRow(ctx, "SELECT count(*), pg_total_relation_size($1::text::regclass) FROM "+p, p).Scan(&n, &b); err != nil {
			return classify(err)
		}
		rows, bytes = rows+n, bytes+b
	}
	_, err := m.conn.Exec(ctx, "UPDATE ops.storage_day SET state = 'frozen', rows = $3, bytes = $4, frozen_at = $5 WHERE type = $1 AND day = $2 AND state = 'prepared'",
		string(t), pgDate(d), rows, bytes, m.o.Clock.Now())
	return classify(err)
}

// MarkArchived implements storage.Maintainer.
func (m *Maintenance) MarkArchived(ctx context.Context, t storage.DayType, d storage.Date, checksum [32]byte) error {
	tag, err := m.conn.Exec(ctx, "UPDATE ops.storage_day SET state = 'archived', archived_at = $3, archive_checksum = $4 WHERE type = $1 AND day = $2 AND state IN ('frozen', 'archived')",
		string(t), pgDate(d), m.o.Clock.Now(), checksum[:])
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s of %s is not frozen", storage.ErrInvalid, t, d)
	}
	return classify(err)
}

// dropLockTimeout keeps a drop from waiting behind a long read while
// writers queue behind it.
const dropLockTimeout = "2s"

// Drop implements storage.Maintainer: the tables of the day are detached
// without blocking writers and then dropped, without deleting rows.
func (m *Maintenance) Drop(ctx context.Context, t storage.DayType, d storage.Date, reason storage.DropReason) error {
	if _, err := m.conn.Exec(ctx, "SET lock_timeout = '"+dropLockTimeout+"'"); err != nil {
		return classify(err)
	}
	for _, table := range dayTables[t] {
		p := partition(table, d)
		var attached, interrupted bool
		err := m.conn.QueryRow(ctx, "SELECT count(*) > 0, coalesce(bool_or(inhdetachpending), false) FROM pg_inherits WHERE inhrelid = to_regclass($1)", p).Scan(&attached, &interrupted)
		if err != nil {
			return classify(err)
		}
		if attached {
			how := "CONCURRENTLY"
			if interrupted {
				how = "FINALIZE"
			}
			if _, err := m.conn.Exec(ctx, fmt.Sprintf("ALTER TABLE calls.%s DETACH PARTITION %s %s", table, p, how)); err != nil {
				return classify(err)
			}
		}
		if _, err := m.conn.Exec(ctx, "DROP TABLE IF EXISTS "+p); err != nil {
			return classify(err)
		}
	}
	tag, err := m.conn.Exec(ctx, "UPDATE ops.storage_day SET state = 'dropped', dropped_at = $3, drop_reason = $4 WHERE type = $1 AND day = $2",
		string(t), pgDate(d), m.o.Clock.Now(), string(reason))
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s of %s was never stored", storage.ErrInvalid, t, d)
	}
	return classify(err)
}

// Measure implements storage.Maintainer.
func (m *Maintenance) Measure(ctx context.Context) (map[storage.DayType]int64, error) {
	return measure(ctx, m.conn)
}

// measure needs no rights on the tables.
func measure(ctx context.Context, q querier) (map[storage.DayType]int64, error) {
	rows, err := q.Query(ctx, "SELECT p.relname::text, coalesce(sum(pg_total_relation_size(i.inhrelid)), 0)::bigint"+
		" FROM pg_class p JOIN pg_namespace n ON n.oid = p.relnamespace LEFT JOIN pg_inherits i ON i.inhparent = p.oid"+
		" WHERE n.nspname = 'calls' AND p.relkind = 'p' GROUP BY 1")
	if err != nil {
		return nil, classify(err)
	}
	sizes := map[string]int64{}
	var name string
	var n int64
	if _, err := pgx.ForEachRow(rows, []any{&name, &n}, func() error { sizes[name] = n; return nil }); err != nil {
		return nil, classify(err)
	}
	out := map[storage.DayType]int64{}
	for t, tables := range dayTables {
		for _, table := range tables {
			out[t] += sizes[table]
		}
	}
	return out, nil
}

// Days implements storage.Maintainer.
func (m *Maintenance) Days(ctx context.Context) ([]storage.Day, error) { return listDays(ctx, m.conn) }

var dayColumns = strings.Join([]string{
	"type", "day", "state", "origin", "min_start", "max_start", "rows", "bytes",
	"prepared_at", "frozen_at", "archived_at", "dropped_at", "expires_at", "archive_checksum", "coalesce(drop_reason, '')",
}, ", ")

func listDays(ctx context.Context, q querier) ([]storage.Day, error) {
	rows, err := q.Query(ctx, "SELECT "+dayColumns+" FROM ops.storage_day ORDER BY day, type")
	if err != nil {
		return nil, classify(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (d storage.Day, err error) {
		var day time.Time
		err = r.Scan(&d.Type, &day, &d.State, &d.Origin, &d.MinStart, &d.MaxStart, &d.Rows, &d.Bytes,
			&d.PreparedAt, &d.FrozenAt, &d.ArchivedAt, &d.DroppedAt, &d.ExpiresAt, &d.Checksum, &d.DropReason)
		d.Day = storage.DateOf(day)
		return d, err
	})
	return out, classify(err)
}
