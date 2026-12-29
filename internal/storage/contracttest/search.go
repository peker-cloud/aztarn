// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/querytest"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func (s *suite) parse(text string) *query.Query {
	s.t.Helper()
	q, err := query.Parse(text, query.Calls)
	if err != nil {
		s.t.Fatalf("%s: %v", text, err)
	}
	q, err = q.WithLegs(func(call string) ([]string, error) {
		if l, ok := s.legs[call]; ok {
			return l, nil
		}
		return []string{call}, nil
	})
	s.ok(err)
	return q
}

// step is a search of both days.
func (s *suite) step(text string) storage.SearchStep {
	s.t.Helper()
	return storage.SearchStep{Query: s.parse(text), Scope: access.Everything(), From: day1.Time(), To: day2.Add(1).Time(), Limit: storage.MaxList}
}

func (s *suite) search(q storage.SearchStep) *storage.SearchResult {
	s.t.Helper()
	r, err := s.Reader.Search(s.t.Context(), q)
	s.ok(err)
	return r
}

// found compares a step with the reference.
func (s *suite) found(what string, q storage.SearchStep, recs []*writeq.CallRecord) (got *storage.SearchResult) {
	s.t.Helper()
	got, err := s.Reader.Search(s.t.Context(), q)
	if err != nil {
		s.t.Fatalf("%s: %v", what, err)
	}
	want, more := Expected(recs, q)
	if len(got.Rows) != len(want) || got.More != more {
		s.t.Errorf("%s: %d calls, more %t; want %d, %t", what, len(got.Rows), got.More, len(want), more)
		return got
	}
	for i := range want {
		if got.Rows[i].UUID != want[i].UUID {
			s.t.Errorf("%s: call %d is %s, want %s", what, i, text(got.Rows[i]), text(*want[i]))
			return got
		}
	}
	return got
}

