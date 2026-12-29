// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package aggregate

import (
	"fmt"
	"math/rand/v2"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// outcome counts a call that ended with the trunks and tenants of each side.
func (f *fixture) outcome(at time.Time, src netip.Addr, node, in, out, tenant, tenantOut string) {
	c := &assembly.Call{FirstNS: at.UnixNano(), Src: netip.AddrPortFrom(src, 5060), Nodes: []string{node}}
	f.a.ended(c, assembly.Named{TrunkIn: in, TrunkOut: out, Tenant: tenant, TenantOut: tenantOut})
}

// Whatever a person is limited by, each call that they may see is in one row
// that the limit allows, and no other one is.
//
// Requirements: 008/FR-009, 008/FR-021
func TestEachCallOnceForEveryLimit(t *testing.T) {
	f := newFixture(10_000)
	owner := map[string]string{"a": "x", "a2": "x", "b": "y"}
	rnd := rand.New(rand.NewPCG(8, 9))
	pick := func(l ...string) string { return l[rnd.IntN(len(l))] }
	var all []access.Places
	for range 500 {
		node, in, out := pick("n1", "n2"), pick("", "a", "a2", "b", "c"), pick("", "a", "b", "c")
		one, two := owner[in], owner[out]
		if one == "" {
			one, two = two, ""
		}
		if one == two {
			two = ""
		}
		f.outcome(m0.Add(time.Duration(rnd.IntN(170))*time.Second), src1, node, in, out, one, two)
		all = append(all, access.Places{Tenants: [2]string{one, two}, Trunks: [2]string{in, out}, Nodes: []string{node}})
	}
	limit := func(tenants, trunks, nodes []string) access.Scope {
		s, err := access.Limit(tenants, trunks, nodes)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	x, y, b, n1 := []string{"x"}, []string{"y"}, []string{"b"}, []string{"n1"}
	scopes := []access.Scope{
		access.Everything(),
		{},
		limit(x, nil, nil), limit(y, nil, nil), limit([]string{"x", "y"}, nil, nil), limit(nil, b, nil), limit(nil, nil, n1),
		limit(x, b, nil), limit(y, []string{"c"}, n1), limit(x, nil, nil).And(limit(nil, nil, n1)), limit(x, nil, nil).And(limit(y, nil, nil)),
	}
	want := make([]uint64, len(scopes))
	for i, s := range scopes {
		for _, p := range all {
			if s.Allows(p) {
				want[i]++
			}
		}
		n := uint64(0)
		f.a.Pending(s, func(_ time.Time, _ string, c uint64) { n += c })
		if n != want[i] {
			t.Errorf("limit %d, not written yet: %d calls, want %d", i, n, want[i])
		}
	}
	f.a.FlushAll(m0.Add(5 * time.Minute))
	rows := f.take()
	for i, s := range scopes {
		n := uint64(0)
		for _, r := range rows {
			p := access.Places{Nodes: []string{r.Node}}
			copy(p.Tenants[:], r.Tenants)
			copy(p.Trunks[:], r.Trunks)
			if s.Allows(p) {
				n += r.Count
			}
		}
		if n != want[i] {
			t.Errorf("limit %d: %d calls, want %d", i, n, want[i])
		}
	}
	seen := map[string]bool{}
	for _, r := range rows {
		k := fmt.Sprint(r.Minute, r.Node, r.SourceAddr, r.Name, r.Tenants, r.Trunks)
		if seen[k] || seen[r.RowID] || len(r.Tenants) > 2 || len(r.Trunks) > 2 || !slices.IsSorted(r.Tenants) || !slices.IsSorted(r.Trunks) {
			t.Errorf("%s is there twice, or not a set", k)
		}
		seen[k], seen[r.RowID] = true, true
	}
}

// What does not fit is of nobody: it counts for who sees everything, and is
// not given to a customer that it might not be of.
//
// Requirements: 008/FR-009, 008/FR-021
func TestOverTheLimitIsOfNobody(t *testing.T) {
	f := newFixture(3)
	for i := range 10 {
		f.outcome(m0, netip.AddrFrom4([4]byte{192, 0, 2, byte(i + 1)}), "n1", "a", "", "x", "")
	}
	x, err := access.Limit([]string{"x"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for want, s := range map[uint64]access.Scope{10: access.Everything(), 3: x} {
		n := uint64(0)
		f.a.Pending(s, func(_ time.Time, _ string, c uint64) { n += c })
		if n != want {
			t.Errorf("%d calls, want %d", n, want)
		}
	}
	f.a.FlushAll(m0.Add(time.Minute))
	rows := f.take()
	i := slices.IndexFunc(rows, func(r writeq.AggregateRow) bool { return r.Node == Other })
	if len(rows) != 4 || i < 0 || rows[i].Count != 7 || rows[i].Tenants != nil || rows[i].Trunks != nil {
		t.Errorf("%+v", rows)
	}
}
