// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Page sizes (data-model.md Query.limit).
const (
	DefaultLimit = 50
	MaxLimit     = 500
)

// Steps of time (R-05).
const (
	minStep    = time.Minute
	maxStep    = 24 * time.Hour
	firstStep  = time.Hour              // without an indexed condition
	stepTarget = 250 * time.Millisecond // what a step should take
	stepShare  = 5                      // a step may take this part of the time of the search
	stepCut    = 8                      // a step over its limit is made this many times shorter
	maxDrops   = 3                      // days dropped before anything was covered
)

// Reasons of a partial page.
const (
	ReasonTimeout    = "timeout"
	ReasonDayDropped = "day_dropped"
)

// Results of collector_search_total.
const (
	resultOK           = "ok"
	resultPartial      = "partial"
	resultRefused      = "refused"
	resultError        = "error"
	resultDisconnected = "disconnected"
)

// Storage is what a search reads.
type Storage interface {
	storage.Searcher
	storage.Summer
	storage.TransactionReader
	storage.AcknowledgementReader
	Days(ctx context.Context) ([]storage.Day, error)
}

// Request is a search as it was asked for. Its identity was already allowed
// to search.
type Request struct {
	Identity *access.Identity
	Endpoint string // cursors are valid for one
	Query    string
	Range    query.RangeText
	Limit    int // DefaultLimit when 0
	Cursor   string

	findings *FindingFilter
}

// Page is one page of a search (data-model.md Search page).
type Page struct {
	// Calls or Transactions, newest first by start and UUID.
	Calls        []storage.CallRow
	Transactions []storage.TransactionRow
	Range        query.Range
	DefaultRange bool   // the request had none
	Partial      bool   // it ended before the page was full and the range searched
	Reason       string // of a partial page
	// CompleteFrom: every match from here to the end of the range was
	// returned, on this page or on earlier ones.
	CompleteFrom time.Time
	OldestStored *time.Time // when the range starts before the oldest stored day
	NotMeasured  []string   // fields of the query without values in this installation
	Next         string     // cursor; empty when nothing is left
	Took         time.Duration

	// Acknowledged has those of the calls, for the list of findings.
	Acknowledged map[writeq.UUID][]storage.Acknowledgement

	details map[storage.Date]detail
}

// detail is what is stored of the details of a day.
type detail struct{ stored, rehydrated bool }

// Detail tells whether the details of the calls of a day are stored, and
// whether the day was brought back from the archive.
func (p *Page) Detail(d storage.Date) (stored, rehydrated bool) {
	return p.details[d].stored, p.details[d].rehydrated
}

// Searcher runs searches over the stored calls.
type Searcher struct {
	o   Options
	lim *limiter
}

// Options configure a Searcher.
type Options struct {
	Storage Storage
	Key     Key
	Config  func() config.Search
	Clock   clock.Clock
	Metrics *metrics.Registry
	Forms   query.Forms // of the numbers; nil without other ones
	// Legs resolves `group:`; without it that condition finds nothing.
	Legs func(ctx context.Context, call string, s access.Scope) ([]string, error)
}

// New returns a searcher.
func New(o Options) *Searcher {
	return &Searcher{o: o, lim: newLimiter(o.Clock, o.Metrics, func() (int, int) {
		c := o.Config()
		return c.MaxConcurrent, c.MaxPerIdentity
	})}
}

// Calls returns one page of calls. It ends within search.timeout; when the
// time does not suffice, the page is partial and says from where it is
// complete. A mistake of the request is a *query.Error or an
// *errcode.Error.
func (s *Searcher) Calls(ctx context.Context, r Request) (*Page, error) {
	return s.search(ctx, r, query.Calls)
}

// Transactions is Calls over the traffic outside calls.
func (s *Searcher) Transactions(ctx context.Context, r Request) (*Page, error) {
	return s.search(ctx, r, query.Transactions)
}

func (s *Searcher) search(ctx context.Context, r Request, place query.Place) (*Page, error) {
	start := s.o.Clock.Now()
	kind := "scan"
	page, err := func() (*Page, error) {
		w, err := s.prepare(&r, place, start)
		if err != nil {
			return nil, err
		}
		if w.query.Indexed() {
			kind = "indexed"
		}
		timeout := s.o.Config().Timeout.D()
		release, err := s.lim.acquire(ctx, identityOf(r.Identity), min(MaxWait, timeout))
		if err != nil {
			return nil, err
		}
		defer release()
		return w.run(ctx, start.Add(timeout))
	}()
	took := s.o.Clock.Now().Sub(start)
	result, err := s.count(ctx, err, err == nil && page.Partial)
	if result != resultRefused {
		s.o.Metrics.Histogram("collector_search_seconds", kind).Observe(took.Seconds())
	}
	if err != nil {
		return nil, err
	}
	page.Took = took
	return page, nil
}

