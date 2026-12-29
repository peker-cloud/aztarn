// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/rows"
)

// maxReads is the number of reads at the same time; another one waits
// within its time limit.
const maxReads = 4

// Reader reads the files of a data directory. A read opens one file after
// another. The writer stores the call after its detail, so a call that is
// read has it.
type Reader struct {
	o     Options
	files *files
	slots chan struct{}

	background bool // for jobs (Background)

	// slow makes every read take this long inside SQLite, in tests.
	slow func() time.Duration
	// chosen runs between the choice of the days of a search and their
	// reading, in tests.
	chosen func()
}

var _ storage.Reader = (*Reader)(nil)

func newReader(o Options, f *files) *Reader {
	return &Reader{o: o, files: f, slots: make(chan struct{}, maxReads)}
}

// OpenReader opens a data directory for a command that only reads, also
// while a collector writes to it. It does not migrate: a directory of
// another version is refused (AZ-1202, AZ-1203).
func OpenReader(ctx context.Context, o Options) (*Reader, error) {
	o, err := o.withDefaults()
	if err != nil {
		return nil, err
	}
	if err := checkDir(o.Dir, false); err != nil {
		return nil, startError(err)
	}
	f, err := openFiles(ctx, o.Dir, false, o.Clock, o.migrations)
	if err != nil {
		return nil, startError(err)
	}
	r := newReader(o, f)
	v, err := r.Version(ctx)
	switch known := len(o.migrations[opsFamily]); {
	case err != nil:
	case v > known:
		err = errcode.New(errcode.StorageSchemaNewer, v, known)
	case v < known:
		err = errcode.New(errcode.StorageMigrationsPending, known-v)
	}
	if err != nil {
		_ = r.Close()
		return nil, startError(err)
	}
	return r, nil
}

// Close waits for the reads in progress and closes every file.
func (r *Reader) Close() error {
	for range maxReads {
		r.slots <- struct{}{}
	}
	defer func() {
		for range maxReads {
			<-r.slots
		}
	}()
	return r.files.close()
}

// Version returns the stored schema version.
func (r *Reader) Version(ctx context.Context) (int, error) {
	v, err := userVersion(ctx, r.files.ops.read)
	return v, classify(err)
}

// read runs fn within the read time limit, which interrupts SQLite, and
// measures it as op.
func (r *Reader) read(ctx context.Context, op string, fn func(ctx context.Context) error) error {
	return r.readWithin(ctx, op, 0, fn)
}

// readWithin is read with a time limit of its own unless it is 0.
func (r *Reader) readWithin(ctx context.Context, op string, limit time.Duration, fn func(ctx context.Context) error) error {
	start := r.o.Clock.Now()
	rctx, cancel := context.WithTimeout(ctx, r.limited(limit))
	defer cancel()
	err := func() error {
		select {
		case r.slots <- struct{}{}:
		case <-rctx.Done():
			return rctx.Err()
		}
		defer func() { <-r.slots }()
		if r.slow != nil && r.slow() > 0 {
			end := r.slow().Milliseconds()
			if _, err := r.files.ops.read.ExecContext(rctx, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < ?) SELECT max(x) FROM c", end*100_000); err != nil {
				return err
			}
		}
		return fn(rctx)
	}()
	switch {
	case err != nil && errors.Is(ctx.Err(), context.Canceled):
		err = ctx.Err()
	case err != nil && rctx.Err() != nil:
		err = fmt.Errorf("%w: %w", storage.ErrTimeout, context.DeadlineExceeded)
	default:
		err = classify(err)
	}
	result := "ok"
	switch {
	case errors.Is(err, storage.ErrTimeout):
		result = "timeout"
	case errors.Is(err, context.Canceled):
		result = "canceled"
	case err != nil:
		result = "error"
	}
	if op != "" {
		r.o.Metrics.Histogram("collector_storage_read_seconds", op, result).Observe(r.o.Clock.Now().Sub(start).Seconds())
	}
	return err
}

// in runs fn on the file of a day; nothing without one.
func (r *Reader) in(ctx context.Context, k storage.TypeDay, fn func(db *sql.DB) error) error {
	f, err := r.files.acquire(ctx, k, toRead)
	if f == nil || err != nil {
		return err
	}
	defer r.files.release(f)
	if err := fn(f.read); err != nil {
		return fmt.Errorf("%s of %s: %w", k.Type, k.Day, err)
	}
	return nil
}

