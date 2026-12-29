// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// Requirements: 009/FR-023, 009/FR-024
func TestVisible(t *testing.T) {
	limit := func(tenants, trunks, nodes []string) access.Scope {
		t.Helper()
		s, err := access.Limit(tenants, trunks, nodes)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	of := func(names ...string) []string { return names }
	trunk, bare := Object{definitions.ByTrunk, "carrier-a", "acme"}, Object{definitions.ByTrunk, "carrier-c", ""}
	node, ours := Object{definitions.ByNode, "edge-a", ""}, Object{definitions.ByNode, "edge-b", "acme"}
	tenant, other := Object{definitions.ByTenant, "acme", ""}, Object{definitions.ByTenant, "globex", ""}
	everybody := []Object{{definitions.ByAll, "", ""}, {definitions.ByDestination, "es-mobile", ""}, {KindSystem, "", ""}, {KindSystem, ObjectMore, ""}, {definitions.ByTrunk, "none", ""}}
	all := append([]Object{trunk, bare, node, ours, tenant, other}, everybody...)
	for name, x := range map[string]struct {
		scope access.Scope
		sees  []Object
	}{
		"no limit":          {access.Everything(), all},
		"nothing":           {access.Scope{}, nil},
		"tenant":            {limit(of("acme"), nil, nil), []Object{trunk, ours, tenant}},
		"trunk":             {limit(nil, of("carrier-c"), nil), []Object{bare}},
		"trunk of a tenant": {limit(nil, of("carrier-a"), nil), []Object{trunk}},
		"node":              {limit(nil, nil, of("edge-a")), []Object{node}},
		"mixed":             {limit(of("globex"), of("carrier-c"), of("edge-b")), []Object{bare, ours, other}},
		// What a token and its owner may see have to agree.
		"two limits": {limit(of("acme"), nil, nil).And(limit(nil, of("carrier-a"), nil)), []Object{trunk}},
	} {
		n := 0
		for _, o := range all {
			a := Alert{Object: o}
			want := false
			for _, s := range x.sees {
				want = want || s == o
			}
			if got := a.Visible(x.scope); got != want {
				t.Errorf("%s: %+v: %t", name, o, got)
			} else if got {
				n++
			}
		}
		if n != len(x.sees) {
			t.Errorf("%s: %d", name, n)
		}
	}
}

// Requirements: 009/FR-026
func TestFilter(t *testing.T) {
	a := Alert{Rule: "0011223344556677", RuleName: "one way", Severity: "warning", HighestSeverity: "critical", State: StateFiring, Object: Object{definitions.ByTrunk, "carrier-a", "acme"}}
	ended := a
	ended.State, ended.EndReason = StateEnded, EndRecovered
	for name, x := range map[string]struct {
		f          Filter
		now, after bool
	}{
		"none":             {Filter{}, true, true},
		"severity now":     {Filter{Severities: []string{"warning"}}, true, false},
		"severity it had":  {Filter{Severities: []string{"critical"}}, false, true},
		"rule":             {Filter{Rules: []string{"x", a.Rule}}, true, true},
		"rule by name":     {Filter{Rules: []string{"one way"}}, true, true},
		"another rule":     {Filter{Rules: []string{"x"}}, false, false},
		"trunk and tenant": {Filter{Trunks: []string{"carrier-a"}, Tenants: []string{"acme"}}, true, true},
		"another trunk":    {Filter{Trunks: []string{"carrier-b"}, Tenants: []string{"acme"}}, false, false},
		"node":             {Filter{Nodes: []string{"carrier-a", ""}}, false, false},
		"reason":           {Filter{Reasons: []string{EndRecovered}}, false, true},
	} {
		if x.f.Match(&a) != x.now || x.f.Match(&ended) != x.after {
			t.Errorf("%s: %t %t", name, x.f.Match(&a), x.f.Match(&ended))
		}
	}
}

// The search of a rule can name what belongs to others, and an alert that
// somebody with limits sees does not lead there.
//
// Requirements: 009/FR-023
func TestWithhold(t *testing.T) {
	mine, err := access.Limit([]string{"acme"}, nil, []string{"edge-a"})
	if err != nil {
		t.Fatal(err)
	}
	search := func(q string) Link { return Link{Kind: LinkSearch, Query: q} }
	for _, x := range []struct {
		link Link
		seen bool
	}{
		{search("tenant:acme to:5550001"), true},
		{search("tenant:globex"), false},
		{search("tenant:acme,globex"), false},
		{search("node:edge-a"), true},
		{search("node:edge-b"), false},
		{search("trunk.out:other"), false},
		{search("to:5550001"), true},
		{search("no:field"), false},
		{Link{Kind: LinkLive, Query: "tenant:acme"}, true},
		{Link{Kind: LinkState}, false},
	} {
		a, whole := Alert{Link: x.link, HighestLink: &x.link}, Alert{Link: x.link}
		a.Withhold(mine)
		if seen := a.Link == x.link; seen != x.seen || seen != (a.HighestLink != nil) || !seen && a.Link != (Link{}) {
			t.Errorf("%+v: %+v, %+v", x.link, a.Link, a.HighestLink)
		}
		if whole.Withhold(access.Everything()); whole.Link != x.link {
			t.Errorf("%+v is hidden from who sees everything", x.link)
		}
	}
}
