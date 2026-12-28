// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Acknowledge implements storage.Writer.
func (w *Writer) Acknowledge(ctx context.Context, a storage.Acknowledgement) error {
	if w.o.Paused() {
		return storage.ErrPaused
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.ensure(ctx); err != nil {
		return err
	}
	return classify(pgx.BeginFunc(ctx, w.conn, func(tx pgx.Tx) error {
		open, err := openDays(ctx, tx, []storage.Date{a.Call.Day})
		if err != nil {
			return err
		}
		if !open[storage.TypeDay{Type: storage.TypeFindingAck, Day: a.Call.Day}] {
			return fmt.Errorf("%w: %s", storage.ErrDayDropped, a.Call.Day)
		}
		var note *string
		if a.Note != "" {
			note = &a.Note
		}
		_, err = tx.Exec(ctx, "INSERT INTO calls.finding_ack (id, call_uuid, call_day, rule, state, by_id, by_name, at, note) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)",
			pgUUID(w.ids.Next(w.o.Clock.Now())), pgUUID(a.Call.UUID), pgDate(a.Call.Day), a.Rule, a.State, a.ByID, a.ByName, a.At, note)
		return err
	}))
}

// Acknowledgements implements storage.AcknowledgementReader.
func (r *Reader) Acknowledgements(ctx context.Context, calls []storage.CallRef, timeout time.Duration) (map[writeq.UUID][]storage.Acknowledgement, error) {
	if len(calls) > storage.MaxList {
		return nil, storage.ErrInvalid
	}
	out := map[writeq.UUID][]storage.Acknowledgement{}
	if len(calls) == 0 {
		return out, nil
	}
	ids, days := make([]pgtype.UUID, len(calls)), []storage.Date{}
	for i := range calls {
		ids[i] = pgUUID(calls[i].UUID)
		if !slices.Contains(days, calls[i].Day) {
			days = append(days, calls[i].Day)
		}
	}
	err := r.readWithin(ctx, "acknowledgements", timeout, func(ctx context.Context, tx pgx.Tx) error {
		found, err := tx.Query(ctx, "SELECT DISTINCT ON (call_uuid, rule) call_uuid, call_day, rule, state, by_id, by_name, at, coalesce(note, '') FROM calls.finding_ack"+
			" WHERE call_"+inDays(days)+" AND call_uuid = ANY($1::uuid[]) ORDER BY call_uuid, rule, id DESC", ids)
		if err != nil {
			return err
		}
		a, id, day := storage.Acknowledgement{}, pgtype.UUID{}, time.Time{}
		_, err = pgx.ForEachRow(found, []any{&id, &day, &a.Rule, &a.State, &a.ByID, &a.ByName, &a.At, &a.Note}, func() error {
			a.Call, a.At = storage.CallRef{UUID: id.Bytes, Day: storage.DateOf(day)}, a.At.UTC()
			if a.State == storage.FindingAcknowledged {
				out[a.Call.UUID] = append(out[a.Call.UUID], a)
			}
			return nil
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
