// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// The day is the file.
var linkColumns = strings.Join(rows.LinkColumns[1:], ", ")

func linkValues(l *storage.Link, _ storage.Date) []any {
	var confidence any
	if l.Confidence != 0 {
		confidence = int64(l.Confidence)
	}
	return []any{
		l.ID[:], l.Call.UUID[:], l.Other.UUID[:], l.Other.Day.String(), flag(l.First), l.Method, l.Kind, confidence, flag(l.Transfer),
		l.State, string(l.Evidence), micros(l.FoundAt), micros(l.At), filled(l.ByID), filled(l.ByName), filled(l.Note),
	}
}

func filled(s string) any {
	if s == "" {
		return nil
	}
	return rows.Text(s)
}

// AddLinks implements storage.LinkWriter. The files of several days are not
// one transaction: after an error the caller tries again, and the rows that
// are stored are skipped.
func (s *Store) AddLinks(ctx context.Context, l []storage.Link) ([]bool, error) {
	kept := make([]bool, len(l))
	if len(l) == 0 {
		return kept, nil
	}
	if s.o.Paused() {
		return nil, storage.ErrPaused
	}
	s.mu.Lock() // no day closes meanwhile
	defer s.mu.Unlock()
	byDay := map[storage.Date][]int{}
	for i := range l {
		byDay[l[i].Call.Day] = append(byDay[l[i].Call.Day], i)
	}
	for d, list := range byDay {
		open, err := s.addLinks(ctx, d, l, list)
		if err != nil {
			return nil, classify(err)
		}
		for _, i := range list {
			kept[i] = open
		}
	}
	return kept, nil
}

func (s *Store) addLinks(ctx context.Context, d storage.Date, l []storage.Link, list []int) (open bool, err error) {
	days, err := collect(ctx, s.files.ops.write, scanDay, "SELECT "+dayColumns+" FROM storage_day WHERE type = ? AND day = ?", string(storage.TypeLegLink), d.String())
	if err != nil || len(days) == 0 || !rows.Open(&days[0]) {
		return false, err
	}
	f, err := s.files.acquire(ctx, storage.TypeDay{Type: storage.TypeLegLink, Day: d}, toCreate)
	if err != nil {
		return false, err
	}
	defer s.files.release(f)
	tx, err := f.write.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }() // nothing to do after a commit
	t := &rows.Table{Name: "leg_link", Columns: rows.LinkColumns[1:]}
	for _, i := range list {
		t.Rows = append(t.Rows, linkValues(&l[i], d))
	}
	if _, err := insert(ctx, tx, t); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func scanLink(d storage.Date) func(r scanner) (storage.Link, error) {
	return func(r scanner) (l storage.Link, err error) {
		var id, call, other []byte
		var day, evidence string
		var confidence sql.NullInt64
		var found, at int64
		var byID, byName, note sql.NullString
		if err := r.Scan(&id, &call, &other, &day, &l.First, &l.Method, &l.Kind, &confidence, &l.Transfer, &l.State, &evidence, &found, &at, &byID, &byName, &note); err != nil {
			return l, err
		}
		copy(l.ID[:], id)
		copy(l.Call.UUID[:], call)
		copy(l.Other.UUID[:], other)
		l.Call.Day, l.Confidence, l.Evidence = d, int(confidence.Int64), []byte(evidence)
		l.FoundAt, l.At, l.ByID, l.ByName, l.Note = fromMicros(found), fromMicros(at), byID.String, byName.String, note.String
		l.Other.Day, err = storage.ParseDate(day)
		return l, err
	}
}

