// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/filelock"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// tables of each data type; both of a detail file are measured together.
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

var dayColumns = strings.Join([]string{
	"type", "day", "state", "origin", "min_start", "max_start", "rows", "bytes",
	"prepared_at", "frozen_at", "archived_at", "dropped_at", "expires_at", "archive_checksum", "archive_entry", "coalesce(drop_reason, '')",
}, ", ")

func scanDay(r scanner) (d storage.Day, err error) {
	var day string
	var first, last, prepared, frozen, archived, dropped, expires *int64
	if err := r.Scan(&d.Type, &day, &d.State, &d.Origin, &first, &last, &d.Rows, &d.Bytes,
		&prepared, &frozen, &archived, &dropped, &expires, &d.Checksum, &d.Entry, &d.DropReason); err != nil {
		return d, err
	}
	d.MinStart, d.MaxStart, d.PreparedAt, d.FrozenAt = optTime(first), optTime(last), optTime(prepared), optTime(frozen)
	d.ArchivedAt, d.DroppedAt, d.ExpiresAt = optTime(archived), optTime(dropped), optTime(expires)
	d.Day, err = storage.ParseDate(day)
	return d, err
}

func listDays(ctx context.Context, q querier) ([]storage.Day, error) {
	return collect(ctx, q, scanDay, "SELECT "+dayColumns+" FROM storage_day ORDER BY day, type")
}

// Maintenance changes which days are stored. It works in the process that
// holds the lock of the data directory, so it needs no rights of its own.
type Maintenance struct {
	s *Store
}

var _ storage.Maintainer = (*Maintenance)(nil)

// Maintenance returns the maintenance of an open storage.
func (s *Store) Maintenance() *Maintenance { return &Maintenance{s: s} }

// OpenMaintenance opens a data directory for one maintenance run while no
// collector uses it (AZ-1204 otherwise). The directory must exist: the
// collector creates it, with its own user.
func OpenMaintenance(ctx context.Context, o Options) (*Maintenance, error) {
	s, err := open(ctx, o, false)
	if err != nil {
		return nil, startError(err)
	}
	return s.Maintenance(), nil
}

// Close closes the storage of OpenMaintenance.
func (m *Maintenance) Close() error { return m.s.Close() }

func (m *Maintenance) ops() *sql.DB { return m.s.files.ops.write }

func (m *Maintenance) exec(ctx context.Context, query string, args ...any) (int64, error) {
	res, err := m.ops().ExecContext(ctx, query, args...)
	if err != nil {
		return 0, classify(err)
	}
	n, err := res.RowsAffected()
	return n, classify(err)
}

// Version implements storage.Maintainer.
func (m *Maintenance) Version(ctx context.Context) (stored, known int, err error) {
	stored, err = userVersion(ctx, m.ops())
	return stored, len(m.s.files.migrations[opsFamily]), classify(err)
}

// Migrate implements storage.Maintainer for ops.db. A day file is migrated
// when it is opened.
func (m *Maintenance) Migrate(ctx context.Context) (int, error) {
	n, err := migrate(ctx, m.ops(), opsFamily, m.s.files.migrations[opsFamily], m.s.o.Clock.Now())
	return n, classify(err)
}

// Prepare implements storage.Maintainer. The first record of a day creates
// its file.
func (m *Maintenance) Prepare(ctx context.Context, days ...storage.Date) error {
	tx, err := m.ops().BeginTx(ctx, nil)
	if err != nil {
		return classify(err)
	}
	defer func() { _ = tx.Rollback() }() // nothing to do after a commit
	for _, d := range days {
		for _, t := range storage.DayTypes {
			if _, err := tx.ExecContext(ctx, "INSERT INTO storage_day (type, day, state, origin, prepared_at) VALUES (?, ?, 'prepared', 'live', ?) ON CONFLICT (type, day) DO NOTHING",
				string(t), d.String(), micros(m.s.o.Clock.Now())); err != nil {
				return classify(fmt.Errorf("preparing %s: %w", d, err))
			}
		}
	}
	return classify(tx.Commit())
}

