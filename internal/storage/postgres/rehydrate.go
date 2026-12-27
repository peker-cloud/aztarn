// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// ReadDay implements storage.Maintainer.
func (m *Maintenance) ReadDay(ctx context.Context, t *storage.DayTable, d storage.Date, sorted bool, fn func([]any) error) error {
	return pgx.BeginTxFunc(ctx, m.conn, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, copySettings); err != nil {
			return classify(err)
		}
		return readTable(ctx, tx, t, d, sorted, fn)
	})
}

// readTable reads the table of a day. The error of fn is returned as it is.
func readTable(ctx context.Context, tx pgx.Tx, t *storage.DayTable, d storage.Date, sorted bool, fn func([]any) error) error {
	columns := make([]string, 0, len(t.Columns)+1)
	into := make([]any, 0, len(t.Columns)+1)
	for _, c := range t.Columns {
		switch c.Kind {
		case storage.ColUUID:
			columns, into = append(columns, c.Name), append(into, new(pgtype.UUID))
		case storage.ColTime:
			columns, into = append(columns, c.Name), append(into, new(*time.Time))
		case storage.ColInt:
			columns, into = append(columns, c.Name+"::bigint"), append(into, new(*int64))
		case storage.ColBool:
			columns, into = append(columns, c.Name), append(into, new(*bool))
		case storage.ColAddress:
			columns, into = append(columns, "host("+c.Name+")"), append(into, new(*string))
		case storage.ColList:
			columns, into = append(columns, c.Name), append(into, new([]string))
		case storage.ColBlock:
			columns, into = append(columns, "dict_id", "block"), append(into, new(int32), new([]byte))
		default:
			columns, into = append(columns, c.Name+"::text"), append(into, new(*string))
		}
	}
	key := t.Columns[0].Name
	order := key
	if sorted && t.Sort != "" {
		order = t.Sort + ", " + key
	}
	list, err := tx.Query(ctx, "SELECT "+strings.Join(columns, ", ")+" FROM "+partition(t.Table, d)+" ORDER BY "+order)
	if err != nil {
		return classify(err)
	}
	defer list.Close()
	row := make([]any, len(t.Columns))
	for list.Next() {
		if err := list.Scan(into...); err != nil {
			return classify(err)
		}
		n := 0
		for i, c := range t.Columns {
			row[i] = nil
			switch v := into[n].(type) {
			case *pgtype.UUID:
				if v.Valid {
					row[i] = v.Bytes
				}
			case **time.Time:
				if *v != nil {
					row[i] = (*v).UnixMicro()
				}
			case **int64:
				if *v != nil {
					row[i] = **v
				}
			case **bool:
				if *v != nil {
					row[i] = **v
				}
			case **string:
				if *v != nil {
					row[i] = **v
				}
			case *[]string:
				if *v != nil {
					row[i] = *v
				}
			case *int32: // of a block
				n++
				if b := *into[n].(*[]byte); b != nil {
					raw, err := calldetail.Decompress(calldetail.Block{Schema: calldetail.Schema, DictID: uint32(*v), Data: b})
					if err != nil {
						return fmt.Errorf("%s %x: %w", c.Name, row[0], err)
					}
					row[i] = raw
				}
			}
			n++
		}
		if err := fn(row); err != nil {
			return err
		}
	}
	return classify(list.Err())
}

// Rehydrator loads an archived day into tables of their own.
type Rehydrator struct {
	m      *Maintenance
	day    storage.Date
	enc    *calldetail.Encoder
	loaded []string // tables that are not attached
}

var _ storage.Rehydrator = (*Rehydrator)(nil)

// OpenRehydrator connects with the maintenance role and takes the lock of
// maintenance.
func OpenRehydrator(ctx context.Context, o Options, d storage.Date) (*Rehydrator, error) {
	m, err := OpenMaintenance(ctx, o)
	if err != nil {
		return nil, startError(err)
	}
	r := &Rehydrator{m: m, day: d}
	if err := r.start(ctx); err != nil {
		m.Close()
		return nil, startError(err)
	}
	return r, nil
}

