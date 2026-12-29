// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// memory is a storage of statistics and calls.
type memory struct {
	rows  []writeq.QualityRow
	calls []writeq.CallRecord
	days  []storage.Day
	seen  map[writeq.UUID]bool
}

func (m *memory) push(r writeq.Record) {
	if m.seen == nil {
		m.seen = map[writeq.UUID]bool{}
	}
	for _, x := range r.(*writeq.QualityRows).Rows {
		if m.seen[x.ID] {
			panic("an identifier is used twice")
		}
		m.seen[x.ID] = true
		m.rows = append(m.rows, x)
	}
}

func (m *memory) ReadQuality(_ context.Context, q storage.QualityRange, fn func(*writeq.QualityRow) error) error {
	if err := q.Validate(); err != nil {
		return err
	}
	filters := q.Filters()
	for i := range m.rows {
		r := &m.rows[i]
		of := map[string]string{"scope": r.Scope, "node_id": r.Node, "trunk": r.Trunk, "destination": r.Destination, "tenant": r.Tenant}
		if r.Quarter != q.Quarters || r.At.Before(q.From) || !r.At.Before(q.To) || slices.ContainsFunc(filters, func(f storage.QualityFilter) bool { return !f.Has(of[f.Column]) }) {
			continue
		}
		if err := fn(r); err != nil {
			return err
		}
	}
	return nil
}

func (m *memory) QualityNames(ctx context.Context, q storage.QualityRange, of storage.QualityName) (out []string, err error) {
	err = m.ReadQuality(ctx, q, func(r *writeq.QualityRow) error {
		out = append(out, map[storage.QualityName]string{storage.NameNode: r.Node, storage.NameTrunk: r.Trunk, storage.NameDestination: r.Destination, storage.NameTenant: r.Tenant}[of])
		return nil
	})
	slices.Sort(out)
	return slices.Compact(out), err
}

func (m *memory) ListCalls(_ context.Context, q storage.CallRange) (*storage.CallPage, error) {
	p := &storage.CallPage{}
	for _, r := range m.calls {
		if !r.FirstAt.Before(q.From) && r.FirstAt.Before(q.To) {
			p.Rows = append(p.Rows, r)
		}
	}
	return p, nil
}

func (m *memory) Days(context.Context) ([]storage.Day, error) { return m.days, nil }

type rig struct {
	*Collector
	*memory
	clk *clock.Fake
	reg *metrics.Registry
}

func newRig(t *testing.T, at time.Time, limit int) *rig {
	t.Helper()
	r := &rig{memory: &memory{}, clk: clock.NewFake(at)}
	r.restart(limit)
	return r
}

// restart is a new collector over what was stored.
func (r *rig) restart(limit int) {
	r.reg = metrics.New()
	r.Collector = NewCollector(Options{Push: r.push, Limit: limit, Clock: r.clk, Metrics: r.reg})
}

// pass lets time go by as Run does.
func (r *rig) pass(d time.Duration) {
	for ; d > 0; d -= FlushEvery {
		r.clk.Advance(min(d, FlushEvery))
		r.Flush(r.clk.Now())
	}
}

