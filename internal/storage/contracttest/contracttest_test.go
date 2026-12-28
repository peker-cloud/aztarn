// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// reference is the smallest backend that follows the contract: it shows
// that the contract tests can pass, and what they mean.
type reference struct {
	mu       sync.Mutex
	recs     map[string]writeq.Record // by key
	rows     map[string]writeq.AggregateRow
	quality  map[writeq.UUID]writeq.QualityRow
	acks     []storage.Acknowledgement
	links    []storage.Link
	days     map[storage.DayType]map[storage.Date]*storage.Day
	failAt   int // -1: never
	slow     time.Duration
	isPaused bool
	chosen   func()
}

func newReference(*testing.T) *Backend {
	r := &reference{recs: map[string]writeq.Record{}, rows: map[string]writeq.AggregateRow{}, quality: map[writeq.UUID]writeq.QualityRow{}, days: map[storage.DayType]map[storage.Date]*storage.Day{}, failAt: -1}
	return &Backend{
		Writer: r, Reader: r, Background: r, Maintainer: r,
		FailAfter:       func(n int) { r.failAt = n },
		SlowReads:       func(d time.Duration) { r.slow = d },
		AfterDays:       func(fn func()) { r.chosen = fn },
		AfterDetailDays: func(fn func()) { r.chosen = fn },
		Pause:           func(p bool) { r.isPaused = p },
	}
}

// Requirements: 003/FR-004, 003/FR-006, 003/FR-025, 003/FR-027, 003/FR-028, 003/FR-029, 004/FR-018
func TestContractOnReference(t *testing.T) { Run(t, newReference) }

func (r *reference) Ready(context.Context) error { return nil }

func (r *reference) Acknowledge(_ context.Context, a storage.Acknowledgement) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isPaused {
		return storage.ErrPaused
	}
	if !r.stored(storage.TypeFindingAck, a.Call.Day) {
		return storage.ErrDayDropped
	}
	r.acks = append(r.acks, a)
	return nil
}

