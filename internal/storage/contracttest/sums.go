// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"reflect"
	"slices"
	"sort"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/calldetail"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/querytest"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func dimension(a *writeq.AggregateRow, d storage.Dimension) string {
	return map[storage.Dimension]string{storage.ByNode: a.Node, storage.BySource: a.SourceAddr, storage.ByName: a.Name}[d]
}

func counted(a *writeq.AggregateRow, q *storage.SumStep) (key []string, step int, ok bool) {
	any := func(l []string, v string) bool { return len(l) == 0 || slices.Contains(l, v) }
	kind := map[storage.DayType]string{storage.TypeMinute: writeq.KindOutcome, storage.TypeNonInvite: writeq.KindMethod}[q.Type]
	allowed := q.Scope.AllowsNode(a.Node)
	if q.Type == storage.TypeMinute {
		p := access.Places{Nodes: []string{a.Node}}
		copy(p.Tenants[:], a.Tenants)
		copy(p.Trunks[:], a.Trunks)
		allowed = q.Scope.Allows(p)
	}
	if a.Kind != kind || !allowed || !any(q.Nodes, a.Node) || !any(q.Sources, a.SourceAddr) || !any(q.Names, a.Name) {
		return nil, 0, false
	}
	step = sort.Search(len(q.Bounds), func(i int) bool { return q.Bounds[i].After(a.Minute) }) - 1
	if step < 0 || step == len(q.Bounds)-1 {
		return nil, 0, false
	}
	for _, d := range q.By {
		key = append(key, dimension(a, d))
	}
	return key, step, true
}

// ExpectedSums is the independent reference of SumAggregates.
func ExpectedSums(recs []writeq.AggregateRow, q storage.SumStep) []storage.Sum {
	total := map[storage.Sum]uint64{}
	for i := range recs {
		key, step, ok := counted(&recs[i], &q)
		if !ok {
			continue
		}
		group := slices.IndexFunc(q.Groups, func(g []string) bool { return slices.Equal(g, key) })
		if len(q.By) == 0 {
			group = 0
		}
		total[storage.Sum{Step: step, Group: group}] += recs[i].Count
	}
	out := []storage.Sum{}
	for s, n := range total {
		s.Count = n
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b storage.Sum) int { return cmp.Or(a.Step-b.Step, a.Group-b.Group) })
	return out
}

// ExpectedGroups is the independent reference of LargestGroups.
func ExpectedGroups(recs []writeq.AggregateRow, q storage.SumStep, limit int) [][]string {
	type group struct {
		key   []string
		count uint64
	}
	var all []*group
	for i := range recs {
		key, _, ok := counted(&recs[i], &q)
		if !ok {
			continue
		}
		j := slices.IndexFunc(all, func(g *group) bool { return slices.Equal(g.key, key) })
		if j < 0 {
			j, all = len(all), append(all, &group{key: key})
		}
		all[j].count += recs[i].Count
	}
	slices.SortFunc(all, func(a, b *group) int { return cmp.Or(cmp.Compare(b.count, a.count), slices.Compare(a.key, b.key)) })
	var out [][]string
	for _, g := range all[:min(len(all), limit)] {
		out = append(out, g.key)
	}
	return out
}

// steps are n time steps of the same length.
func steps(from time.Time, length time.Duration, n int) (out []time.Time) {
	for i := range n + 1 {
		out = append(out, from.Add(time.Duration(i)*length))
	}
	return out
}