func (r *rig) sum(t *testing.T, quarters bool, pending bool) map[Key]*Values {
	t.Helper()
	from, to := noon.Add(-48*time.Hour), noon.Add(48*time.Hour)
	tab, err := sums(t.Context(), r, quarters, from, to, 100*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	out := map[Key]*Values{}
	add := func(k Key, v *Values) {
		if out[k] == nil {
			out[k] = &Values{}
		}
		out[k].Add(v)
	}
	for _, values := range tab {
		for k, v := range values {
			add(k, v)
		}
	}
	if pending {
		r.Pending(quarters, from, to, func(_ time.Time, k Key, v *Values) { add(k, v) })
	}
	return out
}

func through(in, out, destination string) change {
	set := func(p **string, s string) {
		if s != "" {
			*p = &s
		}
	}
	return func(r *writeq.CallRecord) { set(&r.Trunk, in); set(&r.TrunkOut, out); set(&r.Destination, destination) }
}

func from(node string, at time.Time) change {
	return func(r *writeq.CallRecord) { r.CountNode, r.FirstAt, r.Day = &node, at, writeq.DateOf(at) }
}

func calls(m map[Key]*Values, k Key) int64 {
	if m[k] == nil {
		return 0
	}
	return m[k].Counts[Calls]
}

// Requirements: 006/FR-019, 006/FR-022
func TestEveryScope(t *testing.T) {
	r := newRig(t, noon, 0)
	for _, c := range []*writeq.CallRecord{
		call(through("a", "b", "mobile")), call(through("a", "a", "")), call(through("", "b", "mobile"), from("edge-b", noon)), call(),
	} {
		r.Call(c)
	}
	r.pass(2 * time.Minute)
	for _, quarters := range []bool{false, true} {
		got := r.sum(t, quarters, true)
		for k, n := range map[Key]int64{
			{Scope: "total"}: 4, {Scope: "node", Node: "edge-a"}: 3, {Scope: "node", Node: "edge-b"}: 1,
			{Scope: "trunk", Trunk: "a"}: 2, {Scope: "trunk", Trunk: "b"}: 2, {Scope: "trunk", Trunk: None}: 1,
			{Scope: "node_trunk", Node: "edge-a", Trunk: "a"}: 2, {Scope: "node_trunk", Node: "edge-a", Trunk: "b"}: 1,
			{Scope: "node_trunk", Node: "edge-b", Trunk: "b"}: 1, {Scope: "node_trunk", Node: "edge-a", Trunk: None}: 1,
			{Scope: "destination", Destination: "mobile"}: 2, {Scope: "destination", Destination: None}: 2,
			{Scope: "node_destination", Node: "edge-a", Destination: "mobile"}: 1, {Scope: "node_destination", Node: "edge-b", Destination: "mobile"}: 1,
			{Scope: "node_destination", Node: "edge-a", Destination: None}: 2,
		} {
			if calls(got, k) != n {
				t.Errorf("quarters %v: %+v has %d calls, want %d", quarters, k, calls(got, k), n)
			}
			delete(got, k)
		}
		for k := range got {
			t.Errorf("%+v is not expected", k)
		}
	}
}

// Requirements: 006/FR-019
func TestOverTheLimit(t *testing.T) {
	r := newRig(t, noon, 10)
	told := 0
	r.o.Folded = func(n, limit int) { told = max(told, n) }
	for i := range 40 {
		name := string(rune('a' + i%20))
		r.Call(call(through(name, "", name), from([]string{"n1", "n2"}[i%2], noon)))
	}
	r.pass(2 * time.Minute)
	sum := map[string]int64{}
	for k, v := range r.sum(t, false, true) {
		sum[k.Scope] += v.Counts[Calls]
		if k.Node == Other {
			t.Errorf("%+v joins the calls of several nodes", k)
		}
	}
	for _, s := range []string{"total", "node", "trunk", "node_trunk", "destination", "node_destination"} {
		if sum[s] != 40 {
			t.Errorf("%s has %d calls of 40", s, sum[s])
		}
	}
	if told < 10 || r.reg.Counter("collector_quality_folded_total").Value() == 0 {
		t.Errorf("nobody was told of what was folded: %d", told)
	}
	if n := len(r.rows); n > 20 {
		t.Errorf("%d rows for a limit of 10", n)
	}
}

// Requirements: 006/FR-019, 006/FR-020
func TestRowsOfAnHour(t *testing.T) {
	r := newRig(t, noon, 0)
	r.pass(20 * time.Minute)
	minutes, quarters := 0, 0
	for _, x := range r.rows {
		v, err := Decode(x.Values)
		if err != nil || x.QualityKey != total || x.Correction || v.HasCalls() {
			t.Fatalf("%+v, %v", x, err)
		}
		if x.Quarter {
			quarters++
			if v.Observed != 900_000 {
				t.Errorf("the quarter was observed for %d ms", v.Observed)
			}
		} else if minutes++; v.Observed != 60_000 {
			t.Errorf("the minute was observed for %d ms", v.Observed)
		}
	}
	if minutes != 19 || quarters != 1 {
		t.Fatalf("%d minutes and %d quarters without a call", minutes, quarters)
	}
	// Late calls are differences, written once with the next quarter. Until
	// then only Pending has them.
	n := len(r.rows)
	for i := range 5 {
		r.Call(call(from("edge-a", noon.Add(time.Duration(i)*time.Second))))
	}
	r.pass(5 * time.Minute)
	if late := slices.ContainsFunc(r.rows[n:], func(x writeq.QualityRow) bool { return x.Correction }); late {
		t.Error("a difference was written before the quarter")
	}
	if got := calls(r.sum(t, false, true), total); got != 5 {
		t.Errorf("%d calls of 5 meanwhile", got)
	}
	r.pass(6 * time.Minute)
	for _, quarters := range []bool{false, true} {
		if got := calls(r.sum(t, quarters, false), total); got != 5 {
			t.Errorf("quarters %v: %d calls of 5 are stored", quarters, got)
		}
	}
	fixes := 0
	for _, x := range r.rows {
		if x.Correction {
			fixes++
		}
	}
	if fixes != 12 { // 6 scopes in 2 resolutions
		t.Errorf("%d rows of difference", fixes)
	}
}

// Requirements: 006/FR-020
func TestQuartersAreCompletedAfterAStopWithoutWarning(t *testing.T) {
	r := newRig(t, noon, 0)
	r.pass(time.Hour)
	r.Call(call(from("edge-a", r.clk.Now()), through("a", "", "")))
	r.pass(7 * time.Minute)
	r.Moved(nil, &Presence{Node: "edge-a", TrunkIn: "a"})
	r.pass(2 * time.Minute)
	if got := calls(r.sum(t, true, false), total); got != 0 {
		t.Fatalf("the quarter in progress is stored: %d", got)
	}
	r.clk.Advance(3 * time.Minute)
	for i := range 3 {
		r.restart(0)
		r.Hold()
		r.Flush(r.clk.Now())
		added, err := r.Complete(t.Context(), r)
		if err != nil || (added > 0) != (i == 0) {
			t.Fatalf("start %d added %d rows: %v", i, added, err)
		}
		m, q := r.sum(t, false, false), r.sum(t, true, false)
		for k, v := range m {
			if q[k] == nil || q[k].Counts != v.Counts || q[k].Concurrency != v.Concurrency {
				t.Fatalf("start %d: %+v has %+v by minute and %+v by quarter", i, k, v, q[k])
			}
		}
		r.clk.Advance(time.Second)
	}
	r.pass(20 * time.Minute)
	if got := calls(r.sum(t, true, false), total); got != 1 {
		t.Errorf("%d calls of 1", got)
	}
}

// Requirements: 006/FR-020
func TestRecompute(t *testing.T) {
	r := newRig(t, noon, 0)
	rnd := rand.New(rand.NewPCG(7, 8))
	for i := range 300 {
		c := call(from([]string{"n1", "n2"}[rnd.IntN(2)], noon.Add(time.Duration(rnd.IntN(7200))*time.Second)), through([]string{"", "a", "b"}[rnd.IntN(3)], "", ""), ended([]int{0, 486, 503}[rnd.IntN(3)], rnd.IntN(2) == 0))
		r.calls = append(r.calls, *c)
		if i%10 != 0 { // some were lost with a stop
			r.Call(c)
		}
	}
	r.FlushAll(r.clk.Now())
	day, rule := storage.DateOf(noon), storage.DayRule{}
	run := func(dry bool) (sum Recomputed, err error) {
		for part := 0; ; {
			x, err := r.Recompute(t.Context(), r, rule, day, part, dry)
			sum.Calls += x.Calls
			sum.Rows += x.Rows
			if part = x.Next; err != nil || part == 0 {
				return sum, err
			}
		}
	}
	if _, err := run(false); err != ErrNotComplete {
		t.Errorf("a day in progress: %v", err)
	}
	r.clk.Advance(48 * time.Hour)
	if _, err := run(false); err != ErrNoCalls {
		t.Errorf("a day without calls: %v", err)
	}
	for _, typ := range []storage.DayType{storage.TypeCall, storage.TypeMinute, storage.TypeQualityMinute} {
		r.days = append(r.days, storage.Day{Type: typ, Day: day, State: storage.DayPrepared})
	}
	n := len(r.rows)
	would, err := run(true)
	if err != nil || would.Calls != 300 || would.Rows == 0 || len(r.rows) != n {
		t.Fatalf("dry: %+v, %v, %d rows", would, err, len(r.rows)-n)
	}
	if did, err := run(false); err != nil || did != would {
		t.Fatalf("%+v, %v; the dry run said %+v", did, err, would)
	}
	for _, quarters := range []bool{false, true} {
		if got := calls(r.sum(t, quarters, false), total); got != 300 {
			t.Errorf("quarters %v: %d calls of 300", quarters, got)
		}
	}
	r.clk.Advance(time.Second)
	if again, err := run(false); err != nil || again.Rows != 0 {
		t.Errorf("the second time: %+v, %v", again, err)
	}
	// Calls that are not there any more are taken away.
	r.calls = r.calls[:100]
	if _, err := run(false); err != nil {
		t.Fatal(err)
	}
	if got := calls(r.sum(t, true, false), total); got != 100 {
		t.Errorf("%d calls of 100", got)
	}
}

// Rows of the same time are together in an index, and rows that differ in
// anything have another identifier.
//
// Requirements: 006/FR-020
func TestRowIdentifiers(t *testing.T) {
	at := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC).Unix()
	k := Key{Scope: writeq.ScopeTrunk, Trunk: "carrier-a"}
	a, later := newRow(1, at, false, false, k, &Values{}), newRow(1, at+60, false, false, k, &Values{})
	if a.ID != newRow(1, at, false, false, k, &Values{}).ID {
		t.Error("the same row has two identifiers")
	}
	seen := map[writeq.UUID]bool{a.ID: true}
	for _, r := range []writeq.QualityRow{
		newRow(2, at, false, false, k, &Values{}), newRow(1, at, true, false, k, &Values{}), newRow(1, at, false, true, k, &Values{}),
		newRow(1, at, false, false, Key{Scope: writeq.ScopeTrunk, Trunk: "carrier-b"}, &Values{}),
	} {
		if seen[r.ID] || !bytes.Equal(r.ID[:4], a.ID[:4]) || bytes.Compare(r.ID[:], later.ID[:]) >= 0 {
			t.Errorf("%x beside %x, before %x", r.ID, a.ID, later.ID)
		}
		seen[r.ID] = true
	}
}

