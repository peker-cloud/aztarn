// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"errors"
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
	storage.TypeCall:          {"call"},
	storage.TypeDetail:        {"call_detail", "call_addition"},
	storage.TypeMinute:        {"minute_aggregate", "quality_quarter"},
	storage.TypeNonInvite:     {"non_invite_aggregate"},
	storage.TypeNonInviteTx:   {"non_invite_tx"},
	storage.TypeQualityMinute: {"quality_minute"},
	storage.TypeFindingAck:    {"finding_ack"},
	storage.TypeLegLink:       {"leg_link"},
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
	_, err := tx.Exec(ctx, dayTableSQL(table, d)+fmt.Sprintf("ALTER TABLE calls.%s ATTACH PARTITION %s FOR VALUES IN ('%s')", table, p, d))
	return err
}

// dayTableSQL creates the table of a day, not attached yet.
func dayTableSQL(table string, d storage.Date) string {
	return fmt.Sprintf("CREATE TABLE %s (LIKE calls.%s INCLUDING DEFAULTS INCLUDING CONSTRAINTS INCLUDING STORAGE)"+
		" WITH (autovacuum_vacuum_insert_threshold = -1, toast.autovacuum_vacuum_insert_threshold = -1);\n", partition(table, d), table)
}

// Freeze implements storage.Maintainer. The day is vacuumed once, when
// nothing is written to it any more.
func (m *Maintenance) Freeze(ctx context.Context, t storage.DayType, d storage.Date) (storage.DaySize, error) {
	var s storage.DaySize
	var state storage.DayState
	var bytes *int64
	err := m.conn.QueryRow(ctx, "SELECT state, rows, bytes FROM ops.storage_day WHERE type = $1 AND day = $2", string(t), pgDate(d)).Scan(&state, &s.Rows, &bytes)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || err == nil && state == storage.DayDropped:
		return s, fmt.Errorf("%w: %s of %s is not stored", storage.ErrInvalid, t, d)
	case err != nil:
		return s, classify(err)
	case state != storage.DayPrepared:
		if bytes != nil {
			s.Bytes = *bytes
		}
		return s, nil
	}
	s.Rows = new(int64)
	whole := storage.TablesOf(t) == nil
	for _, table := range dayTables[t] {
		p := partition(table, d)
		if _, err := m.conn.Exec(ctx, "VACUUM (FREEZE, ANALYZE) "+p); err != nil {
			return s, classify(err)
		}
		var n, b int64
		if err := m.conn.QueryRow(ctx, "SELECT count(*), pg_total_relation_size($1::text::regclass) FROM "+p, p).Scan(&n, &b); err != nil {
			return s, classify(err)
		}
		if whole || storage.InArchive(table) { // the archive compares the rows that it reads
			*s.Rows += n
		}
		s.Bytes += b
	}
	_, err = m.conn.Exec(ctx, "UPDATE ops.storage_day SET state = 'frozen', rows = $3, bytes = $4, frozen_at = $5 WHERE type = $1 AND day = $2 AND state = 'prepared'",
		string(t), pgDate(d), *s.Rows, s.Bytes, m.o.Clock.Now())
	return s, classify(err)
}

// MarkArchived implements storage.Maintainer.
func (m *Maintenance) MarkArchived(ctx context.Context, t storage.DayType, d storage.Date, checksum [32]byte, entry []byte) error {
	tag, err := m.conn.Exec(ctx, "UPDATE ops.storage_day SET state = 'archived', archived_at = $3, archive_checksum = $4, archive_entry = $5 WHERE type = $1 AND day = $2 AND state IN ('frozen', 'archived')",
		string(t), pgDate(d), m.o.Clock.Now(), checksum[:], string(entry))
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s of %s is not frozen", storage.ErrInvalid, t, d)
	}
	return classify(err)
}

// A drop gives up its lock request before writers queue behind it for
// long, and tries again.
const (
	dropLockTimeout = 2 * time.Second
	dropTries       = 3
	dropPause       = time.Second
)

