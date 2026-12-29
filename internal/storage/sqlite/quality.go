// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// quality runs a statement on every file that has rows of a range. what are
// its columns.
func (r *Reader) quality(ctx context.Context, op, what string, q *storage.QualityRange, fn func(row scanner) error) error {
	if err := q.Validate(); err != nil {
		return err
	}
	return r.readWithin(ctx, op, q.Timeout, func(ctx context.Context) error {
		days, err := r.daysBetween(ctx, q.Type(), q.From, q.To)
		if err != nil {
			return err
		}
		return r.overDays(ctx, days, func(db *sql.DB, _ storage.Date) (err error) {
			p := params{}
			stmt := "SELECT " + what + " FROM " + q.Table() + " WHERE at >= " + p.add(micros(q.From)) + " AND at < " + p.add(micros(q.To))
			for _, f := range q.Filters() {
				if f.Any {
					stmt += " AND " + f.Column + " <> ''"
					continue
				}
				stmt += " AND " + f.Column + " IN " + p.list(f.Values)
			}
			found, err := db.QueryContext(ctx, stmt, p...)
			if err != nil {
				return err
			}
			defer func() { _ = found.Close() }()
			for found.Next() {
				if err := fn(found); err != nil {
					return err
				}
			}
			return found.Err()
		})
	})
}

// ReadQuality implements storage.QualityReader.
func (r *Reader) ReadQuality(ctx context.Context, q storage.QualityRange, fn func(*writeq.QualityRow) error) error {
	row := &writeq.QualityRow{Quarter: q.Quarters}
	return r.quality(ctx, "quality", `at, scope, node_id, trunk, destination, correction, "values", tenant, row_id`, &q, func(s scanner) error {
		var at int64
		var values, id sql.RawBytes // no copy: fn does not keep it
		if err := s.Scan(&at, &row.Scope, &row.Node, &row.Trunk, &row.Destination, &row.Correction, &values, &row.Tenant, &id); err != nil {
			return err
		}
		row.At, row.Values = fromMicros(at), values
		copy(row.ID[:], id)
		return fn(row)
	})
}

// QualityNames implements storage.QualityReader.
func (r *Reader) QualityNames(ctx context.Context, q storage.QualityRange, of storage.QualityName) ([]string, error) {
	if !of.Valid() {
		return nil, storage.ErrInvalid
	}
	names := map[string]bool{}
	err := r.quality(ctx, "quality", "DISTINCT "+string(of), &q, func(s scanner) error {
		var name string
		err := s.Scan(&name)
		names[name] = true
		return err
	})
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(names)), nil
}