func (r *Rehydrator) start(ctx context.Context) (err error) {
	if r.enc, err = calldetail.NewEncoder(); err != nil {
		return err
	}
	ok, err := r.m.sessionLock(ctx, lockMaintain, maintainWait)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: storage maintenance is running", storage.ErrUnavailable)
	}
	stored, known, err := r.m.Version(ctx)
	switch {
	case err != nil:
		return err
	case stored > known:
		return errcode.New(errcode.StorageSchemaNewer, stored, known)
	case stored < known:
		return errcode.New(errcode.StorageMigrationsPending, known-stored)
	}
	return nil
}

// Days implements storage.Rehydrator.
func (r *Rehydrator) Days(ctx context.Context) ([]storage.Day, error) { return r.m.Days(ctx) }

// Measure implements storage.Rehydrator.
func (r *Rehydrator) Measure(ctx context.Context) (map[storage.DayType]int64, error) {
	return r.m.Measure(ctx)
}

// RecordJob implements storage.Rehydrator.
func (r *Rehydrator) RecordJob(ctx context.Context, j storage.Job) error {
	return r.m.RecordJob(ctx, j)
}

// dropLoose drops a table of a day that belongs to no partitioned table:
// one that an interrupted rehydration left.
func (r *Rehydrator) dropLoose(ctx context.Context, p string) error {
	var attached bool
	if err := r.m.conn.QueryRow(ctx, "SELECT count(*) > 0 FROM pg_inherits WHERE inhrelid = to_regclass($1)", p).Scan(&attached); err != nil {
		return classify(err)
	}
	if attached {
		return fmt.Errorf("%w: %s is in use", storage.ErrInvalid, p)
	}
	_, err := r.m.conn.Exec(ctx, "DROP TABLE IF EXISTS "+p)
	return classify(err)
}

// Load implements storage.Rehydrator.
func (r *Rehydrator) Load(ctx context.Context, t *storage.DayTable, next func() ([]any, error)) error {
	p := partition(t.Table, r.day)
	if err := r.dropLoose(ctx, p); err != nil {
		return err
	}
	// The check saves a scan of the rows when the table is attached.
	if _, err := r.m.conn.Exec(ctx, dayTableSQL(t.Table, r.day)+fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT rehydrated_day CHECK (day = '%s')", p, r.day)); err != nil {
		return classify(err)
	}
	r.loaded = append(r.loaded, p)
	columns := []string{"day"}
	for _, c := range t.Columns {
		if c.Kind == storage.ColBlock {
			columns = append(columns, "dict_id", "block")
			continue
		}
		columns = append(columns, c.Name)
	}
	src := &rowSource{r: r, t: t, next: next, values: make([]any, 0, len(columns))}
	schema, table, _ := strings.Cut(p, ".")
	if _, err := r.m.conn.CopyFrom(ctx, pgx.Identifier{schema, table}, columns, src); err != nil {
		if src.err != nil {
			return src.err
		}
		return classify(err)
	}
	_, err := r.m.conn.Exec(ctx, "VACUUM (FREEZE, ANALYZE) "+p)
	return classify(err)
}

// rowSource gives rows of the archive to COPY.
type rowSource struct {
	r      *Rehydrator
	t      *storage.DayTable
	next   func() ([]any, error)
	values []any
	err    error
}

func (s *rowSource) Next() bool {
	row, err := s.next()
	if err == nil && row != nil {
		err = s.convert(row)
	}
	s.err = err
	return err == nil && row != nil
}