// Drop implements storage.Maintainer: the tables of the day are detached
// without blocking writers and then dropped, without deleting rows.
func (m *Maintenance) Drop(ctx context.Context, t storage.DayType, d storage.Date, reason storage.DropReason) (storage.DaySize, error) {
	for try := 1; ; try++ {
		s, err := m.drop(ctx, t, d, reason)
		if err == nil || try == dropTries || sqlState(err) != codeLockTimeout {
			return s, classify(err)
		}
		pause := m.o.Clock.NewTimer(dropPause)
		select {
		case <-pause.C():
		case <-ctx.Done():
			pause.Stop()
			return s, ctx.Err()
		}
	}
}

func (m *Maintenance) drop(ctx context.Context, t storage.DayType, d storage.Date, reason storage.DropReason) (s storage.DaySize, err error) {
	if _, err := m.conn.Exec(ctx, fmt.Sprintf("SET lock_timeout = %d", dropLockTimeout.Milliseconds())); err != nil {
		return s, err
	}
	defer func() {
		if _, rerr := m.conn.Exec(ctx, "RESET lock_timeout"); err == nil {
			err = rerr
		}
	}()
	tables := make([]string, len(dayTables[t]))
	for i, table := range dayTables[t] {
		tables[i] = partition(table, d)
	}
	// The day closes for the writer before its first table disappears:
	// records that waited go to the current day. The size stays recorded
	// when a drop needs several tries. The update waits for a batch that is
	// being written.
	var state storage.DayState
	err = m.conn.QueryRow(ctx, "UPDATE ops.storage_day SET state = CASE state WHEN 'prepared' THEN 'frozen' ELSE state END,"+
		" bytes = coalesce(bytes, (SELECT coalesce(sum(pg_total_relation_size(to_regclass(p))), 0) FROM unnest($3::text[]) p))"+
		" WHERE type = $1 AND day = $2 RETURNING state, rows, bytes", string(t), pgDate(d), tables).Scan(&state, &s.Rows, &s.Bytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, fmt.Errorf("%w: %s of %s was never stored", storage.ErrInvalid, t, d)
	}
	if err != nil || state == storage.DayDropped {
		return s, err
	}
	for i, table := range dayTables[t] {
		p := tables[i]
		var attached, interrupted bool
		err := m.conn.QueryRow(ctx, "SELECT count(*) > 0, coalesce(bool_or(inhdetachpending), false) FROM pg_inherits WHERE inhrelid = to_regclass($1)", p).Scan(&attached, &interrupted)
		if err != nil {
			return s, err
		}
		if attached {
			how := "CONCURRENTLY"
			if interrupted {
				how = "FINALIZE"
			}
			if _, err := m.conn.Exec(ctx, fmt.Sprintf("ALTER TABLE calls.%s DETACH PARTITION %s %s", table, p, how)); err != nil {
				return s, err
			}
		}
		if _, err := m.conn.Exec(ctx, "DROP TABLE IF EXISTS "+p); err != nil {
			return s, err
		}
	}
	_, err = m.conn.Exec(ctx, "UPDATE ops.storage_day SET state = 'dropped', dropped_at = $3, drop_reason = $4 WHERE type = $1 AND day = $2",
		string(t), pgDate(d), m.o.Clock.Now(), string(reason))
	return s, err
}

// Lock implements storage.Maintainer with a lock of the session.
func (m *Maintenance) Lock(ctx context.Context) (func(), bool, error) {
	var ok bool
	if err := m.conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1, $2)", lockClass, lockMaintain).Scan(&ok); err != nil || !ok {
		return nil, false, classify(err)
	}
	return func() {
		// Without this the lock ends with the connection.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_, _ = m.conn.Exec(ctx, "SELECT pg_advisory_unlock($1, $2)", lockClass, lockMaintain)
	}, true, nil
}

// RecordJob implements storage.Maintainer.
func (m *Maintenance) RecordJob(ctx context.Context, j storage.Job) error {
	str := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	day := pgtype.Date{}
	if j.Day != 0 {
		day = pgDate(j.Day)
	}
	_, err := m.conn.Exec(ctx, "INSERT INTO ops.storage_job (kind, type, day, started_at, ended_at, result, code, rows, bytes) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)",
		string(j.Kind), str(string(j.Type)), day, j.StartedAt, j.EndedAt, j.Result, str(j.Code), j.Rows, j.Bytes)
	if err == nil {
		_, err = m.conn.Exec(ctx, "DELETE FROM ops.storage_job WHERE id <= (SELECT id FROM ops.storage_job ORDER BY id DESC OFFSET $1 LIMIT 1)", storage.MaxJobs)
	}
	return classify(err)
}

