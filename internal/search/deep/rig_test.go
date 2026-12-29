// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package deep

import (
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

var start = time.Date(2030, 5, 2, 12, 0, 0, 0, time.UTC)

// calls is a storage in memory. Reading it takes time of the fake clock.
type calls struct {
	mu       sync.Mutex
	clk      clock.Clock
	rows     []storage.CallRow // newest first
	blocks   map[writeq.UUID][]storage.DetailBlock
	dropped  map[string]bool // type and day
	perCall  time.Duration
	perRead  time.Duration
	err      error
	onRead   func(ctx context.Context)
	released int
	timeouts func(q storage.SearchStep) bool
	steps    []time.Duration
}

func (s *calls) took(d time.Duration) {
	if f, ok := s.clk.(*clock.Fake); ok && d > 0 {
		f.Advance(d)
	}
}

func (s *calls) Search(_ context.Context, q storage.SearchStep) (*storage.SearchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	s.steps = append(s.steps, q.To.Sub(q.From))
	if s.timeouts != nil && s.timeouts(q) {
		s.took(q.Timeout)
		return nil, storage.ErrTimeout
	}
	s.took(s.perRead)
	r := &storage.SearchResult{}
	for _, c := range s.rows {
		older := q.Before == nil || c.FirstAt.Before(q.Before.Start) || c.FirstAt.Equal(q.Before.Start) && slices.Compare(c.UUID[:], q.Before.UUID[:]) < 0
		if c.FirstAt.Before(q.From) || !c.FirstAt.Before(q.To) || !older || !q.Scope.Allows(c.Places()) || s.dropped["call "+c.Day.String()] {
			continue
		}
		if len(r.Rows) == q.Limit {
			r.More = true
			break
		}
		r.Rows = append(r.Rows, c)
	}
	return r, nil
}

func (s *calls) Days(context.Context) ([]storage.Day, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	days := map[storage.Date]*storage.Day{}
	for i := range s.rows {
		c := &s.rows[i]
		d := days[c.Day]
		if d == nil {
			d = &storage.Day{Type: storage.TypeCall, Day: c.Day, State: storage.DayPrepared, MinStart: &c.FirstAt, MaxStart: &c.FirstAt}
			days[c.Day] = d
		}
		if c.FirstAt.Before(*d.MinStart) {
			d.MinStart = &c.FirstAt
		}
	}
	var out []storage.Day
	for _, d := range days {
		for _, typ := range []storage.DayType{storage.TypeCall, storage.TypeDetail} {
			x := *d
			x.Type = typ
			if s.dropped[string(typ)+" "+d.Day.String()] {
				x.State = storage.DayDropped
			}
			out = append(out, x)
		}
	}
	return out, nil
}

func (s *calls) Details(ctx context.Context, day storage.Date, ids []writeq.UUID, fn func(*storage.DetailBlock) error) error {
	if s.onRead != nil {
		s.onRead(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		s.took(s.perCall)
		for _, b := range s.blocks[id] {
			if !b.Late && s.dropped["detail "+day.String()] {
				continue
			}
			if err := fn(&b); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *calls) Release() { s.mu.Lock(); s.released++; s.mu.Unlock() }

func callID(n int) (u writeq.UUID) {
	binary.BigEndian.PutUint64(u[8:], uint64(n))
	u[6], u[8] = 0x40, 0x80
	return u
}

func hop(node, raw string, at time.Time) *callv1.Hop {
	return &callv1.Hop{
		Key:          &callv1.HopKey{Method: new("INVITE"), CseqMethod: "INVITE", CseqNum: 1},
		Observations: []*callv1.Observation{{NodeId: node, CaptureNs: at.UnixNano(), CorrectedNs: at.UnixNano(), Raw: []byte(raw)}},
	}
}

func sip(text string) string {
	return "INVITE sip:5550002@example.org SIP/2.0\r\nX-Campaign: " + text + "\r\n\r\n"
}

var newEncoder = sync.OnceValues(calldetail.NewEncoder)

func encoder(t testing.TB) *calldetail.Encoder {
	e, err := newEncoder()
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// add stores a call that began at a time, with a text in its INVITE.
func (s *calls) add(t testing.TB, n int, at time.Time, node, text string) writeq.UUID {
	t.Helper()
	b, err := encoder(t).Detail(&callv1.CallDetail{Schema: callv1.Schema_SCHEMA_V1, Hops: []*callv1.Hop{hop(node, sip(text), at)}})
	if err != nil {
		t.Fatal(err)
	}
	id := callID(n)
	s.rows = append(s.rows, storage.CallRow{UUID: id, Day: storage.DateOf(at), CallID: fmt.Sprintf("call-%d@example.com", n), FirstAt: at, Nodes: []string{node}})
	slices.SortFunc(s.rows, func(a, b storage.CallRow) int {
		return cmp.Or(b.FirstAt.Compare(a.FirstAt), slices.Compare(b.UUID[:], a.UUID[:]))
	})
	s.blocks[id] = append(s.blocks[id], storage.DetailBlock{Call: id, Block: b})
	return id
}

func (s *calls) addLate(t testing.TB, id writeq.UUID, at time.Time, text string) {
	t.Helper()
	b, err := encoder(t).Late(&callv1.LateAddition{Schema: callv1.Schema_SCHEMA_V1, Hops: []*callv1.Hop{hop("edge-b", sip(text), at)}})
	if err != nil {
		t.Fatal(err)
	}
	s.blocks[id] = append(s.blocks[id], storage.DetailBlock{Call: id, Late: true, Block: b})
}

type rig struct {
	*Manager
	t        *testing.T
	clk      *clock.Fake
	db       *calls
	cfg      config.DeepSearch
	pressure Pressure
	pace     [storage.MaxBackground]pace
}

func options(t *testing.T, db *calls, clk clock.Clock, cfg *config.DeepSearch, p func() Pressure) Options {
	return Options{
		StateDir: t.TempDir(), Storage: db, Config: func() config.DeepSearch { return *cfg }, DefaultRange: func() time.Duration { return time.Hour },
		Key: search.Key{1}, Pressure: p, Clock: clk, Metrics: metrics.New(), Log: slog.New(slog.DiscardHandler),
	}
}

func limits() config.DeepSearch {
	return config.DeepSearch{
		Enabled: true, CPUCores: 0.5, ReadRate: 32 << 20, MaxRunning: 2, MaxPerIdentity: 1, MaxQueued: 20, MaxRange: config.Duration(7 * 24 * time.Hour),
		MaxDuration: config.Duration(30 * time.Minute), MaxResults: 10000, Expire: config.Duration(24 * time.Hour), PauseQueuePct: 10,
	}
}

func newRig(t *testing.T) *rig {
	t.Helper()
	clk := clock.NewFake(start)
	r := &rig{t: t, clk: clk, cfg: limits(), db: &calls{clk: clk, blocks: map[writeq.UUID][]storage.DetailBlock{}, dropped: map[string]bool{}}}
	m, err := Open(options(t, r.db, clk, &r.cfg, func() Pressure { return r.pressure }))
	if err != nil {
		t.Fatal(err)
	}
	r.Manager = m
	return r
}

// reopen starts again, as the collector does.
func (r *rig) reopen() {
	r.t.Helper()
	m, err := Open(r.o)
	if err != nil {
		r.t.Fatal(err)
	}
	r.Manager = m
}

func token(id string, nodes ...string) *access.Identity {
	scope := access.Everything()
	if len(nodes) > 0 {
		scope, _ = access.Nodes(nodes...)
	}
	return &access.Identity{Kind: access.KindToken, ID: id, Name: "token " + id, Permissions: []access.Permission{access.ViewCalls, access.ViewRaw, access.DeepSearch}, Scope: scope}
}

func lastDay(text string) Request { return Request{Text: text, Range: query.RangeText{Last: "24h"}} }

func (r *rig) create(who *access.Identity, q Request) Job {
	r.t.Helper()
	j, err := r.Create(who, q, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return j
}

func (r *rig) job(id string) *job {
	r.t.Helper()
	for _, j := range r.jobs {
		if j.ID == id {
			return j
		}
	}
	r.t.Fatal("no such job")
	return nil
}

// turn is one step of the first worker with the rest after it.
func (r *rig) turn() bool {
	wait, worked := r.step(r.t.Context(), 0, &r.pace[0])
	r.clk.Advance(wait)
	return worked
}

// finish works until a job ends.
func (r *rig) finish(id string) *job {
	r.t.Helper()
	j := r.job(id)
	for range 200000 {
		if j.State.Final() {
			return j
		}
		r.turn()
	}
	r.t.Fatalf("the job does not end: %+v", j.Job)
	return nil
}

func (r *rig) matches(who *access.Identity, id string) []Match {
	r.t.Helper()
	var out []Match
	for cursor := ""; ; {
		p, err := r.Matches(r.t.Context(), who, id, cursor, 2)
		if err != nil {
			r.t.Fatal(err)
		}
		out = append(out, p.Matches...)
		if cursor = p.Next; cursor == "" || !p.Job.State.Final() && len(p.Matches) == 0 {
			return out
		}
	}
}
