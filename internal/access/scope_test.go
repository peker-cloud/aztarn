// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"fmt"
	"slices"
	"testing"
)

func limit(t *testing.T, tenants, trunks, nodes []string) Scope {
	t.Helper()
	s, err := Limit(tenants, trunks, nodes)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func at(tenants, trunks [2]string, nodes ...string) Places {
	return Places{Tenants: tenants, Trunks: trunks, Nodes: nodes}
}

// Requirements: 004/FR-026, 004/FR-035, 008/FR-009
func TestScope(t *testing.T) {
	var none Scope
	if none.All() || none.Allows(at([2]string{}, [2]string{}, "a", "")) || none.AllowsNode("a") || none.AllowsNode("") || none.SeesAllNames() || none.SeesTrunk("a") || len(none.Limits()) != 0 {
		t.Error("the zero value allows something")
	}
	every := Everything()
	if !every.Allows(Places{}) || !every.AllowsNode("a") || !every.SeesTrunk("a") || !every.SeesTenant("a") {
		t.Error("everything does not allow everything")
	}
	if s := limit(t, nil, nil, nil); !s.All() {
		t.Error("no limit is not everything")
	}
	names := []string{"b", "a", "b"}
	s := limit(t, []string{"A"}, []string{"t2", "t1"}, names)
	if names[0] != "b" || !slices.Equal(s.Limits()[0].Nodes, []string{"a", "b"}) || s.All() {
		t.Fatalf("%v", s.Limits())
	}
	// They add up: one is enough, and the call is then visible whole.
	for _, c := range []struct {
		p    Places
		want bool
	}{
		{at([2]string{"A"}, [2]string{}, "x"), true},
		{at([2]string{"B", "A"}, [2]string{}), true},
		{at([2]string{"B"}, [2]string{"t9", "t1"}, "x"), true},
		{at([2]string{}, [2]string{"t2"}), true},
		{at([2]string{"B"}, [2]string{"t9"}, "x", "b"), true},
		{at([2]string{"B", "C"}, [2]string{"t9", "t8"}, "x"), false},
		{at([2]string{"a"}, [2]string{"T1"}, "A"), false},
		{at([2]string{"t1"}, [2]string{"a"}, "A"), false}, // each name in its place
		{Places{}, false},
		{at([2]string{}, [2]string{}, ""), false},
	} {
		if s.Allows(c.p) != c.want {
			t.Errorf("%+v: %t", c.p, !c.want)
		}
	}
	if !s.AllowsNode("a") || s.AllowsNode("t1") || s.AllowsNode("") || limit(t, []string{"A"}, nil, nil).AllowsNode("a") {
		t.Error("what is outside calls is allowed by the node, and only by it")
	}
	if n := testing.AllocsPerRun(100, func() { s.Allows(at([2]string{"B", "C"}, [2]string{"t9", "t8"})) }); n != 0 {
		t.Errorf("%v allocations", n)
	}

	many := make([]string, MaxNames+1)
	for i := range many {
		many[i] = fmt.Sprintf("node-%d", i)
	}
	if s, err := Nodes(many[:MaxNames]...); err != nil || !s.AllowsNode(many[MaxNames-1]) {
		t.Errorf("a list at its bound: %v", err)
	}
	for _, l := range [][]string{many, {""}, {"a", ""}} {
		for i := range 3 {
			var x [3][]string
			x[i] = l
			if s, err := Limit(x[0], x[1], x[2]); err == nil || s.All() || s.AllowsNode("a") {
				t.Errorf("%d names are accepted", len(l))
			}
		}
	}
	if s, err := Nodes(); err == nil || s.All() {
		t.Error("no node is accepted as a limit by nodes")
	}
}

// Those of a token and of its owner: both have to allow, and none is
// calculated from the other.
//
// Requirements: 008/FR-009
func TestTwoLimits(t *testing.T) {
	owner, token := limit(t, []string{"A"}, nil, nil), limit(t, nil, []string{"t1"}, []string{"n1"})
	both := owner.And(token)
	for _, c := range []struct {
		p    Places
		want bool
	}{
		{at([2]string{"A"}, [2]string{"t1"}), true},
		{at([2]string{"A"}, [2]string{}, "n1"), true},
		{at([2]string{"A"}, [2]string{"t2"}, "n2"), false},
		{at([2]string{"B"}, [2]string{"t1"}, "n1"), false},
	} {
		if both.Allows(c.p) != c.want || token.And(owner).Allows(c.p) != c.want {
			t.Errorf("%+v: %t", c.p, !c.want)
		}
	}
	if both.AllowsNode("n1") || !limit(t, nil, nil, []string{"n1"}).And(token).AllowsNode("n1") {
		t.Error("outside calls")
	}
	if !Everything().And(Everything()).All() || Everything().And(owner).All() || owner.And(Everything()).All() {
		t.Error("with everything")
	}
	for _, s := range []Scope{owner.And(Scope{}), Scope{}.And(owner), Everything().And(Scope{}), Scope{}.And(Everything())} {
		if s.All() || s.Allows(at([2]string{"A"}, [2]string{})) {
			t.Error("nothing and something is something")
		}
	}
}

// Requirements: 008/FR-020
func TestNamesOfOthers(t *testing.T) {
	trunks := func(tenant string) (trunks, nodes []string) {
		return map[string][]string{"A": {"a2", "a1"}, "B": {"b1"}}[tenant], nil
	}
	see := func(s Scope) (out string) {
		for _, n := range []string{"a1", "a2", "b1", "free"} {
			if s.SeesTrunk(n) {
				out += n + " "
			}
		}
		for _, n := range []string{"A", "B"} {
			if s.SeesTenant(n) {
				out += n + " "
			}
		}
		return out
	}
	of := func(tenants, trunks, nodes []string) Scope { return limit(t, tenants, trunks, nodes) }
	for i, c := range []struct {
		s             Scope
		before, after string
	}{
		{Everything(), "a1 a2 b1 free A B ", "a1 a2 b1 free A B "},
		{Scope{}, "", ""},
		{of(nil, nil, []string{"n"}), "a1 a2 b1 free A B ", "a1 a2 b1 free A B "}, // as in 004: it does not keep customers apart
		{of([]string{"A"}, nil, nil), "A ", "a1 a2 A "},
		{of([]string{"A"}, []string{"free"}, []string{"n"}), "free A ", "a1 a2 free A "},
		{of(nil, []string{"b1"}, nil), "b1 ", "b1 "},
		{of([]string{"gone"}, nil, nil), "", ""},
		{of([]string{"A"}, nil, nil).And(of(nil, []string{"a1", "b1"}, nil)), "", "a1 "},
		{of([]string{"A"}, nil, nil).And(of(nil, nil, []string{"n"})), "A ", "a1 a2 A "},
	} {
		if got := see(c.s); got != c.before {
			t.Errorf("%d, without the definitions: %q", i, got)
		}
		if got := see(c.s.Named(trunks)); got != c.after {
			t.Errorf("%d: %q", i, got)
		}
	}
}

// Requirements: 008/FR-023
func TestContains(t *testing.T) {
	a, ab, node := limit(t, []string{"A"}, nil, nil), limit(t, []string{"A", "B"}, nil, nil), limit(t, nil, nil, []string{"n"})
	mixed := limit(t, []string{"A"}, []string{"t"}, []string{"n"})
	for _, c := range []struct {
		s, o Scope
		want bool
	}{
		{Everything(), Everything(), true},
		{Everything(), a, true},
		{Everything(), Scope{}, true},
		{a, Everything(), false},
		{Scope{}, a, false},
		{Scope{}, Scope{}, true},
		{a, Scope{}, true},
		{a, a, true},
		{ab, a, true},
		{a, ab, false},
		{a, node, false},
		{mixed, a, true},
		{mixed, node, true},
		{a, mixed, false},
		{a, ab.And(a), true},
		{a.And(node), a, false},
		{a.And(node), a.And(node), true},
		{ab, a.And(node), true},
	} {
		if got := c.s.Contains(c.o); got != c.want {
			t.Errorf("%v contains %v: %t", c.s.Limits(), c.o.Limits(), got)
		}
	}
}

// Requirements: 004/FR-026, 004/FR-035
func TestIdentity(t *testing.T) {
	var none *Identity
	i := &Identity{Permissions: []Permission{ViewRaw}}
	if none.Can(ViewCalls) || (&Identity{}).Can(ViewCalls) || i.Can(ViewCalls) || !i.Can(ViewRaw) {
		t.Error("a permission is missing, or includes another")
	}
	if i.Scope.Allows(Places{Nodes: []string{"a"}}) {
		t.Error("an identity without a scope sees data")
	}
}

// The nodes of a list, which a call that can be seen does not need.
//
// Requirements: 008/FR-018, 008/FR-020
func TestNodesInLists(t *testing.T) {
	of := func(tenants, trunks, nodes []string) Scope { return limit(t, tenants, trunks, nodes) }
	has := func(tenant string) (trunks, nodes []string) {
		return nil, map[string][]string{"A": {"n2", "n1"}}[tenant]
	}
	a, node := of([]string{"A"}, nil, nil), of(nil, nil, []string{"n1", "n3"})
	for i, c := range []struct {
		s    Scope
		want string
		only bool
	}{
		{Everything(), "n1 n2 n3 ", false},
		{Scope{}, "", false},
		{node, "n1 n3 ", true},
		{node.And(of(nil, nil, []string{"n3"})), "n3 ", true},
		{a, "n1 n2 ", false},
		{a.And(node), "n1 ", false},
		{of([]string{"A"}, nil, []string{"n3"}), "n1 n2 n3 ", false},
		{of(nil, []string{"t"}, nil), "", false},
	} {
		s, got := c.s.Named(has), ""
		for _, n := range []string{"n1", "n2", "n3"} {
			if s.SeesNode(n) {
				got += n + " "
			}
		}
		if got != c.want {
			t.Errorf("%d: %q", i, got)
		}
		if _, only := s.OnlyNodes(); only != c.only {
			t.Errorf("%d: only nodes: %t", i, only)
		}
	}
	keys := map[string]bool{}
	for _, s := range []Scope{Everything(), {}, node, a, a.Named(has), of(nil, []string{"A"}, nil), of([]string{"A", "B"}, nil, nil), a.And(of([]string{"B"}, nil, nil))} {
		keys[s.Key()] = true
	}
	if len(keys) != 8 || a.Key() != of([]string{"A"}, nil, nil).Key() {
		t.Errorf("%d keys", len(keys))
	}
}