// day returns the stored state of a day; ErrInvalid without one.
func (m *Maintenance) day(ctx context.Context, k storage.TypeDay) (storage.Day, error) {
	d, err := scanDay(m.ops().QueryRowContext(ctx, "SELECT "+dayColumns+" FROM storage_day WHERE type = ? AND day = ?", string(k.Type), k.Day.String()))
	if errors.Is(err, sql.ErrNoRows) {
		return d, fmt.Errorf("%w: %s of %s was never stored", storage.ErrInvalid, k.Type, k.Day)
	}
	return d, classify(err)
}

func (m *Maintenance) size(k storage.TypeDay) (int64, error) {
	sizes, err := m.s.files.sizes()
	return sizes[k], classify(err)
}

// quiet runs fn while no batch is written, and after the journal was applied:
// a day that closes has all its records.
func (m *Maintenance) quiet(ctx context.Context, fn func() error) error {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	if m.s.pending {
		if err := m.s.recover(ctx); err != nil {
			return classify(err)
		}
	}
	return fn()
}

// Freeze implements storage.Maintainer. Statistics are collected once, when
// nothing is written to the day any more.
func (m *Maintenance) Freeze(ctx context.Context, t storage.DayType, d storage.Date) (s storage.DaySize, err error) {
	k := storage.TypeDay{Type: t, Day: d}
	day, err := m.day(ctx, k)
	switch {
	case err != nil:
		return s, err
	case day.State == storage.DayDropped:
		return s, fmt.Errorf("%w: %s of %s is not stored", storage.ErrInvalid, t, d)
	case day.State != storage.DayPrepared:
		if day.Bytes != nil {
			s.Bytes = *day.Bytes
		}
		s.Rows = day.Rows
		return s, nil
	}
	f, err := m.s.files.acquire(ctx, k, toWrite)
	if err != nil {
		return s, classify(err)
	}
	if f != nil {
		defer m.s.files.release(f)
		if _, err := f.write.ExecContext(ctx, "PRAGMA analysis_limit = 1000; ANALYZE"); err != nil {
			return s, classify(err)
		}
	}
	err = m.quiet(ctx, func() error {
		// A batch may have created the file since then.
		if f == nil {
			if f, err = m.s.files.acquire(ctx, k, toWrite); err != nil {
				return classify(err)
			}
			if f != nil {
				defer m.s.files.release(f)
			}
		}
		s.Rows = new(int64)
		if f != nil {
			for _, table := range dayTables[t] {
				var n int64
				if err := f.write.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
					return classify(err)
				}
				if storage.TablesOf(t) == nil || storage.InArchive(table) { // the archive compares the rows that it reads
					*s.Rows += n
				}
			}
			// The file gets its final size; a read in progress leaves the
			// rest to the last connection that closes.
			if _, err := f.write.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
				return classify(err)
			}
		}
		if s.Bytes, err = m.size(k); err != nil {
			return err
		}
		_, err := m.exec(ctx, "UPDATE storage_day SET state = 'frozen', rows = ?, bytes = ?, frozen_at = ? WHERE type = ? AND day = ? AND state = 'prepared'",
			*s.Rows, s.Bytes, micros(m.s.o.Clock.Now()), string(t), d.String())
		return err
	})
	return s, err
}

// MarkArchived implements storage.Maintainer.
func (m *Maintenance) MarkArchived(ctx context.Context, t storage.DayType, d storage.Date, checksum [32]byte, entry []byte) error {
	n, err := m.exec(ctx, "UPDATE storage_day SET state = 'archived', archived_at = ?, archive_checksum = ?, archive_entry = ? WHERE type = ? AND day = ? AND state IN ('frozen', 'archived')",
		micros(m.s.o.Clock.Now()), checksum[:], string(entry), string(t), d.String())
	if err == nil && n == 0 {
		return fmt.Errorf("%w: %s of %s is not frozen", storage.ErrInvalid, t, d)
	}
	return err
}

