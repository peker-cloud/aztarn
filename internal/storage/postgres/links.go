// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package postgres

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

var (
	linkColumns = strings.Join(rows.LinkColumns, ", ")
	insertLink  = "INSERT INTO calls.leg_link (" + linkColumns + ") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17) ON CONFLICT DO NOTHING"
)

func linkValues(l *storage.Link, day storage.Date) []any {
	var confidence *int32
	if l.Confidence != 0 {
		confidence = new(rows.Integer(l.Confidence))
	}
	return []any{
		pgDate(day), pgUUID(l.ID), pgUUID(l.Call.UUID), pgUUID(l.Other.UUID), pgDate(l.Other.Day), l.First, l.Method, l.Kind, confidence, l.Transfer,
		l.State, string(l.Evidence), l.FoundAt, l.At, rows.Filled(l.ByID), rows.Filled(l.ByName), rows.Filled(l.Note),
	}
}

// AddLinks implements storage.LinkWriter.
func (w *Writer) AddLinks(ctx context.Context, list []storage.Link) ([]bool, error) {
	kept := make([]bool, len(list))
	if len(list) == 0 {
		return kept, nil
	}
	if w.o.Paused() {
		return nil, storage.ErrPaused
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.ensure(ctx); err != nil {
		return nil, err
	}
	err := pgx.BeginFunc(ctx, w.conn, func(tx pgx.Tx) error {
		var days []storage.Date
		for i := range list {
			if d := list[i].Call.Day; !slices.Contains(days, d) {
				days = append(days, d)
			}
		}
		open, err := openDays(ctx, tx, days)
		if err != nil {
			return err
		}
		b := &pgx.Batch{}
		for i := range list {
			l := &list[i]
			if kept[i] = open[storage.TypeDay{Type: storage.TypeLegLink, Day: l.Call.Day}]; !kept[i] {
				continue
			}
			b.Queue(insertLink, linkValues(l, l.Call.Day)...)
		}
		return tx.SendBatch(ctx, b).Close()
	})
	if err != nil {
		return nil, classify(err)
	}
	return kept, nil
}

func scanLink(row pgx.CollectableRow) (l storage.Link, err error) {
	var id, call, other pgtype.UUID
	var day, otherDay time.Time
	var confidence *int
	var evidence string
	var byID, byName, note *string
	err = row.Scan(&day, &id, &call, &other, &otherDay, &l.First, &l.Method, &l.Kind, &confidence, &l.Transfer, &l.State, &evidence, &l.FoundAt, &l.At, &byID, &byName, &note)
	l.ID, l.Evidence = id.Bytes, []byte(evidence)
	l.Call, l.Other = storage.CallRef{UUID: call.Bytes, Day: storage.DateOf(day)}, storage.CallRef{UUID: other.Bytes, Day: storage.DateOf(otherDay)}
	l.FoundAt, l.At = l.FoundAt.UTC(), l.At.UTC()
	if confidence != nil {
		l.Confidence = *confidence
	}
	for _, x := range []struct {
		to   *string
		from *string
	}{{&l.ByID, byID}, {&l.ByName, byName}, {&l.Note, note}} {
		if x.from != nil {
			*x.to = *x.from
		}
	}
	return l, err
}

// Links implements storage.LinkReader.
func (r *Reader) Links(ctx context.Context, calls []storage.CallRef, timeout time.Duration) (map[writeq.UUID][]storage.Link, error) {
	if len(calls) > storage.MaxList {
		return nil, storage.ErrInvalid
	}
	out := map[writeq.UUID][]storage.Link{}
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
	err := r.readWithin(ctx, "links", timeout, func(ctx context.Context, tx pgx.Tx) error {
		res, err := tx.Query(ctx, "SELECT DISTINCT ON (call_uuid, other_uuid) "+linkColumns+" FROM calls.leg_link"+
			" WHERE call_"+inDays(days)+" AND call_uuid = ANY($1::uuid[]) ORDER BY call_uuid, other_uuid, id DESC", ids)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(res, scanLink)
		for _, l := range found {
			out[l.Call.UUID] = append(out[l.Call.UUID], l)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ReadRows implements storage.LinkReader.
func (r *Reader) ReadRows(ctx context.Context, calls []storage.CallRef, timeout time.Duration) (out []storage.CallRow, err error) {
	if len(calls) > storage.MaxList {
		return nil, storage.ErrInvalid
	}
	if len(calls) == 0 {
		return nil, nil
	}
	ids, days := make([]pgtype.UUID, len(calls)), []storage.Date{}
	for i := range calls {
		ids[i] = pgUUID(calls[i].UUID)
		if !slices.Contains(days, calls[i].Day) {
			days = append(days, calls[i].Day)
		}
	}
	err = r.readWithin(ctx, "links", timeout, func(ctx context.Context, tx pgx.Tx) error {
		res, err := tx.Query(ctx, selectCall+" WHERE "+inDays(days)+" AND call_uuid = ANY($1::uuid[])", ids)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(res, func(r pgx.CollectableRow) (*storage.CallRow, error) { return scanCall(r) })
		for _, c := range found {
			// The days are those of all the calls together.
			if slices.Contains(calls, storage.CallRef{UUID: c.UUID, Day: c.Day}) {
				out = append(out, *c)
			}
		}
		return err
	})
	return out, err
}

// linksWhere are the links of a range.
func linksWhere(q *storage.LinkRange, arg func(any) string) string {
	from, to := q.Days()
	// The days are in the text, so that the plan has only their tables.
	where := " WHERE call_day BETWEEN '" + from.String() + "' AND '" + to.String() + "' AND first AND (kind = 'probable' OR state <> 'automatic')" +
		" AND found_at >= " + arg(q.From) + " AND found_at < " + arg(q.To)
	if q.State != "" {
		where += " AND state = " + arg(q.State)
	}
	if q.Method != "" {
		where += " AND method = " + arg(q.Method)
	}
	if q.ConfidenceBelow != 0 {
		where += " AND confidence < " + arg(q.ConfidenceBelow)
	}
	if q.After != nil {
		where += " AND (found_at, id) < (" + arg(q.After.FoundAt) + ", " + arg(pgUUID(q.After.ID)) + ")"
	}
	return where + " AND NOT EXISTS (SELECT FROM calls.leg_link n WHERE n.call_day = l.call_day AND n.call_uuid = l.call_uuid AND n.other_uuid = l.other_uuid AND n.id > l.id)"
}

type arguments []any

func (a *arguments) add(v any) string {
	*a = append(*a, v)
	return "$" + strconv.Itoa(len(*a))
}

// CountLinks implements storage.LinkReader.
func (r *Reader) CountLinks(ctx context.Context, q storage.LinkRange, timeout time.Duration) (n int64, err error) {
	if q = q.Whole(); q.Validate() != nil {
		return 0, storage.ErrInvalid
	}
	var a arguments
	where := linksWhere(&q, a.add)
	err = r.readWithin(ctx, "links", timeout, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM calls.leg_link l"+where, a...).Scan(&n)
	})
	return n, err
}

// ListLinks implements storage.LinkReader.
func (r *Reader) ListLinks(ctx context.Context, q storage.LinkRange, timeout time.Duration) (out []storage.Link, next *storage.LinkCursor, err error) {
	if err := q.Validate(); err != nil {
		return nil, nil, err
	}
	var a arguments
	where := linksWhere(&q, a.add)
	err = r.readWithin(ctx, "links", timeout, func(ctx context.Context, tx pgx.Tx) error {
		res, err := tx.Query(ctx, "SELECT "+linkColumns+" FROM calls.leg_link l"+where+" ORDER BY found_at DESC, id DESC LIMIT "+a.add(q.Limit+1), a...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(res, scanLink)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	out, next = storage.CutLinks(out, q.Limit)
	return out, next, nil
}