// TrimHistory implements storage.Maintainer.
func (m *Maintenance) TrimHistory(ctx context.Context, before time.Time) error {
	if err := m.clean(ctx); err != nil {
		return classify(err)
	}
	_, err := m.conn.Exec(ctx, "DELETE FROM ops.storage_day WHERE state = 'dropped' AND dropped_at < $1", before)
	return classify(err)
}

// clean drops the tables of days that belong to no partitioned table: an
// interrupted rehydration or drop left them.
func (m *Maintenance) clean(ctx context.Context) error {
	rows, err := m.conn.Query(ctx, "SELECT c.relname::text FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace"+
		" WHERE n.nspname = 'calls' AND c.relkind = 'r' AND NOT c.relispartition AND NOT EXISTS (SELECT FROM pg_inherits i WHERE i.inhrelid = c.oid)")
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, tables := range dayTables {
		for _, table := range tables {
			for _, name := range names {
				if day, ok := strings.CutPrefix(name, table+"_"); !ok {
					continue
				} else if _, err := time.Parse("20060102", day); err != nil {
					continue
				}
				if _, err := m.conn.Exec(ctx, "DROP TABLE calls."+name); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// LastJobs summarizes the newest maintenance; nil without any. Backups,
// restores and rehydrations are not maintenance.
func (r *Reader) LastJobs(ctx context.Context) (out *storage.JobSummary, err error) {
	err = r.read(ctx, "", func(ctx context.Context, tx pgx.Tx) error {
		var at *time.Time
		var failed int
		err := tx.QueryRow(ctx, "WITH m AS (SELECT * FROM ops.storage_job WHERE kind NOT IN ('backup', 'restore', 'rehydrate')), last AS (SELECT max(ended_at) AS at FROM m), j AS ("+
			"SELECT DISTINCT ON (kind, type, day) result FROM m, last WHERE ended_at > last.at - interval '1 day' ORDER BY kind, type, day, id DESC)"+
			" SELECT (SELECT at FROM last), (SELECT count(*) FROM j WHERE result = 'failed')").Scan(&at, &failed)
		if err == nil && at != nil {
			out = &storage.JobSummary{At: *at, Failed: failed}
		}
		return err
	})
	return out, err
}

// DaySizes returns the bytes that each stored day has now, with indexes.
func (r *Reader) DaySizes(ctx context.Context) (map[storage.TypeDay]int64, error) {
	out := map[storage.TypeDay]int64{}
	err := r.read(ctx, "", func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT p.relname::text, right(c.relname, 8), pg_total_relation_size(c.oid) FROM pg_inherits i"+
			" JOIN pg_class p ON p.oid = i.inhparent JOIN pg_class c ON c.oid = i.inhrelid JOIN pg_namespace n ON n.oid = p.relnamespace"+
			" WHERE n.nspname = 'calls' AND p.relkind = 'p'")
		if err != nil {
			return err
		}
		var table, day string
		var n int64
		_, err = pgx.ForEachRow(rows, []any{&table, &day, &n}, func() error {
			at, err := time.Parse("20060102", day)
			if err != nil {
				return err
			}
			for t, tables := range dayTables {
				if slices.Contains(tables, table) {
					out[storage.TypeDay{Type: t, Day: storage.DateOf(at)}] += n
				}
			}
			return nil
		})
		return err
	})
	return out, err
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
	"prepared_at", "frozen_at", "archived_at", "dropped_at", "expires_at", "archive_checksum", "archive_entry", "coalesce(drop_reason, '')",
}, ", ")

func listDays(ctx context.Context, q querier) ([]storage.Day, error) {
	rows, err := q.Query(ctx, "SELECT "+dayColumns+" FROM ops.storage_day ORDER BY day, type")
	if err != nil {
		return nil, classify(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (d storage.Day, err error) {
		var day time.Time
		err = r.Scan(&d.Type, &day, &d.State, &d.Origin, &d.MinStart, &d.MaxStart, &d.Rows, &d.Bytes,
			&d.PreparedAt, &d.FrozenAt, &d.ArchivedAt, &d.DroppedAt, &d.ExpiresAt, &d.Checksum, &d.Entry, &d.DropReason)
		d.Day = storage.DateOf(day)
		return d, err
	})
	return out, classify(err)
}