// Drop implements storage.Maintainer: it deletes the file of the day.
func (m *Maintenance) Drop(ctx context.Context, t storage.DayType, d storage.Date, reason storage.DropReason) (s storage.DaySize, err error) {
	k := storage.TypeDay{Type: t, Day: d}
	// The day closes for the writer before its file disappears: records
	// that waited go to the current day. The size stays recorded when a drop
	// needs several tries.
	var day storage.Day
	err = m.quiet(ctx, func() error {
		if day, err = m.day(ctx, k); err != nil || day.State == storage.DayDropped {
			return err
		}
		if day.Bytes == nil {
			n, err := m.size(k)
			if err != nil {
				return err
			}
			day.Bytes = &n
		}
		_, err := m.exec(ctx, "UPDATE storage_day SET state = CASE state WHEN 'prepared' THEN 'frozen' ELSE state END, bytes = ? WHERE type = ? AND day = ?",
			*day.Bytes, string(t), d.String())
		return err
	})
	if err != nil {
		return s, err
	}
	s.Rows = day.Rows
	if day.Bytes != nil {
		s.Bytes = *day.Bytes
	}
	if day.State == storage.DayDropped {
		return s, nil
	}
	if err := m.s.files.remove(ctx, k); err != nil {
		return s, classify(err)
	}
	_, err = m.exec(ctx, "UPDATE storage_day SET state = 'dropped', dropped_at = ?, drop_reason = ? WHERE type = ? AND day = ?",
		micros(m.s.o.Clock.Now()), string(reason), string(t), d.String())
	return s, err
}

// Measure implements storage.Maintainer.
func (m *Maintenance) Measure(ctx context.Context) (map[storage.DayType]int64, error) {
	return m.s.Measure(ctx)
}

// Days implements storage.Maintainer.
func (m *Maintenance) Days(ctx context.Context) ([]storage.Day, error) {
	out, err := m.s.listDays(ctx)
	return out, classify(err)
}

// Lock implements storage.Maintainer. A backup, which is another process,
// takes the same lock.
func (m *Maintenance) Lock(context.Context) (func(), bool, error) {
	f, err := filelock.Try(filepath.Join(m.s.files.dir, maintainName))
	if errors.Is(err, filelock.ErrHeld) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, classify(err)
	}
	return func() { _ = f.Close() }, true, nil
}

// RecordJob implements storage.Maintainer.
func (m *Maintenance) RecordJob(ctx context.Context, j storage.Job) error {
	text := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	var day any
	if j.Day != 0 {
		day = j.Day.String()
	}
	if _, err := m.exec(ctx, "INSERT INTO storage_job (kind, type, day, started_at, ended_at, result, code, rows, bytes) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		string(j.Kind), text(string(j.Type)), day, micros(j.StartedAt), micros(j.EndedAt), j.Result, text(j.Code), number(j.Rows), number(j.Bytes)); err != nil {
		return err
	}
	_, err := m.exec(ctx, "DELETE FROM storage_job WHERE id <= (SELECT id FROM storage_job ORDER BY id DESC LIMIT 1 OFFSET ?)", storage.MaxJobs)
	return err
}

// TrimHistory implements storage.Maintainer.
func (m *Maintenance) TrimHistory(ctx context.Context, before time.Time) error {
	if err := m.clean(ctx); err != nil {
		return err
	}
	_, err := m.exec(ctx, "DELETE FROM storage_day WHERE state = 'dropped' AND dropped_at < ?", micros(before))
	return err
}

// clean deletes what an interrupted rehydration left: its directory, and
// files of days that are dropped.
func (m *Maintenance) clean(ctx context.Context) error {
	err := os.RemoveAll(filepath.Join(m.s.files.dir, loadingName))
	sizes, serr := m.s.files.sizes()
	days, derr := m.Days(ctx)
	if err := errors.Join(err, serr, derr); err != nil {
		return classify(err)
	}
	for _, d := range days {
		k := storage.TypeDay{Type: d.Type, Day: d.Day}
		if _, exists := sizes[k]; exists && d.State == storage.DayDropped {
			if err := m.s.files.remove(ctx, k); err != nil {
				return classify(err)
			}
		}
	}
	return nil
}
