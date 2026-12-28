// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// Acknowledge implements storage.Writer.
func (s *Store) Acknowledge(ctx context.Context, a storage.Acknowledgement) error {
	if s.o.Paused() {
		return storage.ErrPaused
	}
	s.mu.Lock() // no day closes meanwhile
	defer s.mu.Unlock()
	return classify(s.acknowledge(ctx, a))
}

func (s *Store) acknowledge(ctx context.Context, a storage.Acknowledgement) error {
	days, err := collect(ctx, s.files.ops.write, scanDay, "SELECT "+dayColumns+" FROM storage_day WHERE type = ? AND day = ?", string(storage.TypeFindingAck), a.Call.Day.String())
	if err != nil {
		return err
	}
	if len(days) == 0 || !rows.Open(&days[0]) {
		return fmt.Errorf("%w: %s", storage.ErrDayDropped, a.Call.Day)
	}
	f, err := s.files.acquire(ctx, storage.TypeDay{Type: storage.TypeFindingAck, Day: a.Call.Day}, toCreate)
	if err != nil {
		return err
	}
	defer s.files.release(f)
	id := s.ids.Next(s.o.Clock.Now())
	_, err = f.write.ExecContext(ctx, "INSERT INTO finding_ack (id, call_uuid, rule, state, by_id, by_name, at, note) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		id[:], a.Call.UUID[:], a.Rule, a.State, a.ByID, a.ByName, micros(a.At), sql.NullString{String: a.Note, Valid: a.Note != ""})
	return err
}

// Acknowledgements implements storage.AcknowledgementReader.
func (r *Reader) Acknowledgements(ctx context.Context, calls []storage.CallRef, timeout time.Duration) (map[writeq.UUID][]storage.Acknowledgement, error) {
	if len(calls) > storage.MaxList {
		return nil, storage.ErrInvalid
	}
	byDay := map[storage.Date][]any{}
	for _, c := range calls {
		byDay[c.Day] = append(byDay[c.Day], c.UUID[:])
	}
	out := map[writeq.UUID][]storage.Acknowledgement{}
	if len(calls) == 0 {
		return out, nil
	}
	err := r.readWithin(ctx, "acknowledgements", timeout, func(ctx context.Context) error {
		for d, ids := range byDay {
			// A day without a file has none.
			if err := r.in(ctx, storage.TypeDay{Type: storage.TypeFindingAck, Day: d}, func(db *sql.DB) error {
				p := params{}
				list := "("
				for i, id := range ids {
					if i > 0 {
						list += ", "
					}
					list += p.add(id)
				}
				found, err := db.QueryContext(ctx, "SELECT call_uuid, rule, state, by_id, by_name, at, coalesce(note, '') FROM finding_ack a WHERE call_uuid IN "+list+")"+
					" AND id = (SELECT max(id) FROM finding_ack b WHERE b.call_uuid = a.call_uuid AND b.rule = a.rule) ORDER BY rule", p...)
				if err != nil {
					return err
				}
				defer func() { _ = found.Close() }()
				for found.Next() {
					a, id, at := storage.Acknowledgement{Call: storage.CallRef{Day: d}}, []byte(nil), int64(0)
					if err := found.Scan(&id, &a.Rule, &a.State, &a.ByID, &a.ByName, &at, &a.Note); err != nil {
						return err
					}
					a.At = fromMicros(at)
					if copy(a.Call.UUID[:], id); a.State == storage.FindingAcknowledged {
						out[a.Call.UUID] = append(out[a.Call.UUID], a)
					}
				}
				return found.Err()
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
