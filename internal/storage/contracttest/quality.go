// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func column(r *writeq.QualityRow, name string) string {
	return map[string]string{"scope": r.Scope, "node_id": r.Node, "trunk": r.Trunk, "destination": r.Destination, "tenant": r.Tenant}[name]
}

// qualityRows: what is written is read, by scope, name and node, once however
// often it is written.
func qualityRows(t *testing.T, s *suite) {
	at := day1.Time().Add(10 * time.Hour)
	var recs []writeq.Record
	rows := map[writeq.UUID]writeq.QualityRow{}
	for i, k := range []writeq.QualityKey{
		{Scope: writeq.ScopeTotal},
		{Scope: writeq.ScopeNode, Node: "edge-a"},
		{Scope: writeq.ScopeNode, Node: "edge-b"},
		{Scope: writeq.ScopeTrunk, Trunk: "a"},
		{Scope: writeq.ScopeTrunk, Trunk: "B's \"b\", %"},
		{Scope: writeq.ScopeTrunk, Trunk: "none"},
		{Scope: writeq.ScopeNodeTrunk, Node: "edge-a", Trunk: "a"},
		{Scope: writeq.ScopeNodeTrunk, Node: "edge-b", Trunk: "c"},
		{Scope: writeq.ScopeDestination, Destination: "mobile"},
		{Scope: writeq.ScopeNodeDestination, Node: "edge-a", Destination: "none"},
		{Scope: writeq.ScopeTotal, Tenant: "customer-a"},
		{Scope: writeq.ScopeTotal, Tenant: "customer b's \"x\""},
		{Scope: writeq.ScopeNode, Node: "edge-a", Tenant: "customer-a"},
		{Scope: writeq.ScopeTrunk, Trunk: "a", Tenant: "customer-a"},
		{Scope: writeq.ScopeTrunk, Trunk: "c", Tenant: "customer b's \"x\""},
		{Scope: writeq.ScopeDestination, Destination: "mobile", Tenant: "customer-a"},
	} {
		for j, quarter := range []bool{false, true} {
			for n := range 2 {
				x := writeq.QualityRow{QualityKey: k, ID: id("quality", 100*i+10*j+n), At: at.Add(time.Duration(n) * 24 * time.Hour), Quarter: quarter, Correction: n == 1, Values: []byte{1, byte(i), 0, 255}}
				rows[x.ID] = x
				recs = append(recs, &writeq.QualityRows{Rows: []writeq.QualityRow{x}})
			}
		}
	}
	s.write(recs...)
	s.write(recs[:5]...)
	read := func(q storage.QualityRange) (out []writeq.QualityRow) {
		t.Helper()
		s.ok(s.Reader.ReadQuality(t.Context(), q, func(r *writeq.QualityRow) error {
			x := *r
			x.Values = bytes.Clone(r.Values)
			out = append(out, x)
			return nil
		}))
		slices.SortFunc(out, compareQuality)
		return out
	}
	everything := access.Everything()
	limited, err := access.Nodes("edge-a")
	s.ok(err)
	customer, err := access.Limit([]string{"customer-a"}, []string{"c"}, nil)
	s.ok(err)
	both := customer.And(limited)
	a, of := []string{"customer-a"}, func(q *storage.QualityRange) storage.QualityName {
		switch {
		case q.ByTenant:
			return storage.NameTenant
		case strings.Contains(q.Scope, writeq.ScopeTrunk):
			return storage.NameTrunk
		case strings.Contains(q.Scope, writeq.ScopeDestination):
			return storage.NameDestination
		}
		return storage.NameNode
	}
	for name, q := range map[string]storage.QualityRange{
		"all": {}, "quarters": {Quarters: true}, "one day": {To: day2.Time()}, "one minute": {From: at, To: at.Add(time.Minute)}, "the end is not in it": {To: at},
		"total": {Scope: writeq.ScopeTotal}, "trunks": {Scope: writeq.ScopeTrunk}, "two trunks": {Scope: writeq.ScopeTrunk, Trunks: []string{"a", "B's \"b\", %", "x"}},
		"trunk of a node": {Scope: writeq.ScopeNodeTrunk, Nodes: []string{"edge-b"}}, "destination": {Scope: writeq.ScopeDestination, Destinations: []string{"mobile"}},
		"limited": {Scope: writeq.ScopeNode, Access: limited, Nodes: []string{"edge-a"}}, "limited, destinations": {Scope: writeq.ScopeNodeDestination, Access: limited, Nodes: []string{"edge-a"}, Quarters: true},
		"a tenant": {Scope: writeq.ScopeTotal, Tenants: a}, "all tenants": {Scope: writeq.ScopeTotal, ByTenant: true}, "trunks of all tenants": {Scope: writeq.ScopeTrunk, ByTenant: true, Trunks: []string{"c", "a"}},
		"limited to a tenant": {Scope: writeq.ScopeTotal, Tenants: a, Access: customer, Quarters: true}, "a node of a tenant": {Scope: writeq.ScopeNode, Tenants: a, Nodes: []string{"edge-a"}, Access: both},
		"limited to a trunk": {Scope: writeq.ScopeTrunk, Trunks: []string{"c"}, Access: customer}, "destinations of a tenant": {Scope: writeq.ScopeDestination, Tenants: a, Access: customer},
	} {
		if q.From.IsZero() {
			q.From = day1.Time()
		}
		if q.To.IsZero() {
			q.To = day2.Add(1).Time()
		}
		if reflect.DeepEqual(q.Access, access.Scope{}) {
			q.Access = everything
		}
		var want []writeq.QualityRow
		var names []string
		for _, x := range rows {
			any := func(l []string, v string) bool { return len(l) == 0 || slices.Contains(l, v) }
			if x.Quarter != q.Quarters || x.At.Before(q.From) || !x.At.Before(q.To) || q.Scope != "" && x.Scope != q.Scope ||
				!any(q.Nodes, x.Node) || !any(q.Trunks, x.Trunk) || !any(q.Destinations, x.Destination) ||
				!any(q.Tenants, x.Tenant) || q.Scope != "" && len(q.Tenants) == 0 && (x.Tenant != "") != q.ByTenant {
				continue
			}
			want = append(want, x)
			names = append(names, column(&x, string(of(&q))))
		}
		slices.SortFunc(want, compareQuality)
		got := read(q)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %d rows, want %d\n%v\n%v", name, len(got), len(want), got, want)
		}
		slices.Sort(names)
		if found, err := s.Reader.QualityNames(t.Context(), q, of(&q)); err != nil || !slices.Equal(found, slices.Compact(names)) {
			t.Errorf("%s: names %q, want %q: %v", name, found, slices.Compact(names), err)
		}
	}
	for name, q := range map[string]storage.QualityRange{
		"limited to a node, the total": {From: at, To: at.Add(1), Scope: writeq.ScopeTotal, Access: limited}, "limited to a node, all": {From: at, To: at.Add(1), Access: limited},
		"limited to a node, trunks": {From: at, To: at.Add(1), Scope: writeq.ScopeTrunk, Access: limited}, "empty": {From: at, To: at, Access: everything},
		"limited to a node, without it": {From: at, To: at.Add(1), Scope: writeq.ScopeNode, Access: limited}, "limited, another node": {From: at, To: at.Add(1), Scope: writeq.ScopeNode, Access: limited, Nodes: []string{"edge-a", "edge-b"}},
		"limited to a tenant, the total": {From: at, To: at.Add(1), Scope: writeq.ScopeTotal, Access: customer}, "another tenant": {From: at, To: at.Add(1), Scope: writeq.ScopeTotal, Access: customer, Tenants: []string{"customer-b"}},
		"any tenant": {From: at, To: at.Add(1), Scope: writeq.ScopeTotal, Access: customer, ByTenant: true}, "no tenant": {From: at, To: at.Add(1), Scope: writeq.ScopeTotal, Access: customer, Tenants: []string{""}},
		"a trunk that the rows do not have": {From: at, To: at.Add(1), Scope: writeq.ScopeNode, Access: customer, Trunks: []string{"c"}}, "only one of two limits": {From: at, To: at.Add(1), Scope: writeq.ScopeTotal, Access: both, Tenants: a},
		"nothing": {From: at, To: at.Add(1), Scope: writeq.ScopeTotal, Tenants: a}, "all of a tenant": {From: at, To: at.Add(1), Access: everything, Tenants: a},
	} {
		if err := s.Reader.ReadQuality(t.Context(), q, func(*writeq.QualityRow) error { return nil }); !errors.Is(err, storage.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	stop := errors.New("stop")
	if err := s.Reader.ReadQuality(t.Context(), storage.QualityRange{From: day1.Time(), To: day2.Time(), Access: everything}, func(*writeq.QualityRow) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("an error of the function gives %v", err)
	}
}

func compareQuality(a, b writeq.QualityRow) int {
	if c := a.At.Compare(b.At); c != 0 {
		return c
	}
	for _, name := range []string{"scope", "node_id", "trunk", "destination", "tenant"} {
		if c := bytes.Compare([]byte(column(&a, name)), []byte(column(&b, name))); c != 0 {
			return c
		}
	}
	return 0
}

// countedIn tells whether a call belongs to a combination, looking at one call
// at a time.
func countedIn(k quality.Key, r *writeq.CallRecord) bool {
	is := func(p *string, name string) bool { return p != nil && *p == name }
	trunk := func() bool {
		return is(r.Trunk, k.Trunk) || is(r.TrunkOut, k.Trunk) || k.Trunk == quality.None && r.Trunk == nil && r.TrunkOut == nil
	}
	destination := func() bool {
		return is(r.Destination, k.Destination) || k.Destination == quality.None && r.Destination == nil
	}
	switch k.Scope {
	case writeq.ScopeTotal:
		return true
	case writeq.ScopeNode:
		return is(r.CountNode, k.Node)
	case writeq.ScopeTrunk:
		return trunk()
	case writeq.ScopeNodeTrunk:
		return is(r.CountNode, k.Node) && trunk()
	case writeq.ScopeDestination:
		return destination()
	}
	return is(r.CountNode, k.Node) && destination()
}

// randomCall is a call with any result.
func (s *suite) randomCall(rnd *rand.Rand, n int, start time.Time) *writeq.CallRecord {
	r := s.call(n, storage.DateOf(start), start)
	maybe := func(l ...string) *string {
		if x := l[rnd.IntN(len(l))]; x != "" {
			return &x
		}
		return nil
	}
	r.Trunk, r.TrunkOut, r.Destination = maybe("", "a", "b"), maybe("", "b", "c"), maybe("", "mobile")
	r.CountNode = ptr([]string{"edge-a", "edge-b"}[rnd.IntN(2)])
	r.Nodes = []string{*r.CountNode}
	r.Partial = rnd.IntN(20) == 0
	if rnd.IntN(3) > 0 {
		r.SetupMS = ptr(rnd.Int64N(12_000))
	}
	switch status := []int{0, 200, 200, 200, 302, 404, 408, 480, 486, 487, 503}[rnd.IntN(11)]; status {
	case 0:
	case 200:
		r.FinalStatus, r.AnswerAt, r.DurationMS = &status, ptr(start.Add(time.Second)), ptr(rnd.Int64N(600_000))
		r.MediaClass = maybe("", writeq.MediaBoth, writeq.MediaOneWay, writeq.MediaNone)
		r.MOSx100 = ptr(100 + rnd.IntN(350))
		r.RTPFwd = &writeq.RTPTotals{Packets: uint64(1 + rnd.IntN(9000)), Lost: uint64(rnd.IntN(50)), JitterUS: ptr(rnd.Int64N(60_000))}
	default:
		r.FinalStatus = &status
	}
	for range rnd.IntN(3) {
		f := writeq.Finding{Rule: []string{"media.loss", "sip.pdd"}[rnd.IntN(2)], Severity: writeq.Severity(1 + rnd.IntN(4))}
		if rnd.IntN(4) == 0 {
			f.SuppressedBy = "s1"
		}
		r.Findings = append(r.Findings, f)
	}
	return r
}

// qualityWeek is a week of calls with stops, and one without warning: after
// computing them again, all statistics are a direct sum of the calls.
func qualityWeek(t *testing.T, s *suite) {
	rnd := rand.New(rand.NewPCG(20, 26))
	days := make([]storage.Date, 7)
	for i := range days {
		days[i] = day1.Add(i - 6)
	}
	s.ok(s.Maintainer.Prepare(t.Context(), days...))
	clk := clock.NewFake(days[0].Time().Add(9 * time.Hour))
	var batch []writeq.Record
	flush := func() {
		if len(batch) > 0 {
			s.write(batch...)
			batch = nil
		}
	}
	push := func(r writeq.Record) {
		if batch = append(batch, r); len(batch) >= 100 {
			flush()
		}
	}
	start := func() *quality.Collector {
		c := quality.NewCollector(quality.Options{Push: push, Limit: 5000, Clock: clk})
		c.Hold()
		_, err := c.Complete(t.Context(), s.Reader)
		s.ok(err)
		return c
	}
	type active struct {
		r   *writeq.CallRecord
		end time.Time
		at  *quality.Presence
	}
	var calls []*writeq.CallRecord
	c := start()
	for i, d := range days {
		clk.AdvanceTo(d.Time().Add(9 * time.Hour))
		c.Flush(clk.Now())
		var now []active
		for step := range 900 { // 75 minutes
			clk.Advance(quality.FlushEvery)
			if rnd.IntN(4) == 0 {
				r := s.randomCall(rnd, 10_000+len(calls)+len(now), clk.Now())
				r.UUID = id("week", 1000*i+step)
				x := active{r: r, end: clk.Now().Add(time.Duration(rnd.IntN(900)) * time.Second), at: &quality.Presence{Node: *r.CountNode}}
				if r.Trunk != nil {
					x.at.TrunkIn = *r.Trunk
				}
				c.Moved(nil, x.at)
				now = append(now, x)
			}
			now = slices.DeleteFunc(now, func(x active) bool {
				if clk.Now().Before(x.end) {
					return false
				}
				push(x.r)
				c.Call(x.r)
				c.Moved(x.at, nil)
				calls = append(calls, x.r)
				return true
			})
			c.Flush(clk.Now())
			if step == 400 && i%2 == 1 { // a stop; the calls in progress end with it
				if i == 3 { // without warning: they are lost
					now = nil
				} else {
					for _, x := range now {
						push(x.r)
						c.Call(x.r)
						calls = append(calls, x.r)
					}
					now = nil
					c.FlushAll(clk.Now())
				}
				flush()
				clk.Advance(time.Minute)
				c = start()
			}
		}
		for _, x := range now {
			push(x.r)
			c.Call(x.r)
			c.Moved(x.at, nil)
			calls = append(calls, x.r)
		}
	}
	c.FlushAll(clk.Now())
	flush()

	from, to := days[0].Time(), days[6].Add(1).Time()
	read := func(quarters bool) map[quality.Key]*quality.Values {
		t.Helper()
		out := map[quality.Key]*quality.Values{}
		s.ok(s.Reader.ReadQuality(t.Context(), storage.QualityRange{Quarters: quarters, From: from, To: to, Access: access.Everything()}, func(r *writeq.QualityRow) error {
			v, err := quality.Decode(r.Values)
			if err != nil {
				return err
			}
			if out[r.QualityKey] == nil {
				out[r.QualityKey] = &quality.Values{}
			}
			out[r.QualityKey].Add(v)
			return nil
		}))
		return out
	}
	total := quality.Key{Scope: writeq.ScopeTotal}
	before := read(true)[total]
	if n := before.Counts[quality.Calls]; n == 0 || n >= int64(len(calls)) {
		t.Errorf("%d calls of %d after a stop without warning", n, len(calls))
	}
	clk.Advance(72 * time.Hour)
	recompute := func() (rows int) {
		t.Helper()
		for _, d := range days {
			for part := 0; ; {
				x, err := c.Recompute(t.Context(), s.Reader, storage.DayRule{}, d, part, false)
				s.ok(err)
				rows += x.Rows
				if part = x.Next; part == 0 {
					break
				}
			}
			flush()
		}
		return rows
	}
	if n := recompute(); n == 0 {
		t.Error("nothing was missing")
	}
	minutes, quarters := read(false), read(true)
	for _, got := range []map[quality.Key]*quality.Values{minutes, quarters} {
		if len(got) != 1+2+4+8+2+4 {
			t.Errorf("%d combinations", len(got))
		}
		for k, v := range got {
			want := &quality.Values{Concurrency: v.Concurrency}
			for _, r := range calls {
				if countedIn(k, r) {
					want.Add(quality.Of(r))
				}
			}
			if !bytes.Equal(v.Encode(), want.Encode()) {
				t.Errorf("%+v is %+v, the calls say %+v", k, v, want)
			}
		}
	}
	for k, v := range minutes {
		if q := quarters[k]; q == nil || q.Concurrency != v.Concurrency {
			t.Errorf("%+v: the calls in progress are %+v by minute and %+v by quarter", k, v.Concurrency, q)
		}
	}
	if quarters[total].Concurrency != before.Concurrency {
		t.Error("computing again changed the calls in progress")
	}
	clk.Advance(time.Second)
	if n := recompute(); n != 0 {
		t.Errorf("the second time writes %d rows", n)
	}
	s.drop(storage.TypeCall, days[0], storage.DropRetention)
	if _, err := c.Recompute(t.Context(), s.Reader, storage.DayRule{}, days[0], 0, false); !errors.Is(err, quality.ErrNoCalls) {
		t.Errorf("a day whose calls expired: %v", err)
	}
}