// population is a set of calls in which every field has several values and
// is sometimes absent. Some are stored under another day than their start.
func (s *suite) population(n int) []*writeq.CallRecord {
	s.t.Helper()
	rng := rand.New(rand.NewPCG(4, 1300))
	type user struct{ text, digits, rev string }
	users := []user{
		{"+1-555-0001", "15550001", "10005551"},
		{"5550002", "5550002", "2000555"},
		{"15551234", "15551234", "43215551"},
		{"(1) 555.0001", "15550001", "10005551"},
		{"Alice", "", ""},
		{"alice", "", ""},
		{"bob%_\\'x", "", ""},
		{"Ñandú", "", ""},
	}
	addrs := []string{"192.0.2.10:5060", "192.0.2.9:5080", "198.51.100.20:5060", "203.0.113.7:5061", "[2001:db8::20]:65535", "[2001:db8:1::1]:5060"}
	agents := []string{"Phone/1.0, (x)", "phone 2", "Example PBX", `Gateway\2 "q"`, "<x> & y", "Équipe"}
	some := func(p float64) bool { return rng.Float64() < p }
	var out []*writeq.CallRecord
	for i := range n {
		// Few start times, so that several calls share one.
		at := day1.Time().Add(time.Duration(rng.IntN(48*6)) * 10 * time.Minute).Add(time.Duration(rng.IntN(3)) * time.Microsecond)
		day := storage.DateOf(at)
		if some(0.05) {
			day = day2
		}
		r := s.call(i, day, at)
		r.Partial = some(0.2)
		if some(0.8) {
			u := users[rng.IntN(len(users))]
			if r.Caller = &u.text; u.digits != "" {
				r.CallerDigits, r.CallerRev = &u.digits, &u.rev
			}
		}
		if some(0.8) {
			u := users[rng.IntN(len(users))]
			if r.Callee = &u.text; u.digits != "" {
				r.CalleeDigits, r.CalleeRev = &u.digits, &u.rev
			}
		}
		if some(0.8) {
			r.Src = ptr(netip.MustParseAddrPort(addrs[rng.IntN(len(addrs))]))
		}
		if some(0.8) {
			r.Dst = ptr(netip.MustParseAddrPort(addrs[rng.IntN(len(addrs))]))
		}
		r.Nodes = [][]string{{"edge-a"}, {"edge-b"}, {"edge-a", "edge-b"}, {"core \"1\", {x}"}, {}}[rng.IntN(5)]
		if some(0.7) {
			r.UserAgents = []string{agents[rng.IntN(len(agents))]}
			if some(0.4) {
				r.UserAgents = append(r.UserAgents, agents[rng.IntN(len(agents))])
			}
		}
		if some(0.7) {
			r.Codecs = [][]string{{"PCMA"}, {"PCMU", "opus"}, {"pcma", "G729"}}[rng.IntN(3)]
		}
		if some(0.8) {
			r.FinalStatus = ptr([]int{200, 200, 200, 486, 487, 500, 503}[rng.IntN(7)])
		}
		if some(0.6) {
			r.DurationMS = ptr([]int64{0, 1, 1500, 3000, 3001, 59500, 1 << 60}[rng.IntN(7)])
		}
		if some(0.6) {
			r.SetupMS = ptr([]int64{0, 250, 1000, 1500, 4000}[rng.IntN(5)])
		}
		if some(0.6) {
			r.ReleasedBy = ptr([]string{"caller", "callee", "network"}[rng.IntN(3)])
		}
		if some(0.4) {
			r.Q850Cause = ptr([]int{16, 17, 34}[rng.IntN(3)])
		}
		rtp := func() *writeq.RTPTotals {
			t := []writeq.RTPTotals{{}, {Packets: 1000}, {Packets: 995, Lost: 5}, {Packets: 990, Lost: 10}, {Packets: 1, Lost: 2}}[rng.IntN(5)]
			if some(0.7) {
				t.JitterUS = ptr([]int64{0, 1250, 20_000}[rng.IntN(3)])
			}
			return &t
		}
		if some(0.6) {
			r.RTPFwd = rtp()
		}
		if some(0.6) {
			r.RTPRev = rtp()
		}
		for _, x := range []**string{&r.Trunk, &r.TrunkOut, &r.Destination} {
			if some(0.4) {
				*x = ptr([]string{"carrier-a", "carrier-b", "mobile"}[rng.IntN(3)])
			}
		}
		if some(0.5) {
			r.Tenant = ptr([]string{"customer-a", "customer-b", "customer-c"}[rng.IntN(3)])
			if some(0.4) {
				r.TenantOut = ptr([]string{"customer-a", "customer-b", "customer-d"}[rng.IntN(3)])
			}
		}
		if some(0.7) {
			r.AnalysisRef, r.FindingRules, r.Findings = ptr("standard@1"), []string{}, []writeq.Finding{}
			if some(0.5) {
				r.FindingRules = [][]string{{"media.loss"}, {"media.loss", "media.mos"}, {"session.srd"}}[rng.IntN(3)]
				if some(0.8) { // otherwise all are suppressed
					r.FindingSeverity = ptr(writeq.Severity(1 + rng.IntN(4)))
				}
			}
			if some(0.6) {
				r.MOSx100, r.MOSEstimated = ptr([]int{100, 341, 360, 441}[rng.IntN(4)]), ptr(some(0.5))
			}
			if some(0.6) {
				r.MediaClass = ptr([]string{writeq.MediaBoth, writeq.MediaOneWay, writeq.MediaNone}[rng.IntN(3)])
			}
			if len(r.Nodes) > 0 {
				r.CountNode = &r.Nodes[0]
			}
		}
		out = append(out, r)
	}
	batch := make([]writeq.Record, len(out))
	for i, r := range out {
		batch[i] = r
	}
	s.write(batch...)
	return out
}

// Every field and operator, and combinations of them, find the calls of the
// reference; so does the evaluator. A search that finds nothing or all
// proves little, so most must do neither.
func searchFields(t *testing.T, s *suite) {
	recs := s.population(600)
	useful, total := 0, 0
	for _, text := range querytest.Queries {
		total++
		if n := s.agree(text, s.step(text), recs); n > 0 && n < len(recs) {
			useful++
		}
	}
	if useful*4 < total*3 {
		t.Errorf("only %d of %d queries tell calls apart", useful, total)
	}
}

// agree compares a step and the evaluator with the reference, and returns
// how many calls match the query, wherever they are.
func (s *suite) agree(what string, q storage.SearchStep, recs []*writeq.CallRecord) int {
	s.t.Helper()
	s.found(what, q, recs)
	every := storage.SearchStep{Query: q.Query, Scope: access.Everything(), From: day1.Add(-10_000).Time(), To: day2.Add(1000).Time(), Limit: len(recs)}
	want, _ := Expected(recs, every)
	match := map[writeq.UUID]bool{}
	for _, r := range want {
		match[r.UUID] = true
	}
	for _, r := range recs {
		if got := q.Query.Match(storage.QueryValues(r)); got != match[r.UUID] {
			s.t.Errorf("%s: the evaluator says %t for %s", what, got, textOf(r))
			break
		}
	}
	return len(want)
}