// Days implements storage.Reader.
func (r *Reader) Days(ctx context.Context) (out []storage.Day, err error) {
	err = r.read(ctx, "", func(ctx context.Context) (err error) {
		out, err = r.listDays(ctx)
		return err
	})
	return out, err
}

// listDays returns the days as other backends do: only calls have start
// times.
func (r *Reader) listDays(ctx context.Context) ([]storage.Day, error) {
	out, err := listDays(ctx, r.files.ops.read)
	for i := range out {
		if out[i].Type != storage.TypeCall {
			out[i].MinStart, out[i].MaxStart = nil, nil
		}
	}
	return out, err
}

// Measure returns the stored bytes, with indexes, per data type.
func (r *Reader) Measure(context.Context) (map[storage.DayType]int64, error) {
	sizes, err := r.files.sizes()
	if err != nil {
		return nil, classify(err)
	}
	out := map[storage.DayType]int64{}
	for _, t := range storage.DayTypes {
		out[t] = 0
	}
	for k, n := range sizes {
		out[k.Type] += n
	}
	return out, nil
}

// DaySizes returns the bytes that each stored day has now, with indexes.
func (r *Reader) DaySizes(context.Context) (map[storage.TypeDay]int64, error) {
	sizes, err := r.files.sizes()
	return sizes, classify(err)
}

// LastJobs summarizes the newest maintenance; nil without any. Backups,
// restores and rehydrations are not maintenance.
func (r *Reader) LastJobs(ctx context.Context) (out *storage.JobSummary, err error) {
	err = r.read(ctx, "", func(ctx context.Context) error {
		var at *int64
		var failed int
		err := r.files.ops.read.QueryRowContext(ctx, "WITH m AS (SELECT * FROM storage_job WHERE kind NOT IN ('backup', 'restore', 'rehydrate')), last AS (SELECT max(ended_at) AS at FROM m)"+
			" SELECT at, (SELECT count(*) FROM m WHERE result = 'failed' AND id IN"+
			" (SELECT max(id) FROM m WHERE ended_at > at - 86400000000 GROUP BY kind, type, day)) FROM last").Scan(&at, &failed)
		if err == nil && at != nil {
			out = &storage.JobSummary{At: fromMicros(*at), Failed: failed}
		}
		return err
	})
	return out, err
}

var selectCall = "SELECT " + strings.Join(rows.CallColumns[1:], ", ") + " FROM call"

