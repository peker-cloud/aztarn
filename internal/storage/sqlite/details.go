// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"context"
	"database/sql"
	"strings"

	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

var _ storage.Background = (*Reader)(nil)

// Background returns a reader of the same files with turns of its own.
func (r *Reader) Background() storage.Background {
	return &Reader{o: r.o, files: r.files, slots: make(chan struct{}, storage.MaxBackground), background: true}
}

// Release implements storage.Background. The files are of the storage, which
// closes them when nobody uses them.
func (r *Reader) Release() {}

// Details implements storage.Background.
func (r *Reader) Details(ctx context.Context, day storage.Date, calls []writeq.UUID, fn func(*storage.DetailBlock) error) error {
	if len(calls) == 0 || len(calls) > storage.MaxDetails {
		return storage.ErrInvalid
	}
	args := make([]any, len(calls))
	for i := range calls {
		args[i] = calls[i][:]
	}
	among := " WHERE call_uuid IN (?" + strings.Repeat(", ?", len(calls)-1) + ")"
	var refused error
	err := r.read(ctx, "details", func(ctx context.Context) error {
		days, err := collect(ctx, r.files.ops.read, scanDay, "SELECT "+dayColumns+" FROM storage_day WHERE type = ? AND state <> 'dropped' AND day BETWEEN ? AND ?",
			string(storage.TypeDetail), day.Add(-1).String(), day.Add(1).String())
		if err != nil {
			return err
		}
		if r.chosen != nil {
			r.chosen()
		}
		for i := range days {
			d := &days[i]
			read := false
			if err := r.in(ctx, storage.TypeDay{Type: d.Type, Day: d.Day}, func(db *sql.DB) error {
				read = true
				if d.Day == day {
					if err := blocks(ctx, db, "call_detail"+among, args, false, fn, &refused); err != nil {
						return err
					}
				}
				return blocks(ctx, db, "call_addition"+among, args, true, fn, &refused)
			}); err != nil {
				return err
			}
			if refused != nil {
				return nil
			}
			if !read && d.Day == day {
				if err := r.withoutFile(ctx, d); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if refused != nil {
		return refused
	}
	return err
}

// blocks gives the blocks of a table to fn, whose error goes to refused.
func blocks(ctx context.Context, db *sql.DB, from string, args []any, late bool, fn func(*storage.DetailBlock) error, refused *error) error {
	if *refused != nil {
		return nil
	}
	rows, err := db.QueryContext(ctx, "SELECT call_uuid, "+blockColumns+" FROM "+from, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id []byte
		var dict int64
		var absent bool
		b := storage.DetailBlock{Late: late}
		if err := rows.Scan(&id, &dict, &absent, &b.Block.Data); err != nil {
			return err
		}
		if !absent && b.Block.Data == nil {
			b.Block.Data = []byte{}
		}
		copy(b.Call[:], id)
		b.Block.Schema, b.Block.DictID = calldetail.Schema, uint32(dict)
		if *refused = fn(&b); *refused != nil {
			return nil
		}
	}
	return rows.Err()
}
