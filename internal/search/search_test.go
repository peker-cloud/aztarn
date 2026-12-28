// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

var t0 = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// script is a storage whose steps take the time that cost says, on the fake
// clock.
type script struct {
	clk   *clock.Fake
	rows  []storage.CallRow
	days  []storage.Day // of the rows when nil
	cost  func(q *storage.SearchStep) time.Duration
	fail  func(n int) error // result of the nth step
	steps []storage.SearchStep
	reads int // of the days

	storage.Summer
	storage.TransactionReader
	storage.AcknowledgementReader
}

func (s *script) Days(context.Context) ([]storage.Day, error) {
	s.reads++
	if s.days != nil {
		return s.days, nil
	}
	byDay := map[storage.Date]*storage.Day{}
	for _, r := range s.rows {
		d := byDay[r.Day]
		if d == nil {
			d = &storage.Day{Type: storage.TypeCall, Day: r.Day, State: storage.DayPrepared, MinStart: new(r.FirstAt), MaxStart: new(r.FirstAt)}
			byDay[r.Day] = d
		}
		if r.FirstAt.Before(*d.MinStart) {
			*d.MinStart = r.FirstAt
		}
		if r.FirstAt.After(*d.MaxStart) {
			*d.MaxStart = r.FirstAt
		}
	}
	var out []storage.Day
	for _, d := range byDay {
		out = append(out, *d)
	}
	return out, nil
}

func newestFirst(a, b storage.CallRow) int {
	return cmp.Or(b.FirstAt.Compare(a.FirstAt), bytes.Compare(b.UUID[:], a.UUID[:]))
}

func (s *script) Search(ctx context.Context, q storage.SearchStep) (*storage.SearchResult, error) {
	if err := cmp.Or(ctx.Err(), q.Validate()); err != nil {
		return nil, err
	}
	s.steps = append(s.steps, q)
	if s.cost != nil {
		if d := s.cost(&q); d > q.Timeout {
			s.clk.Advance(q.Timeout)
			return nil, storage.ErrTimeout
		} else {
			s.clk.Advance(d)
		}
	}
	if s.fail != nil {
		if err := s.fail(len(s.steps)); err != nil {
			return nil, err
		}
	}
	out := &storage.SearchResult{}
	if !slices.IsSortedFunc(s.rows, newestFirst) {
		slices.SortFunc(s.rows, newestFirst)
	}
	first := sort.Search(len(s.rows), func(i int) bool { return s.rows[i].FirstAt.Before(q.To) })
	for _, r := range s.rows[first:] {
		if r.FirstAt.Before(q.From) {
			break
		}
		if !q.Scope.Allows(r.Nodes) || !q.Query.Match(storage.QueryValues(&r)) ||
			q.Before != nil && newestFirst(r, storage.CallRow{FirstAt: q.Before.Start, UUID: q.Before.UUID}) <= 0 {
			continue
		}
		if len(out.Rows) == q.Limit {
			out.More = true
			break
		}
		out.Rows = append(out.Rows, r)
	}
	return out, nil
}

// calls returns n calls, one every gap before last, two of them at each
// time, with code 486 in every tenth.
func calls(n int, last time.Time, gap time.Duration) []storage.CallRow {
	out := make([]storage.CallRow, n)
	for i := range out {
		at := last.Add(-time.Duration(i/2) * gap)
		code := 200
		if i%10 == 0 {
			code = 486
		}
		out[i] = storage.CallRow{UUID: [16]byte{byte(i >> 8), byte(i), 7}, Day: storage.DateOf(at), FirstAt: at, Nodes: []string{"edge-a"}, FinalStatus: &code}
	}
	return out
}

type bench struct {
	*script
	s   *Searcher
	cfg config.Search
	reg *metrics.Registry
}

