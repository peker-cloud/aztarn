// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package search

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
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

// minutes is a storage with one call in each minute from since on, of a
// source that depends on the minute.
type minutes struct {
	clk     *clock.Fake
	since   time.Time
	sources int
	folded  bool // some are over the limit of combinations
	cost    func(q *storage.SumStep) time.Duration
	fail    func(n int) error
	asked   []storage.SumStep
	storage.Searcher
	storage.AcknowledgementReader
	txs []storage.TransactionRow
}

func (m *minutes) Days(context.Context) (out []storage.Day, err error) {
	for d := storage.DateOf(m.since); !d.Time().After(t0); d = d.Add(1) {
		out = append(out, storage.Day{Type: storage.TypeMinute, Day: d}, storage.Day{Type: storage.TypeNonInviteTx, Day: d})
	}
	return append(out, storage.Day{Type: storage.TypeMinute, Day: 1, State: storage.DayDropped}), nil
}

func (m *minutes) source(at time.Time) string {
	return fmt.Sprintf("192.0.2.%d", int(at.Unix()/60)%m.sources)
}

func (m *minutes) wait(q storage.SumStep) error {
	m.asked = append(m.asked, q)
	if m.fail != nil {
		if err := m.fail(len(m.asked)); err != nil {
			return err
		}
	}
	if m.cost == nil {
		return q.Validate()
	}
	d := m.cost(&q)
	m.clk.Advance(min(d, q.Timeout))
	if d > q.Timeout {
		return storage.ErrTimeout
	}
	return q.Validate()
}

func (m *minutes) SumAggregates(_ context.Context, q storage.SumStep) (out []storage.Sum, err error) {
	if err := m.wait(q); err != nil {
		return nil, err
	}
	if slices.Contains(q.Nodes, "other") && !m.folded {
		return nil, nil
	}
	for i := range len(q.Bounds) - 1 {
		n := map[int]uint64{}
		for at := q.Bounds[i]; at.Before(q.Bounds[i+1]); at = at.Add(time.Minute) {
			if !at.Before(m.since) {
				g := 0
				if len(q.By) > 0 {
					g = slices.IndexFunc(q.Groups, func(k []string) bool { return k[0] == m.source(at) })
				}
				n[g]++
			}
		}
		for g := storage.OtherGroups; g < storage.MaxGroups; g++ {
			if n[g] > 0 {
				out = append(out, storage.Sum{Step: i, Group: g, Count: n[g]})
			}
		}
	}
	return out, nil
}

func (m *minutes) LargestGroups(_ context.Context, q storage.SumStep, limit int) (out [][]string, err error) {
	if err := m.wait(q); err != nil {
		return nil, err
	}
	for i := range min(m.sources, limit) {
		out = append(out, []string{fmt.Sprintf("192.0.2.%d", i)})
	}
	return out, nil
}

func (m *minutes) ReadTransaction(context.Context, writeq.UUID, access.Scope) (*storage.StoredTransaction, error) {
	return nil, nil
}

