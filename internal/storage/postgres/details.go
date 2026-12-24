// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

var _ storage.Background = (*Reader)(nil)

// Background returns a reader with connections of its own, whose statements
// use no parallel workers.
func (r *Reader) Background() storage.Background {
	o := r.o
	o.ReaderConnections = storage.MaxBackground
	b := NewReader(o)
	b.background = true
	return b
}

// Release implements storage.Background.
func (r *Reader) Release() { r.Close() }

// Details implements storage.Background.
func (r *Reader) Details(ctx context.Context, day storage.Date, calls []writeq.UUID, fn func(*storage.DetailBlock) error) error {
	if len(calls) == 0 || len(calls) > storage.MaxDetails {
		return storage.ErrInvalid
	}
	ids := make([]pgtype.UUID, len(calls))
	for i, c := range calls {
		ids[i] = pgUUID(c)
	}
	var refused error
	err := r.read(ctx, "details", func(ctx context.Context, tx pgx.Tx) error {
		found, err := tx.Query(ctx, "SELECT day FROM ops.storage_day WHERE type = 'detail' AND state <> 'dropped' AND day BETWEEN $1::date - 1 AND $1::date + 1", pgDate(day))
		if err != nil {
			return err
		}
		days, err := pgx.CollectRows(found, func(r pgx.CollectableRow) (storage.Date, error) {
			var d pgtype.Date
			err := r.Scan(&d)
			return storage.DateOf(d.Time), err
		})
		if err != nil || len(days) == 0 {
			return err
		}
		if r.chosen != nil {
			r.chosen()
		}
		// The days are literals, so that the planner sees only their tables.
		sql := "SELECT call_uuid, true, dict_id, block FROM calls.call_addition WHERE day IN ('" + strings.Join(dayStrings(days), "', '") + "') AND call_uuid = ANY($1)"
		var own []storage.Date
		for _, d := range days {
			if d == day {
				own = []storage.Date{d}
				sql = "SELECT call_uuid, false, dict_id, block FROM calls.call_detail WHERE day = '" + d.String() + "' AND call_uuid = ANY($1) UNION ALL " + sql
			}
		}
		rows, err := tx.Query(ctx, sql, pgx.QueryExecModeDescribeExec, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id pgtype.UUID
			var dict int32
			var b storage.DetailBlock
			if err := rows.Scan(&id, &b.Late, &dict, &b.Block.Data); err != nil {
				return err
			}
			b.Call, b.Block.Schema, b.Block.DictID = id.Bytes, calldetail.Schema, uint32(dict)
			if refused = fn(&b); refused != nil {
				return nil
			}
		}
		if err := rows.Err(); err != nil || own == nil {
			return err
		}
		return stillStored(ctx, tx, "call_detail", own)
	})
	if refused != nil {
		return refused
	}
	return err
}