func newBench(rows []storage.CallRow) *bench {
	b := &bench{script: &script{clk: clock.NewFake(t0), rows: rows}, cfg: config.Defaults().Search, reg: metrics.New()}
	b.s = New(Options{Storage: b.script, Key: Key{1}, Config: func() config.Search { return b.cfg }, Clock: b.clk, Metrics: b.reg})
	return b
}

func who(id string) *access.Identity {
	return &access.Identity{Kind: access.KindToken, ID: id, Scope: access.Everything()}
}

func ask(q, last string, limit int) Request {
	return Request{Identity: who("1"), Endpoint: "calls", Query: q, Range: query.RangeText{Last: last}, Limit: limit}
}

func (b *bench) page(t *testing.T, r Request) *Page {
	t.Helper()
	p, err := b.s.Calls(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// all follows the cursors and checks that every page goes on where the one
// before ended, and that CompleteFrom is exact.
func (b *bench) all(t *testing.T, r Request, each func(p *Page)) (pages int) {
	t.Helper()
	q, err := query.Parse(r.Query, query.Calls)
	if err != nil {
		t.Fatal(err)
	}
	var got []storage.CallRow
	complete := time.Time{}
	for {
		began := b.clk.Now()
		p := b.page(t, r)
		if d := b.clk.Now().Sub(began); d > b.cfg.Timeout.D() || d != p.Took {
			t.Fatalf("a page took %s and says %s", d, p.Took)
		}
		pages++
		got = append(got, p.Calls...)
		if !complete.IsZero() && p.CompleteFrom.After(complete) || p.Partial && p.CompleteFrom.Equal(complete) {
			t.Fatalf("page %d is complete from %s, the one before from %s", pages, p.CompleteFrom, complete)
		}
		complete = p.CompleteFrom
		var want []storage.CallRow
		for _, c := range b.rows {
			if !c.FirstAt.Before(p.CompleteFrom) && c.FirstAt.Before(p.Range.To) && q.Match(storage.QueryValues(&c)) {
				want = append(want, c)
			}
		}
		if !slices.IsSortedFunc(want, newestFirst) {
			slices.SortFunc(want, newestFirst)
		}
		same := func(a, b storage.CallRow) bool { return a.UUID == b.UUID }
		if len(got) < len(want) || !slices.EqualFunc(got[:len(want)], want, same) {
			t.Fatalf("page %d: %d calls returned, %d in the range that it says is complete", pages, len(got), len(want))
		}
		if len(got) > len(want) && (p.Next == "" || !got[len(got)-1].FirstAt.Add(time.Microsecond).Equal(p.CompleteFrom) && !got[len(got)-1].FirstAt.Before(p.CompleteFrom)) {
			t.Fatalf("page %d returned calls beyond its range", pages)
		}
		if each != nil {
			each(p)
		}
		if r.Cursor = p.Next; r.Cursor == "" {
			if !p.CompleteFrom.Equal(p.Range.From) || p.Partial || len(got) != len(want) {
				t.Fatalf("the last page is complete from %s of %s", p.CompleteFrom, p.Range.From)
			}
			return pages
		}
		if pages > 5000 {
			t.Fatal("the pages do not end")
		}
	}
}

// Requirements: 004/FR-003, 004/FR-014
func TestPagesFollowEachOther(t *testing.T) {
	for _, limit := range []int{1, 3, 50, 500} {
		b := newBench(calls(301, t0.Add(-time.Minute), 10*time.Minute))
		b.all(t, ask("", "7d", limit), nil)
		b.all(t, ask("code:486", "7d", limit), nil)
	}
	// Calls that are stored while paging do not move the pages.
	b := newBench(calls(100, t0.Add(-time.Minute), time.Minute))
	from := t0.Add(-24 * time.Hour)
	b.all(t, ask("", "1d", 10), func(p *Page) {
		if !p.Range.From.Equal(from) || !p.Range.To.Equal(t0) {
			t.Fatalf("the range moved to %+v", p.Range)
		}
		b.clk.Advance(time.Hour)
		b.rows = append(b.rows, calls(1, b.clk.Now(), 0)...)
	})
}

// Requirements: 004/FR-003, 004/FR-005
func TestDefaultsAndLimits(t *testing.T) {
	b := newBench(calls(200, t0.Add(-time.Second), time.Second))
	p := b.page(t, ask("", "", 0))
	if len(p.Calls) != DefaultLimit || !p.DefaultRange || p.Range.To.Sub(p.Range.From) != time.Hour || p.Next == "" || p.Partial {
		t.Errorf("%d calls, default range %t, %+v", len(p.Calls), p.DefaultRange, p.Range)
	}
	if p = b.page(t, ask("tenant:a", "1h", 1)); p.DefaultRange || !slices.Equal(p.NotMeasured, []string{"tenant"}) {
		t.Errorf("default range %t, not measured %v", p.DefaultRange, p.NotMeasured)
	}
	for name, c := range map[string]struct {
		r    Request
		code errcode.Code
	}{
		"limit over the maximum": {ask("", "1h", 501), errcode.APIRequestInvalid},
		"negative limit":         {ask("", "1h", -1), errcode.APIRequestInvalid},
		"query":                  {ask("code:", "1h", 1), errcode.QueryInvalid},
		"range":                  {ask("", "x", 1), errcode.SearchRangeInvalid},
		"range over the maximum": {ask("code:486", "8d", 1), errcode.SearchRangeTooLong},
		"cursor":                 {Request{Identity: who("1"), Cursor: "x"}, errcode.SearchCursorInvalid},
	} {
		_, err := b.s.Calls(t.Context(), c.r)
		q, isQuery := errors.AsType[*query.Error](err)
		if !errcode.Is(err, c.code) && !(isQuery && q.Code == c.code) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := b.reg.Counter("collector_search_total", "refused").Value(); n != 6 {
		t.Errorf("%d refused", n)
	}
	b.page(t, ask("from:5550001", "400d", 1)) // an exact number covers every stored day
	r := ask("", "", 0)
	r.Cursor = b.page(t, r).Next
	r.Identity = who("2")
	if _, err := b.s.Calls(t.Context(), r); !errcode.Is(err, errcode.SearchCursorInvalid) {
		t.Errorf("cursor of another token: %v", err)
	}
}

// Requirements: 004/FR-003, 004/FR-005
func TestStepSizes(t *testing.T) {
	rows := calls(2*7*24, t0.Add(-time.Second), time.Hour)
	b := newBench(rows)
	b.all(t, ask("code:404", "7d", 500), nil)
	for i, s := range b.steps {
		if d := s.To.Sub(s.From); d != 24*time.Hour && i < len(b.steps)-1 {
			t.Errorf("step %d of an indexed search has %s", i, d)
		}
	}
	if len(b.steps) > 8 {
		t.Errorf("%d steps for 7 days", len(b.steps))
	}
	// Without an index a step takes about 250 ms: here, 90 minutes.
	b = newBench(rows)
	b.cost = func(q *storage.SearchStep) time.Duration { return q.To.Sub(q.From) / (90 * 60 * 4) }
	b.all(t, ask("ua:none", "7d", 500), nil)
	for i, s := range b.steps[:len(b.steps)-1] {
		if d := s.To.Sub(s.From); i == 0 && d != time.Hour || i > 1 && (d < 85*time.Minute || d > 95*time.Minute) {
			t.Errorf("step %d has %s", i, d)
		}
	}
	// Nothing is read before the oldest stored call nor in a gap.
	b = newBench(append(calls(4, t0.Add(-time.Hour), time.Minute), calls(4, t0.Add(-5*24*time.Hour), time.Minute)...))
	p := b.page(t, ask("ua:x", "7d", 50))
	if len(b.steps) != 2 {
		t.Errorf("%d steps for two groups of calls", len(b.steps))
	}
	if want := storage.DateOf(t0.Add(-5 * 24 * time.Hour)).Time(); p.OldestStored == nil || !p.OldestStored.Equal(want) || p.Partial || p.Next != "" {
		t.Errorf("oldest stored %v, want %s", p.OldestStored, want)
	}
	if p = b.page(t, ask("ua:x", "2d", 50)); p.OldestStored != nil {
		t.Errorf("oldest stored %v for a range after it", p.OldestStored)
	}
	b = newBench(nil)
	if p = b.page(t, ask("", "7d", 50)); p.Partial || p.Next != "" || !p.CompleteFrom.Equal(p.Range.From) || len(b.steps) != 0 {
		t.Errorf("nothing stored: %+v", p)
	}
}

// The time ends on the first, a middle or the last step; the pages are
// partial, exact, possibly empty, and go on.
//
// Requirements: 004/FR-003, 004/FR-019
func TestTimeout(t *testing.T) {
	rows := calls(2*7*24*6, t0.Add(-time.Second), 10*time.Minute)
	perDay := func(d time.Duration) func(q *storage.SearchStep) time.Duration {
		return func(q *storage.SearchStep) time.Duration {
			return time.Duration(float64(d) * float64(q.To.Sub(q.From)) / float64(24*time.Hour))
		}
	}
	for name, c := range map[string]struct {
		perDay time.Duration
		query  string
		empty  bool // partial pages without calls
	}{
		"slow, never matches":    {11 * time.Second, "ua:zzz", true},
		"slow, some match":       {11 * time.Second, "ua:none code:486", false},
		"indexed, slow":          {11 * time.Second, "code:200 ua:zzz", true},
		"indexed, under load":    {300 * time.Second, "code:200 ua:zzz", true},
		"indexed, minutes only":  {80 * time.Minute, "code:200 ua:zzz", true},
		"indexed, just a minute": {40 * time.Minute, "code:200 ua:zzz", true},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(rows)
			b.cost = perDay(c.perDay)
			partial, empty := 0, 0
			b.all(t, ask(c.query, "6h", 500), nil)
			if c.perDay < time.Minute {
				b.all(t, ask(c.query, "7d", 500), func(p *Page) {
					if p.Partial {
						partial++
						if p.Reason != ReasonTimeout || p.Next == "" {
							t.Errorf("%+v", p)
						}
						if len(p.Calls) == 0 {
							empty++
						}
					}
				})
				if partial == 0 || (empty > 0) != c.empty {
					t.Errorf("%d partial pages, %d empty", partial, empty)
				}
				if n := b.reg.Counter("collector_search_total", "partial").Value(); n < uint64(partial) {
					t.Errorf("%d counted", n)
				}
			}
		})
	}
	// Not even a minute fits: the same cursor is never given again.
	b := newBench(rows)
	b.cost = perDay(1441 * 11 * time.Second)
	began := b.clk.Now()
	if _, err := b.s.Calls(t.Context(), ask("code:200 ua:zzz", "6h", 50)); !errcode.Is(err, errcode.SearchNoProgress) {
		t.Errorf("%v", err)
	}
	if d := b.clk.Now().Sub(began); d > b.cfg.Timeout.D() {
		t.Errorf("ended after %s", d)
	}
	if last := b.steps[len(b.steps)-1]; last.To.Sub(last.From) != time.Minute {
		t.Errorf("the last try had %s", last.To.Sub(last.From))
	}
}

// Requirements: 004/FR-003
func TestDayDropped(t *testing.T) {
	rows := calls(2*7*24, t0.Add(-time.Second), time.Hour)
	b := newBench(rows)
	b.fail = func(n int) error {
		if n == 1 {
			return storage.ErrDayDropped
		}
		return nil
	}
	p := b.page(t, ask("code:404", "7d", 50))
	if p.Partial || b.reads != 2 {
		t.Errorf("dropped before anything was covered: %+v, days read %d times", p, b.reads)
	}
	b = newBench(rows)
	b.fail = func(n int) error {
		if n == 3 {
			return storage.ErrDayDropped
		}
		return nil
	}
	p = b.page(t, ask("code:404", "7d", 50))
	if !p.Partial || p.Reason != ReasonDayDropped || !p.CompleteFrom.Equal(t0.Add(-48*time.Hour-time.Second+time.Microsecond)) || p.Next == "" {
		t.Errorf("dropped later: %+v", p)
	}
	b = newBench(rows)
	b.fail = func(int) error { return storage.ErrDayDropped }
	if _, err := b.s.Calls(t.Context(), ask("", "7d", 50)); !errcode.Is(err, errcode.SearchNoProgress) || len(b.steps) != maxDrops {
		t.Errorf("dropped always: %v after %d steps", err, len(b.steps))
	}
}

// Requirements: 004/FR-019
func TestEndsAndFrees(t *testing.T) {
	b := newBench(calls(500, t0.Add(-time.Second), time.Minute))
	ctx, cancel := context.WithCancel(t.Context())
	b.fail = func(n int) error {
		if n == 2 {
			cancel()
			return ctx.Err()
		}
		return nil
	}
	if _, err := b.s.Calls(ctx, ask("ua:zzz", "7d", 50)); !errors.Is(err, context.Canceled) || len(b.steps) != 2 {
		t.Errorf("after the requester left: %v, %d steps", err, len(b.steps))
	}
	b.fail = func(int) error { return storage.ErrUnavailable }
	if _, err := b.s.Calls(t.Context(), ask("", "7d", 50)); !errors.Is(err, storage.ErrUnavailable) {
		t.Errorf("%v", err)
	}
	for _, r := range []string{"disconnected", "error"} {
		if n := b.reg.Counter("collector_search_total", r).Value(); n != 1 {
			t.Errorf("%s counted %d times", r, n)
		}
	}
	// The wait for a turn is part of the time of the search.
	b = newBench(calls(500, t0.Add(-time.Second), time.Minute))
	b.cost = func(q *storage.SearchStep) time.Duration { return time.Hour }
	x, _ := b.s.lim.acquire(t.Context(), "token:1", 0)
	_, _ = b.s.lim.acquire(t.Context(), "token:1", 0)
	done := make(chan error, 1)
	go func() {
		_, err := b.s.Calls(t.Context(), ask("code:200 ua:zzz", "7d", 50))
		done <- err
	}()
	for b.clk.Pending() == 0 {
		time.Sleep(time.Millisecond) //aztarn:allow-sleep waits for the goroutine to reach its timer
	}
	b.clk.Advance(1900 * time.Millisecond)
	x()
	if err := <-done; !errcode.Is(err, errcode.SearchNoProgress) {
		t.Errorf("%v", err)
	}
	if d := b.clk.Now().Sub(t0); d != b.cfg.Timeout.D() {
		t.Errorf("ended after %s", d)
	}
	if last := b.steps[len(b.steps)-1]; last.To.Sub(last.From) != time.Minute {
		t.Errorf("after a wait the last try had %s", last.To.Sub(last.From))
	}
	if b.s.lim.total != 1 {
		t.Errorf("%d turns are still taken", b.s.lim.total)
	}
}

// The scope is that of the reader at each page, not the one of the first.
//
// Requirements: 004/FR-014, 004/FR-035
func TestScopeOnEveryPage(t *testing.T) {
	b := newBench(calls(20, t0.Add(-time.Second), time.Minute))
	r := ask("", "1h", 5)
	r.Cursor = b.page(t, r).Next
	r.Identity.Scope = access.Scope{}
	if p := b.page(t, r); len(p.Calls) != 0 || p.Next != "" {
		t.Errorf("%d calls outside the scope", len(p.Calls))
	}
}

// Nothing in the pages of a reader of some nodes depends on the calls of the
// others, also when the time ends: not the point from which a page is
// complete, not whether another one follows, not the cursor.
//
// Requirements: 004/FR-026, 004/FR-035
func TestPagesTellNothingOfHiddenCalls(t *testing.T) {
	seen := calls(60, t0.Add(-50*time.Hour), 3*time.Minute)
	hidden := append(calls(40, t0.Add(-3*time.Hour), 7*time.Minute), calls(40, t0.Add(-100*time.Hour-123*time.Microsecond), 11*time.Minute)...)
	hidden = append(hidden, calls(2, t0.Add(-300*24*time.Hour), time.Minute)...) // the clock of a node was wrong
	hidden = append(hidden, calls(2, t0.Add(20*24*time.Hour), time.Minute)...)
	for i := range hidden {
		hidden[i].UUID[2], hidden[i].Nodes = 8, []string{"edge-b"}
	}
	scope, err := access.Nodes("edge-a")
	if err != nil {
		t.Fatal(err)
	}
	type answer struct {
		page *Page
		err  string
	}
	pages := func(rows []storage.CallRow, r Request, perHour time.Duration) (out []answer) {
		b := newBench(slices.Clone(rows))
		for i := range 9 {
			d := storage.Day{Type: storage.TypeCall, Day: storage.DateOf(t0).Add(-i), State: storage.DayPrepared}
			for _, c := range rows {
				if first := c.FirstAt; c.Day == d.Day || i == 0 && c.Day.Time().Before(storage.DateOf(t0).Add(-9).Time()) || i == 0 && c.FirstAt.After(t0) {
					if d.MinStart == nil || first.Before(*d.MinStart) {
						d.MinStart = &first
					}
					if d.MaxStart == nil || first.After(*d.MaxStart) {
						d.MaxStart = &first
					}
				}
			}
			b.days = append(b.days, d)
		}
		b.cost = func(q *storage.SearchStep) time.Duration { // of the stored days
			from := storage.DateOf(t0).Add(-8).Time()
			if q.From.After(from) {
				from = q.From
			}
			return time.Duration(max(0, q.To.Sub(from).Hours()) * float64(perHour))
		}
		r.Identity.Scope = scope
		for range 200 {
			p, err := b.s.Calls(t.Context(), r)
			if err != nil {
				return append(out, answer{err: err.Error()})
			}
			out = append(out, answer{page: p})
			if r.Cursor = p.Next; p.Next == "" {
				return out
			}
		}
		t.Fatal("the pages do not end")
		return nil
	}
	partial := 0
	for _, perHour := range []time.Duration{0, 10 * time.Millisecond, 400 * time.Millisecond, 3 * time.Second} {
		for _, r := range []Request{ask("", "7d", 20), ask("ua:x", "7d", 20), ask("code:486", "7d", 60), ask("from:5550001", "400d", 20), {
			Identity: who("1"), Endpoint: "calls", Query: "callid:x", Range: query.RangeText{From: "2026-01-01", To: "2027-02-01"},
		}} {
			if perHour > time.Second && r.Range.Last != "7d" {
				continue // hundreds of pages
			}
			want, got := pages(seen, r, perHour), pages(append(slices.Clone(seen), hidden...), r, perHour)
			if !reflect.DeepEqual(got, want) {
				for i := range min(len(got), len(want)) {
					if !reflect.DeepEqual(got[i], want[i]) {
						t.Errorf("%q over %+v, %s per hour: page %d is\n%+v %s, without the others\n%+v %s", r.Query, r.Range, perHour, i, got[i].page, got[i].err, want[i].page, want[i].err)
						break
					}
				}
				if len(got) != len(want) {
					t.Errorf("%q over %+v, %s per hour: %d pages, without the others %d", r.Query, r.Range, perHour, len(got), len(want))
				}
			}
			for _, a := range got {
				if a.page != nil && a.page.Partial {
					partial++
				}
			}
		}
	}
	if partial == 0 {
		t.Error("no page was partial")
	}
}