func textOf(r *writeq.CallRecord) string { return text(*r) }

// Pages follow each other without a gap or a repetition, whatever index
// leads, while calls arrive; a step has its start and not its end.
func searchPages(t *testing.T, s *suite) {
	recs := s.population(200)
	for _, text := range []string{"", "code:200", "from:*0001", "number:15550001 OR code:486", "ua:phone"} {
		for _, limit := range []int{1, 7, 100} {
			if limit == 1 && text != "from:*0001" {
				continue // one is enough for pages of one call
			}
			q := s.step(text)
			q.Limit = limit
			for page := 0; ; page++ {
				r := s.found(fmt.Sprintf("%q, page %d of %d", text, page, limit), q, recs)
				if !r.More {
					break
				}
				last := r.Rows[len(r.Rows)-1]
				q.Before = &storage.Cursor{Start: last.FirstAt, UUID: last.UUID}
				if page == 1 { // newer than the page: it does not change it
					n := s.call(10_000+len(recs), day2, day2.Time().Add(24*time.Hour-time.Second))
					s.write(n)
					recs = append(recs, n)
				}
			}
		}
	}
	at := recs[0].FirstAt
	for _, c := range [][2]time.Time{{at, at.Add(time.Microsecond)}, {at.Add(-time.Hour), at}, {day2.Time(), day2.Add(1).Time()}, {day1.Add(-3).Time(), day1.Time()}} {
		q := s.step("")
		q.From, q.To = c[0], c[1]
		s.found(fmt.Sprintf("from %s to %s", c[0], c[1]), q, recs)
	}
}

// A call is found by its start, whatever day it is stored under.
func searchOtherDays(t *testing.T, s *suite) {
	noon := day1.Time().Add(12 * time.Hour)
	recs := []*writeq.CallRecord{
		s.full(1, day1, noon), s.full(2, day2, noon.Add(-time.Minute)), s.full(3, day2, noon.Add(time.Minute)),
		s.full(4, day1, day2.Time().Add(time.Hour)), s.full(5, day2, time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC)),
	}
	for _, r := range recs {
		s.write(r)
	}
	for _, text := range []string{"", "from:15550001"} {
		q := s.step(text)
		s.found("both days", q, recs)
		q.Limit = 2
		s.found("the first two", q, recs)
		q.From, q.To = time.Date(1998, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		s.found("long before", q, recs)
	}
	for i, r := range s.search(s.step("")).Rows { // the whole row comes back
		s.same("row", r, map[int]*writeq.CallRecord{0: recs[3], 1: recs[2], 2: recs[0], 3: recs[1]}[i])
	}
}

// scopes are limits of each kind.
func scopes(s *suite, one, two, unknown access.Scope) map[string]access.Scope {
	limit := func(tenants, trunks, nodes []string) access.Scope {
		x, err := access.Limit(tenants, trunks, nodes)
		s.ok(err)
		return x
	}
	a, carrier := limit([]string{"customer-a"}, nil, nil), limit(nil, []string{"carrier-a"}, nil)
	has := func(tenant string) (trunks, nodes []string) {
		if tenant == "customer-a" {
			return []string{"carrier-a"}, nil
		}
		return nil, nil
	}
	return map[string]access.Scope{
		"nothing": {}, "one": one, "two": two, "unknown": unknown, "everything": access.Everything(),
		"a tenant": a, "a tenant and its trunks": a.Named(has), "two tenants": limit([]string{"customer-a", "customer-d"}, nil, nil), "a trunk": carrier, "another tenant": limit([]string{"gone"}, nil, nil),
		"mixed": limit([]string{"customer-b"}, []string{"carrier-b"}, []string{"edge-b"}), "a tenant within nodes": a.And(one), "a tenant within a trunk": a.And(carrier),
	}
}