// ReadCall implements storage.Reader. Without the day of the call, it
// looks in the primary key of each stored day.
func (r *Reader) ReadCall(ctx context.Context, ref storage.CallRef, s access.Scope) (*storage.StoredCall, error) {
	out := &storage.StoredCall{State: storage.StateNotFound}
	err := r.read(ctx, "call", func(ctx context.Context) error {
		days, err := listDays(ctx, r.files.ops.read)
		if err != nil {
			return err
		}
		try := []storage.Date{}
		for i := len(days) - 1; i >= 0; i-- { // newest first, the day that was asked for before
			d := &days[i]
			switch {
			case d.Type != storage.TypeCall || d.State == storage.DayDropped || d.MinStart == nil:
			case d.Day == ref.Day:
				try = slices.Insert(try, 0, d.Day)
			default:
				try = append(try, d.Day)
			}
		}
		var row *storage.CallRow
		for _, d := range try {
			err := r.in(ctx, storage.TypeDay{Type: storage.TypeCall, Day: d}, func(db *sql.DB) (err error) {
				row, err = scanCall(db.QueryRowContext(ctx, selectCall+" WHERE call_uuid = ?", ref.UUID[:]), d)
				if errors.Is(err, sql.ErrNoRows) {
					err = nil
				}
				return err
			})
			if err != nil {
				return err
			}
			if row != nil && !s.Allows(row.Places()) {
				return nil
			}
			if row != nil {
				out.State, out.Row = storage.StateFound, *row
				return r.detail(ctx, days, out)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// block is a stored block; data is nil for one that was over the limit.
type block struct {
	dict int64
	data []byte
}

func scanBlock(row scanner) (b block, err error) {
	var absent bool
	err = row.Scan(&b.dict, &absent, &b.data)
	if !absent && b.data == nil {
		b.data = []byte{}
	}
	return b, err
}

const blockColumns = "dict_id, block IS NULL, block"

// detail adds the detail, the late additions and the state of the day to a
// call.
func (r *Reader) detail(ctx context.Context, days []storage.Day, out *storage.StoredCall) error {
	id := out.Row.UUID[:]
	unreadable := func(err error) error {
		u, ok := errors.AsType[*calldetail.Unreadable](err)
		if ok {
			out.Version = u.Version()
			return nil
		}
		return err
	}
	var found []block
	var late []block
	for i := range days {
		d := &days[i]
		if d.Day == out.Row.Day && (d.Type == storage.TypeCall || d.Type == storage.TypeDetail) {
			out.Archived = out.Archived || d.ArchivedAt != nil
			out.Rehydrated = out.Rehydrated || d.Origin == storage.OriginRehydrated && d.State != storage.DayDropped
		}
		if d.Type != storage.TypeDetail || d.State == storage.DayDropped {
			continue
		}
		// An addition can be stored under another day than its call.
		if err := r.in(ctx, storage.TypeDay{Type: d.Type, Day: d.Day}, func(db *sql.DB) error {
			if d.Day == out.Row.Day {
				var err error
				if found, err = collect(ctx, db, scanBlock, "SELECT "+blockColumns+" FROM call_detail WHERE call_uuid = ?", id); err != nil {
					return err
				}
			}
			more, err := collect(ctx, db, scanBlock, "SELECT "+blockColumns+" FROM call_addition WHERE call_uuid = ? ORDER BY addition_uuid", id)
			late = append(late, more...)
			return err
		}); err != nil {
			return err
		}
	}
	switch {
	case len(found) == 0:
		out.State = storage.StateDetailExpired
	case found[0].data == nil:
		out.State = storage.StateDetailTooLarge
	default:
		var err error
		if out.Detail, err = calldetail.DecodeDetail(calldetail.Block{Schema: calldetail.Schema, DictID: uint32(found[0].dict), Data: found[0].data}); err != nil {
			out.State, out.Detail = storage.StateDetailUnreadable, nil
			if err := unreadable(err); err != nil {
				return err
			}
		}
	}
	for _, b := range late {
		if b.data == nil {
			continue // over the limit: nothing of it was stored
		}
		a, err := calldetail.DecodeLate(calldetail.Block{Schema: calldetail.Schema, DictID: uint32(b.dict), Data: b.data})
		if err != nil {
			if err := unreadable(err); err != nil { // the call itself stays readable
				return err
			}
			continue
		}
		out.Additions = append(out.Additions, a)
	}
	rows.SortAdditions(out.Additions)
	return nil
}

// daysBetween returns the days of a type that hold times from from until
// before to, ordered by the smallest one. A record can be stored under
// another day than that of its time.
func (r *Reader) daysBetween(ctx context.Context, t storage.DayType, from, to time.Time) ([]storage.Day, error) {
	return collect(ctx, r.files.ops.read, scanDay, "SELECT "+dayColumns+" FROM storage_day"+
		" WHERE type = ? AND state <> 'dropped' AND min_start < ? AND max_start >= ? ORDER BY min_start, day", string(t), micros(to), micros(from))
}

func compareCalls(a, b *storage.CallRow) int {
	return cmp.Or(a.FirstAt.Compare(b.FirstAt), slices.Compare(a.UUID[:], b.UUID[:]))
}

// ListCalls implements storage.Reader.
func (r *Reader) ListCalls(ctx context.Context, q storage.CallRange) (*storage.CallPage, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	from, after := q.From, writeq.UUID{}
	cond, paged := " WHERE start_at >= ?1 AND start_at < ?2", false
	if q.After != nil && !q.After.Start.Before(from) {
		from, after = q.After.Start, q.After.UUID
		cond, paged = " WHERE (start_at, call_uuid) > (?1, ?4) AND start_at < ?2", true
	}
	p := &storage.CallPage{}
	err := r.read(ctx, "list", func(ctx context.Context) error {
		days, err := r.daysBetween(ctx, storage.TypeCall, from, q.To)
		if err != nil {
			return err
		}
		var list []*storage.CallRow
		for _, d := range days {
			// The remaining days only hold calls that start later than the
			// page ends.
			if len(list) > q.Limit && d.MinStart.After(list[q.Limit].FirstAt) {
				break
			}
			if err := r.in(ctx, storage.TypeDay{Type: d.Type, Day: d.Day}, func(db *sql.DB) error {
				args := []any{micros(from), micros(q.To), q.Limit + 1}
				if paged {
					args = append(args, after[:])
				}
				more, err := collect(ctx, db, func(row scanner) (*storage.CallRow, error) { return scanCall(row, d.Day) },
					selectCall+cond+" ORDER BY start_at, call_uuid LIMIT ?3", args...)
				list = append(list, more...)
				return err
			}); err != nil {
				return err
			}
			slices.SortFunc(list, compareCalls)
			list = list[:min(len(list), q.Limit+1)]
		}
		if len(list) > q.Limit {
			list = list[:q.Limit]
			last := list[q.Limit-1]
			p.Next = &storage.Cursor{Start: last.FirstAt, UUID: last.UUID}
		}
		p.Rows = make([]storage.CallRow, len(list))
		for i, c := range list {
			p.Rows[i] = *c
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

func compareAggregates(a, b storage.AggregateValue) int {
	return cmp.Or(a.Minute.Compare(b.Minute), strings.Compare(a.Node, b.Node), strings.Compare(a.SourceAddr, b.SourceAddr), strings.Compare(a.Name, b.Name))
}

func scanAggregate(row scanner) (v storage.AggregateValue, err error) {
	var minute, n int64
	err = row.Scan(&minute, &v.Node, &v.SourceAddr, &v.Name, &n)
	v.Minute, v.Count = fromMicros(minute), uint64(n)
	return v, err
}

// ReadAggregates implements storage.Reader. The rows of a minute can be in
// several files. The first values of the whole are among the first ones of
// each file.
func (r *Reader) ReadAggregates(ctx context.Context, q storage.AggregateRange) (*storage.AggregatePage, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	table := map[storage.DayType]string{storage.TypeMinute: "minute_aggregate", storage.TypeNonInvite: "non_invite_aggregate"}[q.Type]
	from := q.From
	query := "SELECT minute, node_id, source_addr, name, sum(count) FROM " + table + " WHERE minute >= ? AND minute < ?"
	var args []any
	if a := q.After; a != nil {
		if a.Minute.After(from) {
			from = a.Minute
		}
		query += " AND (minute, node_id, source_addr, name) > (?, ?, ?, ?)"
		args = []any{micros(a.Minute), a.Node, a.SourceAddr, a.Name}
	}
	query += " GROUP BY 1, 2, 3, 4 ORDER BY 1, 2, 3, 4 LIMIT ?"
	args = append(append([]any{micros(from), micros(q.To)}, args...), q.Limit+1)
	p := &storage.AggregatePage{}
	err := r.read(ctx, "aggregates", func(ctx context.Context) error {
		days, err := r.daysBetween(ctx, q.Type, from, q.To)
		if err != nil {
			return err
		}
		for _, d := range days {
			if len(p.Values) > q.Limit && d.MinStart.After(p.Values[q.Limit].Minute) {
				break
			}
			if err := r.in(ctx, storage.TypeDay{Type: d.Type, Day: d.Day}, func(db *sql.DB) error {
				more, err := collect(ctx, db, scanAggregate, query, args...)
				p.Values = append(p.Values, more...)
				return err
			}); err != nil {
				return err
			}
			p.Values = sumEqual(p.Values)
			p.Values = p.Values[:min(len(p.Values), q.Limit+1)]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(p.Values) > q.Limit {
		p.Values = p.Values[:q.Limit]
		p.Next = &p.Values[q.Limit-1]
	}
	return p, nil
}

// sumEqual orders values and adds the counts of equal ones.
func sumEqual(l []storage.AggregateValue) []storage.AggregateValue {
	slices.SortStableFunc(l, compareAggregates)
	out := l[:0]
	for _, v := range l {
		if n := len(out); n > 0 && compareAggregates(out[n-1], v) == 0 {
			out[n-1].Count += v.Count
			continue
		}
		out = append(out, v)
	}
	return out
}