func (m *minutes) Transactions(_ context.Context, q storage.SearchStep) (*storage.TransactionResult, error) {
	if err := q.ValidateTransactions(); err != nil {
		return nil, err
	}
	out := &storage.TransactionResult{}
	for _, r := range m.txs { // newest first
		after := q.Before == nil || cmp.Or(r.StartAt.Compare(q.Before.Start), slices.Compare(r.UUID[:], q.Before.UUID[:])) < 0
		if r.StartAt.Before(q.From) || !r.StartAt.Before(q.To) || !after || !q.Query.Match(storage.TransactionValues(&r)) || !q.Scope.AllowsNode(r.Node) {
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

func newCounts(since time.Time) (*minutes, *Searcher) {
	m := &minutes{clk: clock.NewFake(t0), since: since, sources: 3}
	cfg := config.Defaults().Search
	return m, New(Options{Storage: m, Key: Key{1}, Config: func() config.Search { return cfg }, Clock: m.clk, Metrics: metrics.New()})
}

func counts(t *testing.T, s *Searcher, r CountRequest) *Counts {
	t.Helper()
	r.Identity = who("1")
	r.Type = cmp.Or(r.Type, storage.TypeMinute)
	c, err := s.Counts(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func total(c *Counts) (n uint64) {
	for _, p := range c.Points {
		n += p.Count
	}
	return n
}

// Requirements: 004/FR-021
func TestCountStepsOfAZone(t *testing.T) {
	_, s := newCounts(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC))
	for _, tc := range []struct {
		from, to, zone string
		step           time.Duration
		want           []uint64
		first          string
	}{
		{"2026-03-07", "2026-03-10", "America/New_York", day, []uint64{1440, 23 * 60, 1440}, "2026-03-07T05:00:00Z"},
		{"2026-10-31", "2026-11-03", "America/New_York", day, []uint64{1440, 25 * 60, 1440}, "2026-10-31T04:00:00Z"},
		{"2026-11-01", "2026-11-02", "America/New_York", 0, slices.Repeat([]uint64{5}, 300), "2026-11-01T04:00:00Z"},
		{"2026-09-05", "2026-09-07", "America/Santiago", day, []uint64{1440, 23 * 60}, "2026-09-05T04:00:00Z"}, // midnight is skipped
		{"2024-11-02", "2024-11-04", "America/Havana", day, []uint64{1440, 25 * 60}, "2024-11-02T04:00:00Z"},   // and shown twice
		{"2026-06-01T10:20", "2026-06-01T13:10", "Asia/Kolkata", time.Hour, []uint64{40, 60, 60, 10}, "2026-06-01T04:50:00Z"},
		{"2026-06-01T23:50:30", "2026-06-02T00:20:01", "", 15 * time.Minute, []uint64{10, 15, 6}, "2026-06-01T23:50:00Z"},
	} {
		if tc.step == 0 {
			tc.step = 5 * time.Minute
		}
		c := counts(t, s, CountRequest{Range: query.RangeText{From: tc.from, To: tc.to, Zone: tc.zone}, Step: tc.step})
		var got []uint64
		for _, p := range c.Points {
			got = append(got, p.Count)
		}
		if !slices.Equal(got, tc.want) || c.Points[0].At.Format(time.RFC3339) != tc.first || c.Partial || !c.CompleteFrom.Equal(c.Range.From) {
			t.Errorf("%s of %s: %d points %v from %s", tc.from, tc.zone, len(got), got, c.Points[0].At)
		}
	}
}

// Requirements: 004/FR-005, 004/FR-021
func TestCountStepChosenAndLimited(t *testing.T) {
	_, s := newCounts(t0.Add(-100 * day))
	for last, want := range map[string]time.Duration{"1h": time.Minute, "24h": time.Minute, "2d": 5 * time.Minute, "7d": 15 * time.Minute, "60d": time.Hour, "90d": day, "1000d": day} {
		if c := counts(t, s, CountRequest{Range: query.RangeText{Last: last}}); c.Step != want || c.Partial {
			t.Errorf("%s: %s", last, c.Step)
		}
	}
	for _, tc := range []struct {
		last string
		step time.Duration
		code errcode.Code
	}{{"2d", time.Minute, errcode.APIRequestInvalid}, {"1h", 2 * time.Minute, errcode.APIRequestInvalid}, {"2000d", 0, errcode.SearchRangeTooLong}} {
		_, err := s.Counts(t.Context(), CountRequest{Identity: who("1"), Type: storage.TypeMinute, Range: query.RangeText{Last: tc.last}, Step: tc.step})
		if !errcode.Is(err, tc.code) {
			t.Errorf("%s by %s: %v", tc.last, tc.step, err)
		}
		if tc.last == "2d" && err != nil && !strings.Contains(err.Error(), "5m") {
			t.Errorf("the shortest step is not named: %v", err)
		}
	}
	c := counts(t, s, CountRequest{Range: query.RangeText{Last: "200d"}})
	if c.OldestStored == nil || !c.OldestStored.Equal(storage.DateOf(t0.Add(-100*day)).Time()) || !c.CompleteFrom.Equal(c.Range.From) {
		t.Errorf("oldest %v, complete from %s", c.OldestStored, c.CompleteFrom)
	}
	if c := counts(t, s, CountRequest{}); !c.DefaultRange || total(c) != 60 || c.OldestStored != nil || c.Groups != nil {
		t.Errorf("without a range: %+v", c)
	}
}

// Requirements: 004/FR-021
func TestCountGroups(t *testing.T) {
	m, s := newCounts(t0.Add(-30 * day))
	m.sources = 150
	c := counts(t, s, CountRequest{Range: query.RangeText{Last: "3d"}, Step: time.Hour, By: []storage.Dimension{storage.BySource}})
	other := uint64(0)
	for i, p := range c.Points {
		if p.Group == storage.OtherGroups {
			other += p.Count
		}
		if i > 0 && (p.At.Before(c.Points[i-1].At) || p.At.Equal(c.Points[i-1].At) && p.Group <= c.Points[i-1].Group) {
			t.Fatalf("point %d is out of order", i)
		}
	}
	if len(c.Groups) != storage.MaxGroups || total(c) != 3*1440 || other == 0 {
		t.Errorf("%d groups, %d in total, %d other", len(c.Groups), total(c), other)
	}
}

// Requirements: 004/FR-003, 004/FR-021
func TestCountsEndInTime(t *testing.T) {
	m, s := newCounts(t0.Add(-100 * day))
	r := CountRequest{Range: query.RangeText{Last: "50d"}, Step: time.Hour, By: []storage.Dimension{storage.BySource}}
	m.cost = func(q *storage.SumStep) time.Duration { // 400 ms for a day
		return time.Duration(q.Bounds[len(q.Bounds)-1].Sub(q.Bounds[0]).Hours() / 24 * 400 * float64(time.Millisecond))
	}
	began := m.clk.Now()
	c := counts(t, s, r)
	if took := m.clk.Now().Sub(began); took > 10*time.Second {
		t.Errorf("took %s", took)
	}
	if !c.Partial || c.Reason != ReasonTimeout || !c.CompleteFrom.After(c.Range.From) || !c.CompleteFrom.Before(t0) || !c.Points[0].At.Equal(c.CompleteFrom) ||
		total(c) != uint64(c.Range.To.Sub(c.CompleteFrom)/time.Minute) {
		t.Errorf("complete from %s, %d in total, reason %q", c.CompleteFrom, total(c), c.Reason)
	}
	m.cost = func(*storage.SumStep) time.Duration { return time.Minute }
	r.Identity, r.Type = who("1"), storage.TypeMinute
	if _, err := s.Counts(t.Context(), r); !errcode.Is(err, errcode.SearchNoProgress) {
		t.Errorf("nothing was counted: %v", err)
	}
	m.cost = nil

	// A day dropped meanwhile is read again without it, but not for ever.
	drops := 0
	m.asked, m.fail = nil, func(n int) error {
		if n > 2 && drops < 2 {
			drops++
			return storage.ErrDayDropped
		}
		return nil
	}
	if c := counts(t, s, r); c.Partial || total(c) != uint64(c.Range.To.Sub(c.Range.From)/time.Minute) {
		t.Errorf("after a dropped day: %d, %+v", total(c), c.Reason)
	}
	m.asked, m.fail = nil, func(n int) error {
		if n > 2 {
			return storage.ErrDayDropped
		}
		return nil
	}
	if c := counts(t, s, r); !c.Partial || c.Reason != ReasonDayDropped {
		t.Errorf("days that keep going: %+v", c.Reason)
	}
	broken := errors.New("connection lost")
	m.asked, m.fail = nil, func(int) error { return broken }
	if _, err := s.Counts(t.Context(), r); !errors.Is(err, broken) {
		t.Errorf("%v", err)
	}
}

// Requirements: 004/FR-003, 004/FR-014
func TestTransactionPages(t *testing.T) {
	m, s := newCounts(t0.Add(-3 * day))
	for i := range 100 {
		m.txs = append(m.txs, storage.TransactionRow{UUID: [16]byte{200 - byte(i)}, StartAt: t0.Add(-time.Duration(i/3) * time.Hour), Node: []string{"edge-a", "edge-b"}[i%2], Method: "OPTIONS"})
	}
	scope, _ := access.Nodes("edge-a")
	for name, tc := range map[string]struct {
		who  *access.Identity
		want int
	}{"every node": {who("1"), 97}, "one node": {&access.Identity{Kind: access.KindToken, ID: "2", Scope: scope}, 48}} {
		r := Request{Identity: tc.who, Endpoint: "transactions", Query: "method:OPTIONS", Range: query.RangeText{Last: "3d"}, Limit: 7}
		var got []storage.TransactionRow
		for range 50 {
			p, err := s.Transactions(t.Context(), r)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, p.Transactions...)
			if r.Cursor = p.Next; p.Next == "" {
				break
			}
		}
		if len(got) != tc.want { // those that start now are not before now
			t.Errorf("%s: %d, want %d", name, len(got), tc.want)
		}
		if slices.ContainsFunc(got, func(x storage.TransactionRow) bool { return !tc.who.Scope.AllowsNode(x.Node) }) {
			t.Errorf("%s: another node", name)
		}
	}
	p, err := s.Transactions(t.Context(), Request{Identity: who("1"), Endpoint: "transactions", Limit: 2})
	if err != nil || p.Next == "" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := s.Calls(t.Context(), Request{Identity: who("1"), Endpoint: "calls", Limit: 5, Cursor: p.Next}); !errcode.Is(err, errcode.SearchCursorInvalid) {
		t.Errorf("a cursor of transactions for calls: %v", err)
	}
	if _, err := s.Transactions(t.Context(), Request{Identity: who("1"), Query: "codec:PCMU"}); err == nil {
		t.Error("a field of calls was accepted")
	}
}

// A limited person knows when calls were counted without saying whose they
// were, and nobody else needs to.
//
// Requirements: 008/FR-009
func TestCountsOverTheLimitOfCombinations(t *testing.T) {
	scope, err := access.Limit([]string{"x"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	x := &access.Identity{Kind: access.KindUser, ID: "1", Scope: scope}
	for name, c := range map[string]struct {
		who    *access.Identity
		folded bool
		want   bool
	}{"limited": {x, true, true}, "limited, and nothing was folded": {x, false, false}, "everything": {who("1"), true, false}} {
		m, s := newCounts(t0.Add(-3 * time.Hour))
		m.folded = c.folded
		got, err := s.Counts(t.Context(), CountRequest{Identity: c.who, Type: storage.TypeMinute, Range: query.RangeText{Last: "2h"}})
		if err != nil {
			t.Fatal(err)
		}
		if got.Incomplete != c.want || total(got) != 120 {
			t.Errorf("%s: incomplete is %v, with %d calls", name, got.Incomplete, total(got))
		}
	}
}