func sums(t *testing.T, s *suite) {
	rng := rand.New(rand.NewPCG(4, 21))
	var recs []writeq.AggregateRow
	nodes, names := []string{"edge-a", "edge-b", "core \"1\", {x}", ""}, []string{"answered", "486", "no_answer", "ñ'%"}
	for i := range 600 {
		at := day1.Time().Add(time.Duration(rng.IntN(48*60)) * time.Minute)
		a := aggregate(i, writeq.KindOutcome, names[rng.IntN(len(names))], at, uint64(rng.IntN(50)), rng.IntN(10) == 0)
		a.Node, a.SourceAddr = nodes[rng.IntN(len(nodes))], fmt.Sprintf("192.0.2.%d", rng.IntN(120))
		if rng.IntN(4) == 0 {
			a.Kind, a.Name = writeq.KindMethod, []string{"OPTIONS", "REGISTER"}[rng.IntN(2)]
		} else {
			a.Tenants = [][]string{nil, {"customer-a"}, {"customer \"b\", {x}"}, {"customer \"b\", {x}", "customer-a"}}[rng.IntN(4)]
			a.Trunks = [][]string{nil, {"t1"}, {"t2"}, {"t1", "t2"}, {"t'3"}}[rng.IntN(5)]
		}
		recs = append(recs, a)
		if rng.IntN(3) == 0 { // a correction of that minute
			c := a
			u := id("correction", i)
			c.RowID, c.Count, c.Correction = fmt.Sprintf("%x", u[:]), 3, true
			recs = append(recs, c)
		}
	}
	for part := range slices.Chunk(recs, 100) {
		s.write(&writeq.AggregateRows{Rows: part})
	}
	scope, err := access.Nodes("edge-a", "core \"1\", {x}", "unknown")
	s.ok(err)
	limit := func(tenants, trunks, nodes []string) access.Scope {
		x, err := access.Limit(tenants, trunks, nodes)
		s.ok(err)
		return x
	}
	// Each call counts once, whatever the mix of limits.
	customer := limit([]string{"customer-a"}, nil, nil)
	mixed := limit([]string{"customer \"b\", {x}"}, []string{"t1", "t'3"}, []string{"edge-a"})
	zone, err := time.LoadLocation("America/Argentina/Buenos_Aires")
	s.ok(err)
	local := time.Date(2026, 11, 10, 0, 0, 0, 0, zone)
	bounds := map[string][]time.Time{
		"minutes":        steps(day1.Time().Add(9*time.Hour), time.Minute, storage.MaxTimeSteps),
		"hours":          steps(day1.Time(), time.Hour, 48),
		"days":           steps(day1.Time(), 24*time.Hour, 2),
		"one":            {day1.Time(), day2.Add(1).Time()},
		"local days":     {local.AddDate(0, 0, -1), local, local.AddDate(0, 0, 1), local.AddDate(0, 0, 2)},
		"23 and 25 hour": {day1.Time(), day1.Time().Add(23 * time.Hour), day1.Time().Add(48 * time.Hour)},
		"without counts": steps(day1.Add(-30).Time(), time.Hour, 5),
	}
	for where, b := range bounds {
		for _, typ := range []storage.DayType{storage.TypeMinute, storage.TypeNonInvite} {
			for _, by := range [][]storage.Dimension{nil, {storage.ByNode}, {storage.BySource}, {storage.ByName}, {storage.ByNode, storage.BySource}, {storage.ByName, storage.ByNode}} {
				for i, q := range []storage.SumStep{
					{Scope: access.Everything()},
					{Scope: scope},
					{},
					{Scope: access.Everything(), Nodes: []string{"edge-b", ""}, Names: []string{"answered", "OPTIONS"}},
					{Scope: scope, Sources: []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"}},
					{Scope: scope, Nodes: []string{"edge-b"}},
					{Scope: customer},
					{Scope: mixed},
					{Scope: customer.And(mixed), Names: []string{"answered"}},
					{Scope: limit(nil, []string{"t2"}, nil)},
				} {
					q.Type, q.Bounds, q.By = typ, b, by
					what := fmt.Sprintf("%s, %s by %v, %d", where, typ, by, i)
					if len(by) > 0 {
						for _, limit := range []int{2, storage.MaxGroups} {
							got, err := s.Reader.LargestGroups(t.Context(), q, limit)
							s.ok(err)
							if want := ExpectedGroups(recs, q, limit); len(got) != len(want) || len(got) > 0 && !reflect.DeepEqual(got, want) {
								t.Fatalf("%s: groups %q, want %q", what, got, want)
							}
							q.Groups = got
							s.summed(what, q, recs)
						}
						q.Groups = nil // everything is other
					}
					s.summed(what, q, recs)
				}
			}
		}
	}
	q := storage.SumStep{Type: storage.TypeMinute, Scope: access.Everything(), Bounds: bounds["days"]}
	for name, change := range map[string]func(*storage.SumStep){
		"type":           func(q *storage.SumStep) { q.Type = storage.TypeCall },
		"no steps":       func(q *storage.SumStep) { q.Bounds = q.Bounds[:1] },
		"too many steps": func(q *storage.SumStep) { q.Bounds = steps(day1.Time(), time.Minute, storage.MaxTimeSteps+1) },
		"seconds":        func(q *storage.SumStep) { q.Bounds = steps(day1.Time(), time.Second, 2) },
		"order":          func(q *storage.SumStep) { q.Bounds = []time.Time{day2.Time(), day1.Time()} },
		"same twice":     func(q *storage.SumStep) { q.By = []storage.Dimension{storage.ByNode, storage.ByNode} },
		"dimension":      func(q *storage.SumStep) { q.By = []storage.Dimension{"name; --"} },
		"key":            func(q *storage.SumStep) { q.Groups = [][]string{{"a"}} },
	} {
		bad := q
		change(&bad)
		if _, err := s.Reader.SumAggregates(t.Context(), bad); !errors.Is(err, storage.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s.AfterDays(func() { s.drop(storage.TypeMinute, day1, storage.DropRetention) })
	if got, err := s.Reader.SumAggregates(t.Context(), q); !errors.Is(err, storage.ErrDayDropped) {
		t.Errorf("a dropped day: %v %v", got, err)
	}
	s.SlowReads(20 * ReadTimeout)
	q.Timeout = ReadTimeout / 5
	if _, err := s.Reader.SumAggregates(t.Context(), q); !errors.Is(err, storage.ErrTimeout) {
		t.Errorf("a slow one: %v", err)
	}
}

func (s *suite) summed(what string, q storage.SumStep, recs []writeq.AggregateRow) {
	s.t.Helper()
	got, err := s.Reader.SumAggregates(s.t.Context(), q)
	s.ok(err)
	if want := ExpectedSums(recs, q); !slices.Equal(got, want) {
		s.t.Fatalf("%s: %v\nwant %v", what, got, want)
	}
}

// ExpectedTransactions is the reference of Transactions, by the evaluator.
func ExpectedTransactions(recs []*writeq.NonInviteTx, q storage.SearchStep) (out []*writeq.NonInviteTx, more bool) {
	order := func(a, b *writeq.NonInviteTx) int {
		return cmp.Or(b.StartAt.Compare(a.StartAt), bytes.Compare(b.UUID[:], a.UUID[:]))
	}
	for _, r := range recs {
		if r.StartAt.Before(q.From) || !r.StartAt.Before(q.To) || !q.Scope.AllowsNode(r.Node) || !q.Query.Match(storage.TransactionValues(r)) ||
			q.Before != nil && order(r, &writeq.NonInviteTx{StartAt: q.Before.Start, UUID: q.Before.UUID}) <= 0 {
			continue
		}
		out = append(out, r)
	}
	slices.SortFunc(out, order)
	if more = len(out) > q.Limit; more {
		out = out[:q.Limit]
	}
	return out, more
}

func transactions(t *testing.T, s *suite) {
	rng := rand.New(rand.NewPCG(4, 24))
	uris := []*string{nil, ptr("sip:+1-555-0001@example.com"), ptr("sips:5550002@example.org;transport=tls"), ptr("tel:(1)5550001"), ptr("sip:Alice@example.com"), ptr("sip:alice@example.net"), ptr("sip:Bob>"), ptr("sip:example.com"), ptr("urn:service:sos")}
	addrs := []string{"192.0.2.1:5060", "192.0.2.10:5080", "198.51.100.20:5060", "[2001:db8::20]:65535"}
	var recs []*writeq.NonInviteTx
	messages := map[writeq.UUID]*callv1.CallDetail{}
	for i := range 300 {
		at := day1.Time().Add(time.Duration(rng.IntN(48*6)) * 10 * time.Minute).Add(time.Duration(rng.IntN(3)) * time.Microsecond)
		r := &writeq.NonInviteTx{
			UUID: id("transaction", i), Day: storage.DateOf(at), StartAt: at, Node: []string{"edge-a", "edge-b", "core"}[rng.IntN(3)],
			Method: []string{"REGISTER", "OPTIONS", "SUBSCRIBE"}[rng.IntN(3)], FromURI: uris[rng.IntN(len(uris))], ToURI: uris[rng.IntN(len(uris))],
			Src: netip.MustParseAddrPort(addrs[rng.IntN(len(addrs))]), Dst: netip.MustParseAddrPort(addrs[rng.IntN(len(addrs))]), Messages: 1 + rng.IntN(3),
		}
		if rng.IntN(20) == 0 {
			r.Day = day2 // stored under another day
		}
		if rng.IntN(4) > 0 {
			r.EndAt, r.FinalStatus = ptr(at.Add(30*time.Millisecond)), ptr([]int{200, 401, 404, 408}[rng.IntN(4)])
		}
		messages[r.UUID] = s.detail(r.UUID)
		b, err := s.enc.Detail(messages[r.UUID])
		s.ok(err)
		r.Detail, r.DetailDictID = b.Data, b.DictID
		switch i {
		case 0:
			r.Detail = noise(calldetail.MaxBlock + 1)
		case 1:
			r.DetailDictID = 9999
		}
		recs = append(recs, r)
		s.write(r)
	}
	plain := func(r *writeq.NonInviteTx) writeq.NonInviteTx {
		c := *r
		c.Detail, c.DetailDictID, c.StartAt = nil, 0, c.StartAt.UTC()
		return c
	}
	scope, err := access.Nodes("edge-b", "core")
	s.ok(err)
	step := func(text string) storage.SearchStep {
		q, err := query.Parse(text, query.Transactions)
		s.ok(err)
		return storage.SearchStep{Query: q, Scope: access.Everything(), From: day1.Time(), To: day2.Add(1).Time(), Limit: storage.MaxList}
	}
	check := func(what string, q storage.SearchStep) *storage.TransactionResult {
		t.Helper()
		got, err := s.Reader.Transactions(t.Context(), q)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		want, more := ExpectedTransactions(recs, q)
		if len(got.Rows) != len(want) || got.More != more {
			t.Fatalf("%s: %d, more %t; want %d, %t", what, len(got.Rows), got.More, len(want), more)
		}
		for i, w := range want {
			if !reflect.DeepEqual(got.Rows[i], plain(w)) {
				t.Fatalf("%s: %d is %+v\nwant %+v", what, i, got.Rows[i], plain(w))
			}
		}
		return got
	}
	for _, text := range append([]string{""}, querytest.Transactions...) {
		q := step(text)
		check(text, q)
		q.Scope, q.Limit = scope, 7
		q.From, q.To = q.From.Add(5*time.Hour), q.To.Add(-7*time.Hour)
		check(text+" within a scope", q)
		q.Scope = access.Scope{}
		if got := check(text+" without a scope", q); len(got.Rows) > 0 {
			t.Error("a scope that allows nothing")
		}
	}
	q, seen := step("code:none OR code:200"), 0 // page by page
	q.Limit = 9
	for {
		p := check("page", q)
		seen += len(p.Rows)
		if !p.More {
			break
		}
		last := p.Rows[len(p.Rows)-1]
		q.Before = &storage.Cursor{Start: last.StartAt, UUID: last.UUID}
	}
	all := step("code:none OR code:200")
	if want, _ := ExpectedTransactions(recs, all); seen != len(want) {
		t.Errorf("%d on the pages, want %d", seen, len(want))
	}

	for i, r := range recs[:40] {
		want := storage.StateFound
		switch i {
		case 0:
			want = storage.StateDetailTooLarge
		case 1:
			want = storage.StateDetailUnreadable
		}
		got, err := s.Reader.ReadTransaction(t.Context(), r.UUID, access.Everything())
		s.ok(err)
		if got.State != want || !reflect.DeepEqual(got.Row, plain(r)) || want == storage.StateFound && !proto.Equal(got.Detail, messages[r.UUID]) || (got.Version != "") != (i == 1) {
			t.Errorf("transaction %d: %+v", i, got)
		}
		got, err = s.Reader.ReadTransaction(t.Context(), r.UUID, scope)
		s.ok(err)
		if hidden := r.Node == "edge-a"; hidden && !reflect.DeepEqual(got, &storage.StoredTransaction{State: storage.StateNotFound}) || !hidden && got.State != want {
			t.Errorf("transaction %d of %s within a scope: %+v", i, r.Node, got)
		}
	}
	if got, err := s.Reader.ReadTransaction(t.Context(), id("unknown", 1), access.Everything()); err != nil || got.State != storage.StateNotFound {
		t.Errorf("unknown: %+v %v", got, err)
	}
	if _, err := s.Reader.Transactions(t.Context(), s.step("")); !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("a query of calls: %v", err)
	}
	s.AfterDays(func() { s.drop(storage.TypeNonInviteTx, day1, storage.DropRetention) })
	if got, err := s.Reader.Transactions(t.Context(), step("")); !errors.Is(err, storage.ErrDayDropped) {
		t.Errorf("a dropped day: %v %v", got, err)
	}
}
