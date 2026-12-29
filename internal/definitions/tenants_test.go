// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

// with returns a document with these trunks and tenants.
func with(trunks []string, tenants ...Tenant) *Document {
	d := &Document{Format: Format, Tenants: tenants}
	for i, name := range trunks {
		d.Trunks = append(d.Trunks, Trunk{Name: name, Matches: []Match{{Network: fmt.Sprintf("192.0.2.%d", i%250), Nodes: []string{fmt.Sprint("n", i/250)}}}})
	}
	return d
}

// Requirements: 008/FR-014
func TestTenantsAreValidated(t *testing.T) {
	trunks := []string{"a1", "a2", "b1"}
	good := with(trunks, Tenant{Name: "customer-a", Label: "Customer A", Trunks: []string{"a1", "a2"}, Nodes: []string{"edge a"}}, Tenant{Name: "customer-b", Trunks: []string{"b1"}}, Tenant{Name: "empty"})
	if err := Validate(good); err != nil {
		t.Fatal(err)
	}
	if got := Changed(with(trunks), good); !slices.Equal(got, TenantSections) {
		t.Errorf("sections: %v", got)
	}
	var many []Tenant
	for i := range MaxTenants + 1 {
		many = append(many, Tenant{Name: fmt.Sprint("t", i)})
	}
	nodes := make([]string, MaxTenantNames+1)
	for i := range nodes {
		nodes[i] = fmt.Sprint("n", i)
	}
	for path, x := range map[string]struct {
		tenants []Tenant
		code    errcode.Code
	}{
		"tenants[0].name":        {[]Tenant{{Name: "Customer A"}}, errcode.DefinitionsInvalid},
		"tenants[1].name":        {[]Tenant{{Name: "x"}, {Name: "x"}}, errcode.DefinitionsInvalid},
		"tenants[0].label":       {[]Tenant{{Name: "x", Label: strings.Repeat("a", MaxLabel+1)}}, errcode.DefinitionsInvalid},
		"tenants[0].trunks[0]":   {[]Tenant{{Name: "x", Trunks: []string{"gone"}}}, errcode.DefinitionsInvalid},
		"tenants[1].trunks[0]":   {[]Tenant{{Name: "x", Trunks: []string{"a1"}}, {Name: "y", Trunks: []string{"a1"}}}, errcode.DefinitionsInvalid},
		"tenants[1].nodes[1]":    {[]Tenant{{Name: "x", Nodes: []string{"n"}}, {Name: "y", Nodes: []string{"m", "n"}}}, errcode.DefinitionsInvalid},
		"tenants[0].nodes[0]":    {[]Tenant{{Name: "x", Nodes: []string{""}}}, errcode.DefinitionsInvalid},
		"tenants":                {many, errcode.DefinitionsLimit},
		"tenants[0].nodes":       {[]Tenant{{Name: "x", Nodes: nodes}}, errcode.DefinitionsLimit},
		"tenants[0].name ":       {[]Tenant{{Name: "none"}}, errcode.DefinitionsInvalid},
		"tenants[0].name  ":      {[]Tenant{{Name: "other"}}, errcode.DefinitionsInvalid},
		"tenants[0].nodes[0]   ": {[]Tenant{{Name: "x", Nodes: []string{"a\nb"}}}, errcode.DefinitionsInvalid},
	} {
		err := Validate(with(trunks, x.tenants...))
		if !errcode.Is(err, x.code) || !strings.Contains(err.Error(), strings.TrimSpace(path)) {
			t.Errorf("%s: %v", path, err)
		}
	}
}