type watcher struct{ said []string }

func (w *watcher) Ended(r *writeq.CallRecord, v *Values) {
	w.said = append(w.said, fmt.Sprintf("ended %s %d", r.CallID, v.Counts[Calls]))
}

func (w *watcher) Moved(before, after *Presence) {
	name := func(p *Presence) string {
		if p == nil {
			return "-"
		}
		return p.TrunkIn + "/" + p.Destination
	}
	w.said = append(w.said, name(before)+" > "+name(after))
}

// Several can be told, each one from when it subscribes, and then it gets the
// calls that are in progress. Without anybody, a call that moves between known
// places costs no memory.
//
// Requirements: 009/FR-001, 009/FR-027
func TestObservers(t *testing.T) {
	c := NewCollector(Options{Push: func(writeq.Record) {}, Clock: clock.NewFake(time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC))})
	a, b := &Presence{Node: "n", TrunkIn: "a"}, &Presence{Node: "n", TrunkIn: "a", Destination: "mobile"}
	c.Moved(nil, a)
	c.Moved(nil, a)
	c.Moved(a, b)
	if n := testing.AllocsPerRun(1000, func() { c.Moved(a, b); c.Moved(b, a) }); n > 4 { // those of the places, as before
		t.Errorf("%v allocations without anybody", n)
	}
	first, second := &watcher{}, &watcher{}
	var had map[Presence]int
	c.Subscribe(first, func(calls map[Presence]int) { had = maps.Clone(calls) })
	if len(had) != 2 || had[*a] != 1 || had[*b] != 1 {
		t.Errorf("in progress: %v", had)
	}
	c.Moved(b, nil)
	cancel := c.Subscribe(second, nil)
	c.Call(&writeq.CallRecord{CallID: "x"})
	cancel()
	cancel()
	c.Moved(a, nil)
	if want := []string{"a/mobile > -", "ended x 1", "a/ > -"}; !slices.Equal(first.said, want) {
		t.Errorf("%q", first.said)
	}
	if want := []string{"ended x 1"}; !slices.Equal(second.said, want) {
		t.Errorf("%q", second.said)
	}
	c.Present(func(calls map[Presence]int) {
		if len(calls) != 0 {
			t.Errorf("left: %v", calls)
		}
	})
}
