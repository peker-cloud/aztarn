// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"fmt"
	"slices"
	"testing"
)

// Requirements: 004/FR-026, 004/FR-035
func TestScope(t *testing.T) {
	var none Scope
	if none.All() || none.Allows([]string{"a", ""}) || none.AllowsNode("a") || none.AllowsNode("") || len(none.List()) != 0 {
		t.Error("the zero value allows something")
	}
	if !Everything().Allows(nil) || !Everything().AllowsNode("a") {
		t.Error("everything does not allow everything")
	}
	s, err := Nodes("b", "a", "b")
	if err != nil || !slices.Equal(s.List(), []string{"a", "b"}) || s.All() {
		t.Fatalf("%v %v", s.List(), err)
	}
	// One allowed node is enough: the call is then visible whole.
	for _, c := range []struct {
		nodes []string
		want  bool
	}{{[]string{"x", "b"}, true}, {[]string{"x"}, false}, {[]string{"A"}, false}, {nil, false}} {
		if s.Allows(c.nodes) != c.want {
			t.Errorf("a call of %v: %t", c.nodes, !c.want)
		}
	}
	s.List()[0] = "x"
	if s.AllowsNode("x") {
		t.Error("the scope can be changed from outside")
	}
	many := make([]string, MaxNodes+1)
	for i := range many {
		many[i] = fmt.Sprintf("node-%d", i)
	}
	if s, err := Nodes(many[:MaxNodes]...); err != nil || !s.Allows(many[MaxNodes-1:]) {
		t.Errorf("a list at its bound: %v", err)
	}
	for _, l := range [][]string{many, nil, {""}, {"a", ""}} {
		if s, err := Nodes(l...); err == nil || s.Allows([]string{"a", ""}) {
			t.Errorf("%d names are accepted", len(l))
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
	if i.Scope.Allows([]string{"a"}) {
		t.Error("an identity without a scope sees data")
	}
}