// Links implements storage.LinkReader.
func (r *Reader) Links(ctx context.Context, calls []storage.CallRef, timeout time.Duration) (map[writeq.UUID][]storage.Link, error) {
	if len(calls) > storage.MaxList {
		return nil, storage.ErrInvalid
	}
	byDay := map[storage.Date][]any{}
	for _, c := range calls {
		byDay[c.Day] = append(byDay[c.Day], c.UUID[:])
	}
	out := map[writeq.UUID][]storage.Link{}
	if len(calls) == 0 {
		return out, nil
	}
	err := r.readWithin(ctx, "links", timeout, func(ctx context.Context) error {
		for d, ids := range byDay {
			// A day without a file has none.
			if err := r.in(ctx, storage.TypeDay{Type: storage.TypeLegLink, Day: d}, func(db *sql.DB) error {
				p := params{}
				list := ""
				for i, id := range ids {
					if i > 0 {
						list += ", "
					}
					list += p.add(id)
				}
				found, err := collect(ctx, db, scanLink(d), "SELECT "+linkColumns+" FROM leg_link l WHERE call_uuid IN ("+list+")"+
					" AND id = (SELECT max(id) FROM leg_link n WHERE n.call_uuid = l.call_uuid AND n.other_uuid = l.other_uuid) ORDER BY call_uuid, other_uuid", p...)
				for _, l := range found {
					out[l.Call.UUID] = append(out[l.Call.UUID], l)
				}
				return err
			}); err != nil {
				return err
			}
		}
		return nil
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
	byDay := map[storage.Date][]any{}
	for i := range calls {
		byDay[calls[i].Day] = append(byDay[calls[i].Day], calls[i].UUID[:])
	}
	if len(calls) == 0 {
		return nil, nil
	}
	err = r.readWithin(ctx, "links", timeout, func(ctx context.Context) error {
		for d, ids := range byDay {
			if err := r.in(ctx, storage.TypeDay{Type: storage.TypeCall, Day: d}, func(db *sql.DB) error {
				found, err := collect(ctx, db, func(s scanner) (*storage.CallRow, error) { return scanCall(s, d) },
					selectCall+" WHERE call_uuid IN (?"+strings.Repeat(", ?", len(ids)-1)+")", ids...)
				for _, c := range found {
					out = append(out, *c)
				}
				return err
			}); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// linksWhere are the links of a range in the file of a day.
func linksWhere(q *storage.LinkRange, p *params) string {
	where := " WHERE first AND (kind = 'probable' OR state <> 'automatic') AND found_at >= " + p.add(micros(q.From)) + " AND found_at < " + p.add(micros(q.To))
	if q.State != "" {
		where += " AND state = " + p.add(q.State)
	}
	if q.Method != "" {
		where += " AND method = " + p.add(q.Method)
	}
	if q.ConfidenceBelow != 0 {
		where += " AND confidence < " + p.add(q.ConfidenceBelow)
	}
	if q.After != nil {
		where += " AND (found_at, id) < (" + p.add(micros(q.After.FoundAt)) + ", " + p.add(q.After.ID[:]) + ")"
	}
	return where + " AND NOT EXISTS (SELECT 1 FROM leg_link n WHERE n.call_uuid = l.call_uuid AND n.other_uuid = l.other_uuid AND n.id > l.id)"
}

// eachLinkDay reads the file of each day whose links can be in the range.
func (r *Reader) eachLinkDay(ctx context.Context, q *storage.LinkRange, timeout time.Duration, fn func(ctx context.Context, d storage.Date, db *sql.DB) error) error {
	return r.readWithin(ctx, "links", timeout, func(ctx context.Context) error {
		first, last := q.Days()
		for d := last; d >= first; d = d.Add(-1) {
			if err := r.in(ctx, storage.TypeDay{Type: storage.TypeLegLink, Day: d}, func(db *sql.DB) error { return fn(ctx, d, db) }); err != nil {
				return err
			}
		}
		return nil
	})
}

// CountLinks implements storage.LinkReader.
func (r *Reader) CountLinks(ctx context.Context, q storage.LinkRange, timeout time.Duration) (total int64, err error) {
	if q = q.Whole(); q.Validate() != nil {
		return 0, storage.ErrInvalid
	}
	err = r.eachLinkDay(ctx, &q, timeout, func(ctx context.Context, _ storage.Date, db *sql.DB) error {
		p, n := params{}, int64(0)
		where := linksWhere(&q, &p)
		err := db.QueryRowContext(ctx, "SELECT count(*) FROM leg_link l"+where, p...).Scan(&n)
		total += n
		return err
	})
	return total, err
}

// ListLinks implements storage.LinkReader.
func (r *Reader) ListLinks(ctx context.Context, q storage.LinkRange, timeout time.Duration) ([]storage.Link, *storage.LinkCursor, error) {
	if err := q.Validate(); err != nil {
		return nil, nil, err
	}
	var out []storage.Link
	err := r.eachLinkDay(ctx, &q, timeout, func(ctx context.Context, d storage.Date, db *sql.DB) error {
		p := params{}
		where := linksWhere(&q, &p)
		found, err := collect(ctx, db, scanLink(d), "SELECT "+linkColumns+" FROM leg_link l"+where+" ORDER BY found_at DESC, id DESC LIMIT "+p.add(q.Limit+1), p...)
		out = append(out, found...)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(out, func(a, b storage.Link) int {
		return cmp.Or(b.FoundAt.Compare(a.FoundAt), bytes.Compare(b.ID[:], a.ID[:]))
	})
	out, next := storage.CutLinks(out, q.Limit)
	return out, next, nil
}