func (r *reference) Acknowledgements(_ context.Context, calls []storage.CallRef, _ time.Duration) (map[writeq.UUID][]storage.Acknowledgement, error) {
	if len(calls) > storage.MaxList {
		return nil, storage.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[writeq.UUID][]storage.Acknowledgement{}
	for _, c := range calls {
		last := map[string]storage.Acknowledgement{}
		for _, a := range r.acks {
			if a.Call == c && r.stored(storage.TypeFindingAck, c.Day) {
				last[a.Rule] = a
			}
		}
		for _, rule := range slices.Sorted(maps.Keys(last)) {
			if last[rule].State == storage.FindingAcknowledged {
				out[c.UUID] = append(out[c.UUID], last[rule])
			}
		}
	}
	return out, nil
}

func (r *reference) AddLinks(_ context.Context, l []storage.Link) ([]bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isPaused {
		return nil, storage.ErrPaused
	}
	return r.addLinks(l), nil
}

func (r *reference) addLinks(l []storage.Link) []bool {
	kept := make([]bool, len(l))
	for i := range l {
		kept[i] = r.stored(storage.TypeLegLink, l[i].Call.Day)
		if kept[i] && !slices.ContainsFunc(r.links, func(x storage.Link) bool { return x.ID == l[i].ID }) {
			r.links = append(r.links, l[i])
		}
	}
	return kept
}

// current are the links that count, by the pair.
func (r *reference) current() (out []storage.Link) {
	list := slices.Clone(r.links)
	slices.SortFunc(list, func(a, b storage.Link) int {
		return cmp.Or(bytes.Compare(a.Call.UUID[:], b.Call.UUID[:]), bytes.Compare(a.Other.UUID[:], b.Other.UUID[:]), bytes.Compare(b.ID[:], a.ID[:]))
	})
	for _, l := range list {
		if n := len(out); r.stored(storage.TypeLegLink, l.Call.Day) && (n == 0 || out[n-1].Call != l.Call || out[n-1].Other != l.Other) {
			out = append(out, l)
		}
	}
	return out
}

func (r *reference) Links(_ context.Context, calls []storage.CallRef, _ time.Duration) (map[writeq.UUID][]storage.Link, error) {
	if len(calls) > storage.MaxList {
		return nil, storage.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[writeq.UUID][]storage.Link{}
	for _, l := range r.current() {
		if slices.Contains(calls, l.Call) {
			out[l.Call.UUID] = append(out[l.Call.UUID], l)
		}
	}
	return out, nil
}

func (r *reference) ReadRows(_ context.Context, calls []storage.CallRef, _ time.Duration) (out []storage.CallRow, err error) {
	if len(calls) > storage.MaxList {
		return nil, storage.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.recs {
		if c, ok := rec.(*writeq.CallRecord); ok && r.stored(storage.TypeCall, c.Day) && slices.Contains(calls, storage.CallRef{UUID: c.UUID, Day: c.Day}) {
			row := *c
			row.Detail, row.DetailDictID = nil, 0
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *reference) CountLinks(ctx context.Context, q storage.LinkRange, timeout time.Duration) (n int64, err error) {
	q.After, q.Limit = nil, storage.MaxList
	for {
		l, next, err := r.ListLinks(ctx, q, timeout)
		if n += int64(len(l)); err != nil || next == nil {
			return n, err
		}
		q.After = next
	}
}

func (r *reference) ListLinks(_ context.Context, q storage.LinkRange, _ time.Duration) (out []storage.Link, next *storage.LinkCursor, err error) {
	if err := q.Validate(); err != nil {
		return nil, nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	order := func(a storage.LinkCursor, b storage.Link) int {
		return cmp.Or(b.FoundAt.Compare(a.FoundAt), bytes.Compare(b.ID[:], a.ID[:]))
	}
	for _, l := range r.current() {
		if l.First && (l.Confidence != 0 || l.State != "automatic") && !l.FoundAt.Before(q.From) && l.FoundAt.Before(q.To) &&
			(q.State == "" || l.State == q.State) && (q.Method == "" || l.Method == q.Method) &&
			(q.ConfidenceBelow == 0 || l.Confidence != 0 && l.Confidence < q.ConfidenceBelow) && (q.After == nil || order(*q.After, l) < 0) {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b storage.Link) int { return order(storage.LinkCursor{FoundAt: a.FoundAt, ID: a.ID}, b) })
	out, next = storage.CutLinks(out, q.Limit)
	return out, next, nil
}

func (r *reference) stored(t storage.DayType, d storage.Date) bool {
	day := r.days[t][d]
	return day != nil && day.State != storage.DayDropped
}

func (r *reference) Write(_ context.Context, batch []writeq.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isPaused {
		return storage.ErrPaused
	}
	recs, rows, quality := maps.Clone(r.recs), maps.Clone(r.rows), maps.Clone(r.quality)
	for i := range len(batch) + 1 {
		if i == r.failAt {
			r.failAt = -1
			return errors.New("injected failure")
		}
		if i == len(batch) {
			break
		}
		if l, ok := batch[i].(*writeq.Link); ok {
			r.addLinks([]storage.Link{*l})
			continue
		}
		if a, ok := batch[i].(*writeq.AggregateRows); ok {
			for _, row := range a.Rows {
				if _, dup := rows[row.RowID]; !dup {
					rows[row.RowID] = row
				}
			}
			continue
		}
		if q, ok := batch[i].(*writeq.QualityRows); ok {
			for _, row := range q.Rows {
				if _, dup := quality[row.ID]; !dup {
					quality[row.ID] = row
				}
			}
			continue
		}
		if k := batch[i].Keys()[0]; recs[k] == nil {
			recs[k] = batch[i]
		}
	}
	r.recs, r.rows, r.quality = recs, rows, quality
	for _, rec := range recs {
		if c, ok := rec.(*writeq.CallRecord); ok {
			if d := r.days[storage.TypeCall][c.Day]; d.MinStart == nil || c.FirstAt.Before(*d.MinStart) {
				d.MinStart = &c.FirstAt
			}
		}
	}
	return nil
}

func (r *reference) wait(ctx context.Context) error {
	if r.slow == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, min(r.slow, ReadTimeout))
	defer cancel()
	<-ctx.Done()
	return storage.ErrTimeout
}

func (r *reference) ReadQuality(ctx context.Context, q storage.QualityRange, fn func(*writeq.QualityRow) error) error {
	if err := q.Validate(); err != nil {
		return err
	}
	if err := r.wait(ctx); err != nil {
		return err
	}
	filters, ok := q.Filters()
	if !ok {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.quality {
		hidden := slices.ContainsFunc(filters, func(f storage.QualityFilter) bool { return !slices.Contains(f.Values, column(&x, f.Column)) })
		if hidden || x.Quarter != q.Quarters || x.At.Before(q.From) || !x.At.Before(q.To) || !r.stored(q.Type(), storage.DateOf(x.At)) {
			continue
		}
		if err := fn(&x); err != nil {
			return err
		}
	}
	return nil
}

func (r *reference) QualityNames(ctx context.Context, q storage.QualityRange) ([]string, error) {
	if q.Column() == "" {
		return nil, storage.ErrInvalid
	}
	names := map[string]bool{}
	err := r.ReadQuality(ctx, q, func(x *writeq.QualityRow) error { names[column(x, q.Column())] = true; return nil })
	return slices.Sorted(maps.Keys(names)), err
}

func row(c *writeq.CallRecord) storage.CallRow {
	out := *c
	out.Detail, out.DetailDictID = nil, 0
	return out
}

func (r *reference) Search(ctx context.Context, q storage.SearchStep) (*storage.SearchResult, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	if r.slow > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(q.Timeout):
			return nil, storage.ErrTimeout
		}
	}
	if fn := r.chosen; fn != nil {
		r.chosen = nil
		fn()
		return nil, storage.ErrDayDropped
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var recs []*writeq.CallRecord
	for _, rec := range r.recs {
		if c, ok := rec.(*writeq.CallRecord); ok && r.stored(storage.TypeCall, c.Day) {
			recs = append(recs, c)
		}
	}
	found, more := Expected(recs, q)
	out := &storage.SearchResult{More: more}
	for _, c := range found {
		out.Rows = append(out.Rows, row(c))
	}
	return out, nil
}

func (r *reference) Details(ctx context.Context, day storage.Date, calls []writeq.UUID, fn func(*storage.DetailBlock) error) error {
	if len(calls) == 0 || len(calls) > storage.MaxDetails {
		return storage.ErrInvalid
	}
	if err := errors.Join(r.wait(ctx), r.dropped()); err != nil {
		return err
	}
	for _, b := range r.blocksOf(day, calls) {
		if len(b.Block.Data) > calldetail.MaxBlock {
			b.Block.Data = nil
		}
		if err := fn(&b); err != nil {
			return err
		}
	}
	return nil
}

func (r *reference) blocksOf(day storage.Date, calls []writeq.UUID) (out []storage.DetailBlock) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range r.recs {
		var b storage.DetailBlock
		var of storage.Date
		switch x := rec.(type) {
		case *writeq.CallRecord:
			of, b.Call, b.Block.Data, b.Block.DictID = x.Day, x.UUID, x.Detail, x.DetailDictID
		case *writeq.LateAddition:
			of, b.Call, b.Block.Data, b.Block.DictID = x.Day, x.CallUUID, x.Detail, x.DetailDictID
			b.Late = true
		default:
			continue
		}
		near := of == day || b.Late && (of == day.Add(-1) || of == day.Add(1))
		if b.Block.Schema = calldetail.Schema; near && r.stored(storage.TypeDetail, of) && slices.Contains(calls, b.Call) {
			out = append(out, b)
		}
	}
	return out
}

func (r *reference) Release() {}

func (r *reference) ReadCall(ctx context.Context, ref storage.CallRef, s access.Scope) (*storage.StoredCall, error) {
	if err := r.wait(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c, _ := r.recs["call:"+ref.UUID.String()].(*writeq.CallRecord)
	if c == nil || !r.stored(storage.TypeCall, c.Day) || !s.Allows(c.Nodes) {
		return &storage.StoredCall{State: storage.StateNotFound}, nil
	}
	out := &storage.StoredCall{State: storage.StateFound, Row: row(c)}
	for _, rec := range r.recs {
		if a, ok := rec.(*writeq.LateAddition); ok && a.CallUUID == ref.UUID && r.stored(storage.TypeDetail, a.Day) {
			d, err := calldetail.DecodeLate(calldetail.Block{DictID: a.DetailDictID, Data: a.Detail})
			if err != nil {
				return nil, err
			}
			out.Additions = append(out.Additions, d)
		}
	}
	switch {
	case !r.stored(storage.TypeDetail, c.Day):
		out.State = storage.StateDetailExpired
	case len(c.Detail) > calldetail.MaxBlock:
		out.State = storage.StateDetailTooLarge
	default:
		var err error
		if out.Detail, err = calldetail.DecodeDetail(calldetail.Block{DictID: c.DetailDictID, Data: c.Detail}); err != nil {
			u, _ := errors.AsType[*calldetail.Unreadable](err)
			out.State, out.Version = storage.StateDetailUnreadable, u.Version()
		}
	}
	return out, nil
}

func (r *reference) ListCalls(ctx context.Context, q storage.CallRange) (*storage.CallPage, error) {
	if err := errors.Join(q.Validate(), r.wait(ctx)); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	order := func(a, b storage.Cursor) int {
		return cmp.Or(a.Start.Compare(b.Start), bytes.Compare(a.UUID[:], b.UUID[:]))
	}
	p := &storage.CallPage{}
	for _, rec := range r.recs {
		c, ok := rec.(*writeq.CallRecord)
		if ok && r.stored(storage.TypeCall, c.Day) && !c.FirstAt.Before(q.From) && c.FirstAt.Before(q.To) &&
			(q.After == nil || order(storage.Cursor{Start: c.FirstAt, UUID: c.UUID}, *q.After) > 0) {
			p.Rows = append(p.Rows, row(c))
		}
	}
	slices.SortFunc(p.Rows, func(a, b storage.CallRow) int {
		return order(storage.Cursor{Start: a.FirstAt, UUID: a.UUID}, storage.Cursor{Start: b.FirstAt, UUID: b.UUID})
	})
	if len(p.Rows) > q.Limit {
		p.Rows = p.Rows[:q.Limit]
		last := p.Rows[q.Limit-1]
		p.Next = &storage.Cursor{Start: last.FirstAt, UUID: last.UUID}
	}
	return p, nil
}

func (r *reference) ReadAggregates(ctx context.Context, q storage.AggregateRange) (*storage.AggregatePage, error) {
	if err := errors.Join(q.Validate(), r.wait(ctx)); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	kind := map[string]storage.DayType{"outcome": storage.TypeMinute, "method": storage.TypeNonInvite}
	sums := map[storage.AggregateValue]uint64{}
	for _, a := range r.rows {
		if kind[a.Kind] == q.Type && r.stored(q.Type, storage.DateOf(a.Minute)) && !a.Minute.Before(q.From) && a.Minute.Before(q.To) {
			sums[storage.AggregateValue{Minute: a.Minute, Node: a.Node, SourceAddr: a.SourceAddr, Name: a.Name}] += a.Count
		}
	}
	order := func(a, b storage.AggregateValue) int {
		return cmp.Or(a.Minute.Compare(b.Minute), cmp.Compare(a.Node, b.Node), cmp.Compare(a.SourceAddr, b.SourceAddr), cmp.Compare(a.Name, b.Name))
	}
	p := &storage.AggregatePage{}
	for k, n := range sums {
		if k.Count = n; q.After == nil || order(k, *q.After) > 0 {
			p.Values = append(p.Values, k)
		}
	}
	slices.SortFunc(p.Values, order)
	if len(p.Values) > q.Limit {
		p.Values = p.Values[:q.Limit]
		p.Next = &p.Values[q.Limit-1]
	}
	return p, nil
}

// dropped runs the function of AfterDays once.
func (r *reference) dropped() error {
	if fn := r.chosen; fn != nil {
		r.chosen = nil
		fn()
		return storage.ErrDayDropped
	}
	return nil
}

func (r *reference) SumAggregates(ctx context.Context, q storage.SumStep) ([]storage.Sum, error) {
	if err := cmp.Or(q.Validate(), r.wait(ctx), r.dropped()); err != nil {
		return nil, err
	}
	return ExpectedSums(slices.Collect(maps.Values(r.rows)), q), nil
}

func (r *reference) LargestGroups(_ context.Context, q storage.SumStep, limit int) ([][]string, error) {
	return ExpectedGroups(slices.Collect(maps.Values(r.rows)), q, limit), nil
}

func (r *reference) Transactions(_ context.Context, q storage.SearchStep) (*storage.TransactionResult, error) {
	if err := cmp.Or(q.ValidateTransactions(), r.dropped()); err != nil {
		return nil, err
	}
	var recs []*writeq.NonInviteTx
	for _, rec := range r.recs {
		if t, ok := rec.(*writeq.NonInviteTx); ok {
			recs = append(recs, t)
		}
	}
	found, more := ExpectedTransactions(recs, q)
	out := &storage.TransactionResult{More: more}
	for _, t := range found {
		c := *t
		c.Detail, c.DetailDictID = nil, 0
		out.Rows = append(out.Rows, c)
	}
	return out, nil
}

func (r *reference) ReadTransaction(_ context.Context, id writeq.UUID, s access.Scope) (*storage.StoredTransaction, error) {
	out := &storage.StoredTransaction{State: storage.StateNotFound}
	t, _ := r.recs["tx:"+id.String()].(*writeq.NonInviteTx)
	if t == nil || !s.AllowsNode(t.Node) {
		return out, nil
	}
	c, block := *t, t.Detail
	if c.Detail, c.DetailDictID = nil, 0; len(block) > calldetail.MaxBlock {
		block = nil
	}
	return out, out.Decode(&c, t.DetailDictID, block)
}

func (r *reference) Days(context.Context) ([]storage.Day, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []storage.Day
	for _, days := range r.days {
		for _, d := range days {
			out = append(out, *d)
		}
	}
	return out, nil
}

func (r *reference) Version(context.Context) (int, int, error) { return 1, 1, nil }
func (r *reference) Migrate(context.Context) (int, error)      { return 0, nil }
func (r *reference) Freeze(_ context.Context, typ storage.DayType, day storage.Date) (storage.DaySize, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if d := r.days[typ][day]; d != nil {
		d.State = storage.DayFrozen
	}
	return storage.DaySize{Rows: new(int64(0))}, nil // only days without rows are frozen here
}

func (r *reference) MarkArchived(context.Context, storage.DayType, storage.Date, [32]byte, []byte) error {
	return nil
}

func (r *reference) ReadDay(context.Context, *storage.DayTable, storage.Date, bool, func([]any) error) error {
	return nil
}
func (r *reference) Measure(context.Context) (map[storage.DayType]int64, error) { return nil, nil }

func (r *reference) Prepare(_ context.Context, days ...storage.Date) error {
	for _, t := range storage.DayTypes {
		if r.days[t] == nil {
			r.days[t] = map[storage.Date]*storage.Day{}
		}
		for _, d := range days {
			if r.days[t][d] == nil {
				r.days[t][d] = &storage.Day{Type: t, Day: d, State: storage.DayPrepared, Origin: storage.OriginLive}
			}
		}
	}
	return nil
}

func (r *reference) Drop(_ context.Context, t storage.DayType, d storage.Date, reason storage.DropReason) (storage.DaySize, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	day := r.days[t][d]
	day.State, day.DropReason, day.DroppedAt = storage.DayDropped, reason, &now
	return storage.DaySize{}, nil
}

func (r *reference) Lock(context.Context) (func(), bool, error)   { return func() {}, true, nil }
func (r *reference) RecordJob(context.Context, storage.Job) error { return nil }
func (r *reference) TrimHistory(context.Context, time.Time) error { return nil }