func (s *rowSource) convert(row []any) error {
	s.values = append(s.values[:0], pgDate(s.r.day))
	for i, c := range s.t.Columns {
		v := row[i]
		switch c.Kind {
		case storage.ColBlock:
			dict, block := int32(0), []byte(nil)
			if raw, ok := v.([]byte); ok {
				b := s.r.enc.Compress(calldetail.Schema, raw)
				dict, block = int32(b.DictID), b.Data
			}
			s.values = append(s.values, dict, block)
			continue
		case storage.ColUUID:
			if u, ok := v.([16]byte); ok {
				v = pgtype.UUID{Bytes: u, Valid: true}
			}
		case storage.ColTime:
			if us, ok := v.(int64); ok {
				v = time.UnixMicro(us).UTC()
			}
		case storage.ColAddress:
			if a, ok := v.(string); ok {
				ip, err := netip.ParseAddr(a)
				if err != nil {
					return fmt.Errorf("%s.%s: not an address", s.t.Name, c.Name)
				}
				v = ip
			}
		case storage.ColJSON:
			if j, ok := v.(string); ok {
				v = []byte(j)
			}
		}
		s.values = append(s.values, v)
	}
	return nil
}

func (s *rowSource) Values() ([]any, error) { return s.values, nil }
func (s *rowSource) Err() error             { return s.err }

// Read implements storage.Rehydrator.
func (r *Rehydrator) Read(ctx context.Context, t *storage.DayTable, fn func([]any) error) error {
	return r.m.ReadDay(ctx, t, r.day, false, fn)
}

// Attach implements storage.Rehydrator.
func (r *Rehydrator) Attach(ctx context.Context, types []storage.Rehydrated) error {
	err := r.m.locked(ctx, func(tx pgx.Tx) error {
		for _, x := range types {
			var bytes int64
			for _, table := range dayTables[x.Type] {
				p := partition(table, r.day)
				if !storage.InArchive(table) {
					if err := createPartition(ctx, tx, table, r.day); err != nil {
						return err
					}
					continue
				}
				if _, err := tx.Exec(ctx, fmt.Sprintf("ALTER TABLE calls.%s ATTACH PARTITION %s FOR VALUES IN ('%s'); ALTER TABLE %[2]s DROP CONSTRAINT rehydrated_day", table, p, r.day)); err != nil {
					return err
				}
				var n int64
				if err := tx.QueryRow(ctx, "SELECT pg_total_relation_size($1::text::regclass)", p).Scan(&n); err != nil {
					return err
				}
				bytes += n
			}
			var first, last *time.Time
			if x.Starts != nil {
				first, last = &x.Starts[0], &x.Starts[1]
			}
			now := r.m.o.Clock.Now()
			tag, err := tx.Exec(ctx, "INSERT INTO ops.storage_day AS s (type, day, state, origin, min_start, max_start, rows, bytes, prepared_at, frozen_at, archived_at, archive_checksum, archive_entry, expires_at)"+
				" VALUES ($1, $2, 'archived', 'rehydrated', $3, $4, $5, $6, $7, $7, $8, $9, $10, $11)"+
				" ON CONFLICT (type, day) DO UPDATE SET state = 'archived', origin = 'rehydrated', min_start = $3, max_start = $4, rows = $5, bytes = $6, prepared_at = $7, frozen_at = $7,"+
				" archived_at = $8, archive_checksum = $9, archive_entry = $10, expires_at = $11, dropped_at = NULL, drop_reason = NULL WHERE s.state = 'dropped'",
				string(x.Type), pgDate(r.day), first, last, x.Rows, bytes, now, x.ArchivedAt, x.Checksum[:], string(x.Entry), x.ExpiresAt)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return fmt.Errorf("%w: %s of %s is stored", storage.ErrInvalid, x.Type, r.day)
			}
		}
		return nil
	})
	if err == nil {
		r.loaded = nil
	}
	return classify(err)
}

// Close implements storage.Rehydrator. It works also after ctx of the other
// calls ended.
func (r *Rehydrator) Close() error {
	defer r.m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), dropCleanup)
	defer cancel()
	var err error
	if len(r.loaded) > 0 && r.m.conn.IsClosed() { // pgx closes a connection whose context ended
		var conn *pgx.Conn
		if conn, err = r.m.o.connect(ctx, RoleMaintenance); err != nil {
			return err
		}
		r.m.conn = conn
	}
	for _, p := range r.loaded {
		err = errors.Join(err, r.dropLoose(ctx, p))
	}
	return err
}

const dropCleanup = 30 * time.Second
