// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func of(tenant, other string) change {
	return func(r *writeq.CallRecord) {
		if tenant != "" {
			r.Tenant = &tenant
		}
		if other != "" {
			r.TenantOut = &other
		}
	}
}

func limitedTo(t *testing.T, tenants, trunks, nodes []string) *access.Identity {
	t.Helper()
	s, err := access.Limit(tenants, trunks, nodes)
	if err != nil {
		t.Fatal(err)
	}
	return &access.Identity{Scope: s}
}

// Requirements: 008/FR-021
func TestTenantKeys(t *testing.T) {
	for name, c := range map[string]struct {
		call *writeq.CallRecord
		want []Key
	}{
		"none": {call(through("a", "b", "mobile")), nil},
		"one, between its trunks": {call(through("a", "a2", "mobile"), of("x", "")), []Key{
			{Scope: "total", Tenant: "x"}, {Scope: "node", Node: "edge-a", Tenant: "x"}, {Scope: "trunk", Trunk: "a", Tenant: "x"}, {Scope: "trunk", Trunk: "a2", Tenant: "x"}, {Scope: "destination", Destination: "mobile", Tenant: "x"},
		}},
		"one, without a trunk": {call(of("x", "")), []Key{
			{Scope: "total", Tenant: "x"}, {Scope: "node", Node: "edge-a", Tenant: "x"}, {Scope: "trunk", Trunk: None, Tenant: "x"}, {Scope: "destination", Destination: None, Tenant: "x"},
		}},
		"two, each with its trunk": {call(through("a", "b", "mobile"), of("x", "y")), []Key{
			{Scope: "total", Tenant: "x"},
			{Scope: "node", Node: "edge-a", Tenant: "x"},
			{Scope: "trunk", Trunk: "a", Tenant: "x"},
			{Scope: "destination", Destination: "mobile", Tenant: "x"},
			{Scope: "total", Tenant: "y"},
			{Scope: "node", Node: "edge-a", Tenant: "y"},
			{Scope: "trunk", Trunk: "b", Tenant: "y"},
			{Scope: "destination", Destination: "mobile", Tenant: "y"},
		}},
	} {
		var got []Key
		for _, k := range Keys(c.call) {
			if k.Tenant != "" {
				got = append(got, k)
			}
		}
		slices.SortFunc(got, compareKeys)
		slices.SortFunc(c.want, compareKeys)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

// Each limit reads the calls that it allows. When no call can be in two of
// its names, the numbers are those of the calls, one by one.
//
// Requirements: 008/FR-009, 008/FR-021
func TestViewsByTenant(t *testing.T) {
	v := newViewer(t, noon)
	v.doc = &definitions.Document{
		Trunks:  []definitions.Trunk{{Name: "a"}, {Name: "a2"}, {Name: "b"}, {Name: "c"}},
		Tenants: []definitions.Tenant{{Name: "x", Label: "Customer X", Trunks: []string{"a", "a2"}}, {Name: "y", Trunks: []string{"b"}}, {Name: "z", Nodes: []string{"n3"}}},
	}
	set := definitions.Compile(v.doc)
	rnd := rand.New(rand.NewPCG(8, 21))
	pick := func(l ...string) string { return l[rnd.IntN(len(l))] }
	var all []*writeq.CallRecord
	for range 400 {
		node, in, out := pick("n1", "n2", "n3"), pick("", "a", "a2", "b", "c"), pick("", "a", "b", "c")
		tenant, other := set.TenantsOf(in, out, node)
		c := call(from(node, noon.Add(time.Duration(rnd.IntN(3000))*time.Second)), through(in, out, pick("", "mobile")), of(tenant, other), func(r *writeq.CallRecord) { r.Nodes = []string{node} })
		all = append(all, c)
	}
	slices.SortFunc(all, func(a, b *writeq.CallRecord) int { return a.FirstAt.Compare(b.FirstAt) })
	for _, c := range all {
		if d := c.FirstAt.Sub(v.clk.Now()); d > 0 {
			v.pass(d)
		}
		v.Call(c)
	}
	v.pass(20 * time.Minute)
	v.Call(func() *writeq.CallRecord { // a correction of what was written long ago
		c := *all[0]
		all = append(all, &c)
		return &c
	}())
	day := query.RangeText{From: "2026-03-04T12:00", To: "2026-03-04T14:00"}
	is := func(p *string, names []string) bool { return len(names) == 0 || p != nil && slices.Contains(names, *p) }
	trunk := func(c *writeq.CallRecord, name string) bool {
		return name == None && c.Trunk == nil && c.TrunkOut == nil || is(c.Trunk, []string{name}) || is(c.TrunkOut, []string{name})
	}
	total := func(x *View, name string) (n int64) {
		for _, c := range x.row(name) {
			n += c.Calls
		}
		return n
	}
	for name, who := range map[string]*access.Identity{
		"everybody": everybody, "x": limitedTo(t, []string{"x"}, nil, nil), "y": limitedTo(t, []string{"y"}, nil, nil), "z": limitedTo(t, []string{"z"}, nil, nil),
		"trunk a": limitedTo(t, nil, []string{"a"}, nil), "node n1": limitedTo(t, nil, nil, []string{"n1"}), "nodes": limitedTo(t, nil, nil, []string{"n1", "n2"}),
		"x and y": limitedTo(t, []string{"x", "y"}, nil, nil), "x, or trunk c": limitedTo(t, []string{"x"}, []string{"c"}, nil), "all kinds": limitedTo(t, []string{"z"}, []string{"b"}, []string{"n1"}),
		"x within n1":      {Scope: limitedTo(t, []string{"x"}, nil, nil).Scope.And(limitedTo(t, nil, nil, []string{"n1"}).Scope)},
		"x within x and y": {Scope: limitedTo(t, []string{"x", "y"}, nil, nil).Scope.And(limitedTo(t, []string{"x"}, nil, nil).Scope)},
		"trunk a within x": {Scope: limitedTo(t, []string{"x"}, nil, nil).Scope.And(limitedTo(t, nil, []string{"a"}, nil).Scope)},
		"nobody":           {},
	} {
		who.Scope = set.Named(who.Scope)
		allowed := func(ok func(c *writeq.CallRecord) bool) (n int64) {
			for _, c := range all {
				if who.Scope.Allows(c.Places()) && ok(c) {
					n++
				}
			}
			return n
		}
		check := func(what string, x *View, group string, want int64) {
			t.Helper()
			if got := total(x, group); got != want && (!x.Twice || got < want) {
				t.Errorf("%s, %s: %d calls, want %d (twice: %v)", name, what, got, want, x.Twice)
			}
		}
		x := v.view(t, Request{Identity: who, Range: day, Step: 30 * time.Minute})
		check("total", x, "", allowed(func(*writeq.CallRecord) bool { return true }))
		if single := name == "x" || name == "y" || name == "z" || name == "everybody" || name == "node n1" || name == "nodes" || name == "trunk a" || name == "x within n1" || name == "x within x and y"; x.Twice == single && name != "nobody" && name != "trunk a within x" {
			t.Errorf("%s: twice is %v", name, x.Twice)
		}
		// No row has a tenant, a node and a trunk.
		x, err := v.View(t.Context(), Request{Identity: who, Range: day, By: ByNode, Step: 15 * time.Minute})
		if name == "trunk a within x" {
			if !errcode.Is(err, errcode.APIRequestInvalid) {
				t.Errorf("%s by node: %v", name, err)
			}
			x = &View{}
		} else if err != nil {
			t.Fatal(err)
		}
		for _, g := range x.Groups {
			check("node "+g.Name, x, g.Name, allowed(func(c *writeq.CallRecord) bool { return *c.CountNode == g.Name }))
		}
		x, err = v.View(t.Context(), Request{Identity: who, Range: day, By: ByTrunk})
		if name == "x within n1" {
			if !errcode.Is(err, errcode.APIRequestInvalid) {
				t.Errorf("%s by trunk: %v", name, err)
			}
			continue
		}
		for _, g := range x.Groups {
			if g.Name != None && !who.Scope.SeesTrunk(g.Name) {
				t.Errorf("%s has the name of trunk %s", name, g.Name)
			}
			check("trunk "+g.Name, x, g.Name, allowed(func(c *writeq.CallRecord) bool { return trunk(c, g.Name) }))
		}
		x = v.view(t, Request{Identity: who, Range: day, By: ByTenant})
		names := []string{}
		for _, g := range x.Groups {
			names = append(names, g.Name)
			check("tenant "+g.Name, x, g.Name, allowed(func(c *writeq.CallRecord) bool {
				return is(c.Tenant, []string{g.Name}) || is(c.TenantOut, []string{g.Name})
			}))
		}
		want := map[string][]string{"everybody": {"x", "y", "z"}, "node n1": {"x", "y", "z"}, "nodes": {"x", "y", "z"}, "x": {"x"}, "y": {"y"}, "z": {"z"}, "x and y": {"x", "y"}, "x, or trunk c": {"x"}, "all kinds": {"z"}, "x within x and y": {"x"}}[name]
		if !slices.Equal(names, append([]string{}, want...)) {
			t.Errorf("%s: tenants %q, want %q", name, names, want)
		}
	}
	x := v.view(t, Request{Range: day, By: ByTenant})
	if x.Groups[0] != (Group{"x", "Customer X"}) || !x.Exceeds || x.Twice {
		t.Errorf("by tenant: %+v", x)
	}
	// What is asked for by name.
	of := func(r Request) int64 { r.Range = day; return total(v.view(t, r), "") }
	person := limitedTo(t, []string{"x"}, nil, nil)
	person.Scope = set.Named(person.Scope)
	for name, c := range map[string]struct {
		r    Request
		want func(*writeq.CallRecord) bool
	}{
		"one tenant":         {Request{Tenants: []string{"x"}}, func(c *writeq.CallRecord) bool { return is(c.Tenant, []string{"x"}) || is(c.TenantOut, []string{"x"}) }},
		"another customer":   {Request{Identity: person, Tenants: []string{"y"}}, func(*writeq.CallRecord) bool { return false }},
		"a trunk of another": {Request{Identity: person, Trunks: []string{"b"}}, func(*writeq.CallRecord) bool { return false }},
		"own trunk":          {Request{Identity: person, Trunks: []string{"a"}}, func(c *writeq.CallRecord) bool { return trunk(c, "a") }},
		"a node":             {Request{Identity: person, Nodes: []string{"n1"}}, func(c *writeq.CallRecord) bool { return person.Scope.Allows(c.Places()) && *c.CountNode == "n1" }},
	} {
		n := int64(0)
		for _, x := range all {
			if c.want(x) {
				n++
			}
		}
		if got := of(c.r); got != n {
			t.Errorf("%s: %d calls, want %d", name, got, n)
		}
	}
	if got := fmt.Sprint(v.view(t, Request{Identity: person, By: ByTrunk, Range: day}).Groups); got != "[{a } {a2 } {none }]" && got != "[{a } {a2 }]" {
		t.Errorf("trunks of x: %s", got)
	}
}

// A trunk that is now of another customer: each one keeps the statistics of
// its time.
//
// Requirements: 008/FR-021
func TestTrunkThatChangedHands(t *testing.T) {
	v := newViewer(t, noon)
	v.Call(call(through("a", "", ""), of("x", ""), from("n1", noon.Add(time.Minute))))
	v.Call(call(through("a", "", ""), of("x", ""), from("n1", noon.Add(time.Minute))))
	v.Call(call(through("a", "", ""), of("y", ""), from("n1", noon.Add(40*time.Minute))))
	v.pass(90 * time.Minute)
	v.doc.Tenants = []definitions.Tenant{{Name: "x"}, {Name: "y", Trunks: []string{"a"}}}
	for name, want := range map[string]int64{"x": 2, "y": 1} {
		out := v.view(t, Request{Identity: limitedTo(t, []string{name}, nil, nil), Range: query.RangeText{Last: "2h"}})
		n := int64(0)
		for _, c := range out.Cells[0] {
			n += c.Calls
		}
		if n != want {
			t.Errorf("%s has %d calls, want %d", name, n, want)
		}
	}
}

// Requirements: 008/FR-021
func TestMostCallsAtOnceOfATenant(t *testing.T) {
	v := newViewer(t, noon)
	v.doc.Tenants = []definitions.Tenant{{Name: "x", Trunks: []string{"a", "a2"}}, {Name: "y", Trunks: []string{"b"}}}
	place := func(in, out, tenant, other string) *Presence {
		p := on("edge-a", in, out)
		p.Tenant, p.TenantOut = tenant, other
		return p
	}
	v.pass(time.Minute)
	v.hold(10*time.Second, place("a", "", "x", ""), place("a2", "", "x", ""), place("a", "b", "x", "y")) // three of x, one of y
	v.hold(10*time.Second, place("b", "", "y", ""), place("b", "", "y", ""))
	v.hold(10*time.Second, on("edge-a", "c", ""), on("edge-a", "c", ""), on("edge-a", "c", ""), on("edge-a", "c", ""))
	v.pass(5 * time.Minute)
	most := func(r Request) Point {
		r.Range, r.Step = query.RangeText{From: "2026-03-04T12:00", To: "2026-03-04T12:15"}, 15*time.Minute
		if r.Identity == nil {
			r.Identity = everybody
		}
		return v.history(t, r).Most(0)
	}
	if p := most(Request{Identity: limitedTo(t, []string{"x"}, nil, nil)}); p.Max != 3 || p.AtMost {
		t.Errorf("x: %+v", p)
	}
	if p := most(Request{Tenants: []string{"y"}}); p.Max != 2 || p.AtMost {
		t.Errorf("y: %+v", p)
	}
	// The most of each could have been at different moments.
	if p := most(Request{Identity: limitedTo(t, []string{"x", "y"}, nil, nil)}); p.Max != 5 || !p.AtMost {
		t.Errorf("both: %+v", p)
	}
	r := Request{By: ByTenant, Identity: everybody, Range: query.RangeText{Last: "1h"}}
	if h := v.history(t, r); len(h.Groups) != 2 || h.Most(0).Max != 3 || h.Most(1).Max != 2 || h.Most(0).AtMost {
		t.Errorf("by tenant: %+v", h.Points)
	}
	if n := len(v.progress.levels); n != 1 {
		t.Errorf("%d combinations are kept without a call", n)
	}
	r.By, r.Tenants = "", []string{"x", "y"}
	if _, err := v.Concurrency(t.Context(), r); !errcode.Is(err, errcode.APIRequestInvalid) {
		t.Errorf("two tenants: %v", err)
	}
}

// Requirements: 008/FR-021
func TestTenantsOverTheLimit(t *testing.T) {
	r := newRig(t, noon, 10)
	for i := range 60 {
		r.Call(call(through(fmt.Sprint("t", i%20), "", fmt.Sprint("d", i%7)), from(fmt.Sprint("n", i%3), noon), of([]string{"x", "y"}[i%2], "")))
	}
	r.pass(2 * time.Minute)
	sum := map[string]int64{}
	for k, v := range r.sum(t, true, true) {
		if k.Tenant != "" {
			sum[k.Tenant+" "+k.Scope] += v.Counts[Calls]
		}
	}
	for _, s := range []string{"total", "node", "trunk", "destination"} {
		if sum["x "+s] != 30 || sum["y "+s] != 30 {
			t.Errorf("%s has %d and %d calls of 30", s, sum["x "+s], sum["y "+s])
		}
	}
}

// Requirements: 008/FR-021
func TestTenantsAfterAStopAndADayComputedAgain(t *testing.T) {
	r := newRig(t, noon, 0)
	x := Key{Scope: "total", Tenant: "x"}
	for i := range 30 {
		c := call(from("n1", noon.Add(time.Duration(i)*time.Second)), through("a", "", ""), of("x", ""))
		r.calls = append(r.calls, *c)
		if i%3 > 0 {
			r.Call(c)
		}
	}
	r.pass(3 * time.Minute) // the minutes are written, and the quarter is not
	r.restart(0)
	r.Hold()
	if n, err := r.Complete(t.Context(), r); err != nil || n == 0 {
		t.Fatalf("%d rows, %v", n, err)
	}
	if got := calls(r.sum(t, true, false), x); got != 20 {
		t.Errorf("after a stop the quarters have %d calls of 20", got)
	}
	r.clk.Advance(72 * time.Hour)
	day := storage.DateOf(noon)
	for _, typ := range []storage.DayType{storage.TypeCall, storage.TypeMinute, storage.TypeQualityMinute} {
		r.days = append(r.days, storage.Day{Type: typ, Day: day, State: storage.DayPrepared})
	}
	for part := 0; ; {
		out, err := r.Recompute(t.Context(), r, storage.DayRule{}, day, part, false)
		if err != nil {
			t.Fatal(err)
		}
		if part = out.Next; part == 0 {
			break
		}
	}
	for _, quarters := range []bool{false, true} {
		if got := calls(r.sum(t, quarters, false), x); got != 30 {
			t.Errorf("computed again, quarters %v: %d calls of 30", quarters, got)
		}
	}
}