// The scope limits a search and the opening of a call, which answers as for
// an unknown one.
func searchScope(t *testing.T, s *suite) {
	recs := s.population(200)
	one, err := access.Nodes("edge-a")
	s.ok(err)
	two, err := access.Nodes("edge-a", `core "1", {x}`)
	s.ok(err)
	other, err := access.Nodes("EDGE-A", "edge", "nothing")
	s.ok(err)
	for name, scope := range scopes(s, one, two, other) {
		for _, text := range []string{
			"", "code:200", "-node:edge-a", "node:edge-b OR from:*0001",
			"trunk:carrier-a", "-trunk:carrier-a", "trunk:carrier-b", "-trunk:carrier-b", "-trunk:nobody", "trunk.in:carrier* OR code:200", "trunk:none", "-trunk:none", "-(trunk.out:carrier-b code:200)",
			"tenant:customer-a", "-tenant:customer-a", "tenant:customer-b", "-tenant:customer-b", "-tenant:nobody", "tenant:customer*", "-tenant:customer*", "tenant:none", "-tenant:none", "-(-tenant:none)", "tenant:none OR code:200",
		} {
			q := s.step(text)
			q.Scope = scope
			s.found(name+" "+text, q, recs)
		}
		for _, r := range recs[:40] {
			for _, ref := range []storage.CallRef{{UUID: r.UUID}, {UUID: r.UUID, Day: r.Day}} {
				c, err := s.Reader.ReadCall(t.Context(), ref, scope)
				s.ok(err)
				if seen := c.State != storage.StateNotFound; seen != scope.Allows(r.Places()) || !seen && (c.Row.CallID != "" || c.Detail != nil) {
					t.Errorf("%s: a call of %q is %s", name, r.Nodes, c.State)
				}
			}
		}
	}
	if n := len(s.search(storage.SearchStep{Query: s.parse(""), From: day1.Time(), To: day2.Time(), Limit: 10}).Rows); n != 0 {
		t.Errorf("without a scope %d calls are found", n)
	}
}

// A step ends at its limit or when the requester leaves; the next one works.
func searchLimits(t *testing.T, s *suite) {
	recs := s.population(50)
	q := s.step("code:200")
	s.SlowReads(20 * ReadTimeout)
	short := q
	short.Timeout = ReadTimeout / 5
	start := time.Now()
	if _, err := s.Reader.Search(t.Context(), short); !errors.Is(err, storage.ErrTimeout) {
		t.Errorf("over its limit: %v", err)
	}
	if d := time.Since(start); d > 5*ReadTimeout {
		t.Errorf("ended after %s, limit %s", d, short.Timeout)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(ReadTimeout/5, cancel)
	long := q
	long.Timeout = 20 * ReadTimeout
	start = time.Now()
	if _, err := s.Reader.Search(ctx, long); !errors.Is(err, context.Canceled) {
		t.Errorf("after the requester left: %v", err)
	}
	if d := time.Since(start); d > 10*ReadTimeout {
		t.Errorf("ended %s after the requester left", d)
	}
	s.SlowReads(0)
	for range 20 { // more reads than connections
		s.found("after the limits", q, recs)
	}
}

// A day that is dropped during a step does not make its answer shorter.
func searchDropped(t *testing.T, s *suite) {
	recs := s.population(100)
	q := s.step("")
	s.AfterDays(func() { s.drop(storage.TypeCall, day1, storage.DropRetention) })
	if r, err := s.Reader.Search(t.Context(), q); !errors.Is(err, storage.ErrDayDropped) {
		t.Errorf("%v %+v", err, r)
	}
	left := []*writeq.CallRecord{}
	for _, r := range recs {
		if r.Day == day2 {
			left = append(left, r)
		}
	}
	s.found("the day that is left", q, left)
}

func searchInvalid(t *testing.T, s *suite) {
	live, err := query.Parse("", query.Live)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(q *storage.SearchStep){
		"no query":     func(q *storage.SearchStep) { q.Query = nil },
		"live query":   func(q *storage.SearchStep) { q.Query = live },
		"no limit":     func(q *storage.SearchStep) { q.Limit = 0 },
		"over a page":  func(q *storage.SearchStep) { q.Limit = storage.MaxList + 1 },
		"empty range":  func(q *storage.SearchStep) { q.To = q.From },
		"limit before": func(q *storage.SearchStep) { q.Timeout = -1 },
	} {
		q := s.step("")
		change(&q)
		if _, err := s.Reader.Search(t.Context(), q); !errors.Is(err, storage.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