// Requirements: 008/FR-014, 008/FR-020
func TestTenantsOfACall(t *testing.T) {
	s := Compile(with([]string{"a1", "a2", "b1", "free"}, Tenant{Name: "a", Trunks: []string{"a1", "a2"}, Nodes: []string{"na"}}, Tenant{Name: "b", Trunks: []string{"b1"}, Nodes: []string{"nb"}}))
	for _, c := range [][5]string{
		{"a1", "b1", "nb", "a", "b"},
		{"b1", "a1", "", "b", "a"},
		{"a1", "a2", "nb", "a", ""},
		{"a1", "a1", "", "a", ""},
		{"a1", "", "nb", "a", ""},
		{"", "b1", "na", "b", ""},
		{"free", "b1", "na", "b", ""},
		{"a1", "free", "nb", "a", ""},
		{"free", "free", "na", "a", ""},
		{"", "", "nb", "b", ""},
		{"", "", "other", "", ""},
		{"", "", "", "", ""},
		{"gone", "", "", "", ""},
	} {
		if a, b := s.TenantsOf(c[0], c[1], c[2]); a != c[3] || b != c[4] {
			t.Errorf("%q, %q, observed by %q: %q and %q", c[0], c[1], c[2], a, b)
		}
	}
	if a, b := Compile(with([]string{"a1"})).TenantsOf("a1", "a1", "na"); a+b != "" {
		t.Errorf("without tenants: %q %q", a, b)
	}

	limit := func(tenants, trunks, nodes []string) access.Scope {
		x, err := access.Limit(tenants, trunks, nodes)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	mine := s.Named(limit([]string{"a"}, nil, nil))
	if !mine.SeesTrunk("a1") || mine.SeesTrunk("b1") || mine.SeesTrunk("free") || mine.SeesTenant("b") {
		t.Error("the names")
	}
	for i, c := range []struct {
		s    access.Scope
		want string
	}{
		{access.Everything(), "na nb nx"},
		{access.Scope{}, ""},
		{limit([]string{"a"}, nil, nil), "na"},
		{limit([]string{"a"}, nil, []string{"nx"}), "na nx"},
		{limit(nil, []string{"a1"}, nil), ""},
		{limit([]string{"a"}, nil, nil).And(limit(nil, nil, []string{"na", "nb"})), "na"},
	} {
		var got []string
		for _, n := range []string{"na", "nb", "nx"} {
			if s.Named(c.s).SeesNode(n) {
				got = append(got, n)
			}
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%d: nodes %v", i, got)
		}
	}
}

// Requirements: 008/FR-014
func TestSinceWhenATenantHasData(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clk := clock.NewFake(t0)
	s := Open(st, clk)
	put := func(d *Document) *Set {
		t.Helper()
		set, err := s.Change(s.Current().Document().Version, "ana", d, func(*Document, *Document) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	trunks := []string{"a1", "b1"}
	if set := put(with(trunks, Tenant{Name: "a"})); set.Tenant("a").Since != nil {
		t.Errorf("without trunks: %v", set.Tenant("a").Since)
	}
	clk.Advance(time.Hour)
	first := t0.Add(time.Hour)
	forged := t0.Add(-1000 * time.Hour)
	set := put(with(trunks, Tenant{Name: "a", Trunks: []string{"a1"}, Since: &forged}))
	if x := set.Tenant("a").Since; x == nil || !x.Equal(first) {
		t.Fatalf("%v", x)
	}
	clk.Advance(time.Hour)
	set = put(with(trunks, Tenant{Name: "b", Nodes: []string{"n"}}, Tenant{Name: "a", Label: "A"}))
	if x := set.Tenant("a").Since; x == nil || !x.Equal(first) || !set.Tenant("b").Since.Equal(t0.Add(2*time.Hour)) {
		t.Errorf("%v %v", x, set.Tenant("b").Since)
	}
	// The same document without the times is no change.
	v := set.Document().Version
	if again := put(with(trunks, Tenant{Name: "b", Nodes: []string{"n"}}, Tenant{Name: "a", Label: "A"})); again.Document().Version != v {
		t.Error("the time counts as a change")
	}
	limit := func(tenants, nodes []string) access.Scope {
		x, err := access.Limit(tenants, nil, nodes)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for i, c := range []struct {
		s    access.Scope
		want string
	}{
		{access.Everything(), "<nil>"},
		{limit([]string{"a"}, nil), first.String()},
		{limit([]string{"b", "a"}, nil), first.String()},
		{limit([]string{"b"}, nil).And(limit([]string{"a"}, nil)), t0.Add(2 * time.Hour).String()},
		{limit([]string{"a"}, []string{"n"}), "<nil>"},
		{limit([]string{"gone"}, nil), "<nil>"},
	} {
		if got := fmt.Sprint(set.Since(c.s)); got != c.want {
			t.Errorf("%d: %s, want %s", i, got, c.want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, state.FileDefinitions)); err != nil || !strings.Contains(string(b), `"since": "2026-12-01T11:00:00Z"`) {
		t.Errorf("%s %v", b, err)
	}
	if x := Open(st, clk).Current().Tenant("a").Since; !x.Equal(first) {
		t.Errorf("after a start: %v", x)
	}
}