// Limited runs a read that is not a search as one: it waits for its turn, and
// ends within search.timeout. partial tells that the answer has only a part.
func (s *Searcher) Limited(ctx context.Context, who *access.Identity, fn func(ctx context.Context) (partial bool, err error)) error {
	partial, err := func() (bool, error) {
		timeout := s.o.Config().Timeout.D()
		release, err := s.lim.acquire(ctx, identityOf(who), min(MaxWait, timeout))
		if err != nil {
			return false, err
		}
		defer release()
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		partial, err := fn(ctx)
		if err != nil && ended(ctx, err) {
			err = errcode.Wrap(errcode.SearchNoProgress, err)
		}
		return partial, err
	}()
	_, err = s.count(ctx, err, err == nil && partial)
	return err
}

// count counts a search that ended, and returns its result. The error of a
// requester that left is that of its context.
func (s *Searcher) count(ctx context.Context, err error, partial bool) (string, error) {
	result := resultOK
	switch {
	case partial:
		result = resultPartial
	case err == nil:
	case ctx.Err() != nil:
		result, err = resultDisconnected, ctx.Err()
	case refused(err):
		result = resultRefused
	default:
		result = resultError
	}
	s.o.Metrics.Counter("collector_search_total", result).Inc()
	return result, err
}

// refused tells whether an error is an answer to the request, and not a
// failure of the storage.
func refused(err error) bool {
	if _, ok := errors.AsType[*query.Error](err); ok {
		return true
	}
	for _, c := range [...]errcode.Code{errcode.SearchCursorInvalid, errcode.SearchBusy, errcode.APIRequestInvalid, errcode.SearchNoProgress} {
		if errcode.Is(err, c) {
			return true
		}
	}
	return false
}

func identityOf(i *access.Identity) string { return string(i.Kind) + ":" + i.ID }

// walk is one page of a search in progress.
type walk struct {
	s       *Searcher
	req     *request
	query   *query.Query
	scope   access.Scope
	limit   int
	pos     position
	indexed bool
	noRange bool

	calls []storage.CallRow
	txs   []storage.TransactionRow
	// Of the list of findings: the last call that was looked at.
	findings *FindingFilter
	acks     map[writeq.UUID][]storage.Acknowledgement
	seen     *storage.Cursor
	covered  bool // a step of this page ended
	cut      bool // a step of this page reached its limit
	floor    time.Time
	oldest   *time.Time
	details  map[storage.Date]detail
	// byDay: spans are the stored days and not where stored calls start. It
	// is so for a scope of some nodes: when the calls of other nodes start must not show in where
	// a page ends, nor in whether another one follows. The times of
	// transactions are not kept by day.
	byDay bool
	spans []query.Range
}

func (s *Searcher) prepare(r *Request, place query.Place, now time.Time) (*walk, error) {
	q, err := query.Parse(r.Query, place)
	if err != nil {
		return nil, err
	}
	if r.Limit == 0 {
		r.Limit = DefaultLimit
	}
	if r.Limit < 1 || r.Limit > MaxLimit {
		return nil, errcode.New(errcode.APIRequestInvalid, fmt.Sprintf("limit is not 1–%d", MaxLimit))
	}
	written := q.String()
	if place == query.Calls {
		q = q.WithForms(s.o.Forms)
	}
	if r.findings != nil {
		f, err := r.findings.query()
		if err != nil {
			return nil, err
		}
		q, written = q.And(f), written+r.findings.text()
	}
	w := &walk{
		s: s, byDay: !r.Identity.Scope.All() || place == query.Transactions, query: q, scope: r.Identity.Scope, limit: r.Limit, indexed: q.Indexed(), noRange: r.Range == query.RangeText{Zone: r.Range.Zone},
		req:      &request{endpoint: r.Endpoint, identity: identityOf(r.Identity), query: written, rng: r.Range},
		findings: r.findings, acks: map[writeq.UUID][]storage.Acknowledgement{},
	}
	if r.Cursor != "" {
		p, err := s.o.Key.open(r.Cursor, w.req)
		if err != nil {
			return nil, err
		}
		w.pos = *p
		return w, nil
	}
	c := s.o.Config()
	rng, err := r.Range.Parse(now, c.DefaultRange.D())
	if err != nil {
		return nil, err
	}
	if err := rng.Check(q, c.MaxRange.D()); err != nil {
		return nil, err
	}
	w.pos = position{Range: rng, Upper: rng.To, Step: firstStep}
	if w.indexed {
		w.pos.Step = maxStep
	}
	return w, nil
}

