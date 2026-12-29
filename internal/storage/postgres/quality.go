// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// quality runs a statement on the days that can have rows of a range: the
// one of its start and later ones, because what is late for a closed day is
// stored under the current one.
func (r *Reader) quality(ctx context.Context, op, what, order string, q *storage.QualityRange, fn func(rows pgx.Rows) error) error {
	if err := q.Validate(); err != nil {
		return err
	}
	return r.readWithin(ctx, op, q.Timeout, func(ctx context.Context, tx pgx.Tx) error {
		all, err := storedDays(ctx, tx, q.Type())
		if err != nil {
			return err
		}
		var days []storage.Date
		for _, d := range all {
			if d >= storage.DateOf(q.From) {
				days = append(days, d)
			}
		}
		if len(days) == 0 {
			return nil
		}
		if r.chosen != nil {
			r.chosen()
		}
		table, args := q.Table(), []any{q.From, q.To}
		stmt := "SELECT " + what + " FROM calls." + table + " WHERE " + inDays(days) + " AND at >= $1 AND at < $2"
		for _, f := range q.Filters() {
			if f.Any {
				stmt += " AND " + f.Column + " <> ''"
				continue
			}
			args = append(args, f.Values)
			stmt += " AND " + f.Column + " = ANY($" + strconv.Itoa(len(args)) + "::text[])"
		}
		found, err := tx.Query(ctx, stmt+order, args...)
		if err != nil {
			return err
		}
		defer found.Close()
		for found.Next() {
			if err := fn(found); err != nil {
				return err
			}
		}
		if found.Close(); found.Err() != nil {
			return found.Err()
		}
		return stillStored(ctx, tx, table, days)
	})
}

// ReadQuality implements storage.QualityReader.
func (r *Reader) ReadQuality(ctx context.Context, q storage.QualityRange, fn func(*writeq.QualityRow) error) error {
	row := &writeq.QualityRow{Quarter: q.Quarters}
	var id pgtype.UUID
	return r.quality(ctx, "quality", `at, scope, node_id, trunk, destination, correction, "values", tenant, row_id`, "", &q, func(rows pgx.Rows) error {
		if err := rows.Scan(&row.At, &row.Scope, &row.Node, &row.Trunk, &row.Destination, &row.Correction, &row.Values, &row.Tenant, &id); err != nil {
			return err
		}
		row.At, row.ID = row.At.UTC(), id.Bytes
		return fn(row)
	})
}

// QualityNames implements storage.QualityReader.
func (r *Reader) QualityNames(ctx context.Context, q storage.QualityRange, of storage.QualityName) (names []string, err error) {
	if !of.Valid() {
		return nil, storage.ErrInvalid
	}
	err = r.quality(ctx, "quality", "DISTINCT "+string(of)+` COLLATE "C"`, " ORDER BY 1", &q, func(rows pgx.Rows) error {
		var name string
		err := rows.Scan(&name)
		names = append(names, name)
		return err
	})
	if err != nil {
		return nil, err
	}
	return names, nil
}