// resolve finds the calls of each `group:`.
func (w *walk) resolve(ctx context.Context) error {
	if w.s.o.Legs == nil {
		return nil
	}
	q, err := w.query.WithLegs(func(call string) ([]string, error) { return w.s.o.Legs(ctx, call, w.scope) })
	if err == nil {
		w.query = q
	}
	return err
}

// look reads which days are stored: little is searched where no call
// starts.
func (w *walk) look(ctx context.Context) error {
	days, err := w.s.o.Storage.Days(ctx)
	if err != nil {
		return err
	}
	w.spans, w.oldest, w.floor = nil, nil, w.pos.Range.To
	stored := storage.TypeCall
	if w.query.Place == query.Transactions {
		stored = storage.TypeNonInviteTx
	}
	w.details = map[storage.Date]detail{}
	for _, d := range days {
		if d.State != storage.DayDropped && (d.Type == storage.TypeCall || d.Type == storage.TypeDetail) {
			x := w.details[d.Day]
			w.details[d.Day] = detail{x.stored || d.Type == storage.TypeDetail, x.rehydrated || d.Origin == storage.OriginRehydrated}
		}
		if d.Type != stored || d.State == storage.DayDropped {
			continue
		}
		// Also of a day without calls, which another scope could have.
		if at := d.Day.Time(); w.oldest == nil || at.Before(*w.oldest) {
			w.oldest = &at
		}
		if w.byDay {
			w.spans = append(w.spans, query.Range{From: d.Day.Time(), To: d.Day.Add(1).Time()})
			continue
		}
		if d.MinStart == nil || d.MaxStart == nil {
			continue
		}
		s := query.Range{From: *d.MinStart, To: d.MaxStart.Add(time.Microsecond)}
		w.spans = append(w.spans, s)
		if s.From.Before(w.floor) {
			w.floor = s.From
		}
	}
	if w.oldest != nil && !w.pos.Range.From.Before(*w.oldest) {
		w.oldest = nil
	}
	if w.floor.Before(w.pos.Range.From) || w.byDay {
		w.floor = w.pos.Range.From
	}
	return nil
}

// skip moves the position over the time in which no stored call starts.
func (w *walk) skip() {
	if w.byDay {
		return
	}
	to := w.floor
	for _, s := range w.spans {
		if s.From.Before(w.pos.Upper) && s.To.After(to) {
			to = s.To
		}
	}
	if to.Before(w.pos.Upper) {
		w.move(to)
	}
}

// begin returns where the next step begins, and whether it covers time of
// which no day is stored. Only calls with a wrong clock start there, so one
// step covers all of it unless a step was cut.
func (w *walk) begin() (from time.Time, gap bool) {
	from = w.pos.Upper.Add(-w.pos.Step)
	low := w.floor
	if w.byDay {
		gap = true
		for _, s := range w.spans {
			switch {
			case s.From.Before(w.pos.Upper) && !s.To.Before(w.pos.Upper):
				gap = false
			case s.To.Before(w.pos.Upper) && s.To.After(low):
				low = s.To // of the day before, which only ends a gap
			}
		}
		if !gap {
			low = w.floor
		} else if !w.cut {
			from = low
		}
	}
	if from.Before(low) {
		from = low
	}
	return from, gap
}

// move sets the position to t: every match from there on was returned.
func (w *walk) move(t time.Time) { w.pos.Upper, w.pos.After = t.UTC(), nil }

// run searches step by step until the page is full, the range ends or the
// time is over.
func (w *walk) run(ctx context.Context, deadline time.Time) (*Page, error) {
	clk := w.s.o.Clock
	left := deadline.Sub(clk.Now())
	share := left / stepShare
	steps, drops := 0, 0
	defer func() { w.s.o.Metrics.Histogram("collector_search_steps").Observe(float64(steps)) }()
	// The storage applies the limit of a step; this one covers the rest.
	ctx, cancel := context.WithTimeout(ctx, max(left, 0))
	defer cancel()
	err := w.resolve(ctx)
	if err == nil {
		err = w.look(ctx)
	}
	if err != nil {
		return w.stopped(ctx, err, ReasonTimeout)
	}
	for {
		if w.skip(); !w.pos.Upper.After(w.floor) {
			w.move(w.pos.Range.From)
			return w.page("", false), nil
		}
		if left = deadline.Sub(clk.Now()); left <= 0 {
			return w.stopped(ctx, storage.ErrTimeout, ReasonTimeout)
		}
		from, gap := w.begin()
		length := w.pos.Upper.Sub(from)
		limit := left // the shortest step may use all of it
		if length > minStep {
			limit = min(limit, share)
		}
		steps++
		began := clk.Now()
		more, err := w.step(ctx, storage.SearchStep{
			Query: w.query, Scope: w.scope, From: from, To: w.pos.Upper, Before: w.pos.After, Limit: w.limit - w.found(), Timeout: limit,
		})
		switch {
		case errors.Is(err, storage.ErrTimeout) && w.covered && limit < share:
			// The time of the search ended, which says nothing about the step.
			return w.stopped(ctx, err, ReasonTimeout)
		case errors.Is(err, storage.ErrTimeout) && length > minStep:
			w.s.o.Metrics.Counter("collector_search_steps_cut_total").Inc()
			w.pos.Step = max(length/stepCut, minStep)
			w.cut, w.indexed = true, false // from now on the time decides
			continue
		case errors.Is(err, storage.ErrDayDropped):
			if drops++; !w.covered && drops < maxDrops {
				if err := w.look(ctx); err != nil {
					return w.stopped(ctx, err, ReasonTimeout)
				}
				continue
			}
			return w.stopped(ctx, err, ReasonDayDropped)
		case err != nil:
			return w.stopped(ctx, err, ReasonTimeout)
		}
		w.covered = true
		if !gap {
			w.adapt(length, clk.Now().Sub(began))
		}
		if more {
			last := w.last()
			w.move(last.Start.Add(time.Microsecond))
			w.pos.After = last
			if w.findings != nil && w.found() < w.limit {
				continue // it was full of calls of another state
			}
			return w.page("", true), nil
		}
		w.move(from)
		if w.found() == w.limit && from.After(w.floor) {
			return w.page("", true), nil
		}
	}
}

// step runs a step and keeps what it found. more tells that the page is
// full inside it.
func (w *walk) step(ctx context.Context, q storage.SearchStep) (more bool, err error) {
	if w.query.Place == query.Transactions {
		r, err := w.s.o.Storage.Transactions(ctx, q)
		if err != nil {
			return false, err
		}
		w.txs = append(w.txs, r.Rows...)
		return r.More, nil
	}
	if w.findings != nil {
		q.Limit = max(q.Limit, findingsLook)
	}
	began := w.s.o.Clock.Now()
	r, err := w.s.o.Storage.Search(ctx, q)
	if err != nil {
		return false, err
	}
	if w.findings != nil && len(r.Rows) > 0 {
		full, err := w.keep(ctx, r, max(q.Timeout-w.s.o.Clock.Now().Sub(began), time.Millisecond))
		return full || r.More, err
	}
	w.calls = append(w.calls, r.Rows...)
	return r.More, nil
}

func (w *walk) found() int { return len(w.calls) + len(w.txs) }

func (w *walk) last() *storage.Cursor {
	if w.findings != nil {
		return w.seen
	}
	if n := len(w.txs); n > 0 {
		return &storage.Cursor{Start: w.txs[n-1].StartAt, UUID: w.txs[n-1].UUID}
	}
	last := &w.calls[len(w.calls)-1]
	return &storage.Cursor{Start: last.FirstAt, UUID: last.UUID}
}

// adapt chooses the next step so that it takes about stepTarget. A search
// with an index keeps its steps of a day until one reached its limit.
func (w *walk) adapt(length, took time.Duration) {
	if w.indexed {
		return
	}
	// A step that was too short for the clock is like any other fast one:
	// the same search covers the same time again.
	next := length * stepCut
	if took > stepTarget/stepCut {
		next = time.Duration(float64(length) * max(float64(stepTarget)/float64(took), 1.0/stepCut))
	}
	w.pos.Step = min(max(next, minStep), maxStep).Truncate(time.Microsecond)
}

// stopped ends the page at its position. It is an answer when it covers
// more than the page before; the same cursor again would never end.
func (w *walk) stopped(ctx context.Context, err error, reason string) (*Page, error) {
	if !ended(ctx, err) {
		return nil, err
	}
	if !w.covered {
		return nil, errcode.Wrap(errcode.SearchNoProgress, err)
	}
	return w.page(reason, true), nil
}

// ended tells whether an error ends a read early and leaves what was read
// valid.
func ended(ctx context.Context, err error) bool {
	return (errors.Is(err, storage.ErrTimeout) || errors.Is(err, storage.ErrDayDropped)) && !errors.Is(ctx.Err(), context.Canceled)
}

func (w *walk) page(reason string, more bool) *Page {
	p := &Page{
		Calls: slices.Clip(w.calls), Transactions: slices.Clip(w.txs), details: w.details, Range: w.pos.Range, DefaultRange: w.noRange, Partial: reason != "", Reason: reason,
		CompleteFrom: w.pos.Upper, OldestStored: w.oldest, NotMeasured: w.query.NotMeasured(), Acknowledged: w.acks,
	}
	if more {
		p.Next = w.s.o.Key.sign(&w.pos, w.req)
	}
	return p
}
