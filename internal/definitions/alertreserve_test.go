// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"errors"
	"slices"
	"testing"

	"github.com/peker-cloud/aztarn/internal/errcode"
)

func reservedDocument(r AlertRule) *Document {
	at := func(l ...string) []string { return l }
	m := []Match{{Network: "192.0.2.0/24"}}
	r.Name, r.Destinations = "rule", at("acme-only", "all")
	if r.Type == "" {
		r.Type, r.Parameters.Metric, r.Warning = AlertMetric, "one_way", new(3.0)
	}
	return &Document{
		Format: Format, Trunks: []Trunk{{Name: "a1", Matches: m}, {Name: "a2", Matches: m}, {Name: "g1", Matches: m}, {Name: "nobody", Matches: m}},
		Tenants:      []Tenant{{Name: "acme", Trunks: at("a1", "a2"), Nodes: at("edge-a")}, {Name: "globex", Trunks: at("g1")}},
		Destinations: []Destination{{Name: "mobile", Prefixes: at("346")}}, Alerts: Alerts{Rules: []AlertRule{r}},
	}
}

var acmeOnly = map[string][]string{"acme-only": {"acme"}}

// Requirements: 009/FR-024
func TestReservedDestination(t *testing.T) {
	of := func(l ...string) []string { return l }
	for name, x := range map[string]struct {
		r  AlertRule
		ok bool
	}{
		"everything":              {AlertRule{}, false},
		"by tenant":               {AlertRule{By: ByTenant}, false},
		"the tenant":              {AlertRule{Limits: AlertLimits{Tenants: of("acme")}}, true},
		"the tenant, in all":      {AlertRule{By: ByAll, Limits: AlertLimits{Tenants: of("acme")}}, true},
		"two tenants":             {AlertRule{Limits: AlertLimits{Tenants: of("acme", "globex")}}, false},
		"its trunks":              {AlertRule{Limits: AlertLimits{Trunks: of("a1", "a2")}}, true},
		"one of another":          {AlertRule{Limits: AlertLimits{Trunks: of("a1", "g1")}}, false},
		"one of nobody":           {AlertRule{Limits: AlertLimits{Trunks: of("a1", "nobody")}}, false},
		"a group":                 {AlertRule{By: ByDestination, Limits: AlertLimits{Destinations: of("mobile")}}, false},
		"a group of the tenant":   {AlertRule{By: ByDestination, Limits: AlertLimits{Destinations: of("mobile"), Tenants: of("acme")}}, true},
		"its node":                {AlertRule{By: ByNode, Limits: AlertLimits{Nodes: of("edge-a")}}, true},
		"another node":            {AlertRule{By: ByNode, Limits: AlertLimits{Nodes: of("edge-a", "edge-b")}}, false},
		"a search":                {AlertRule{Limits: AlertLimits{Query: "trunk:a1"}}, false},
		"the state of its node":   {AlertRule{Type: AlertNodeSilent, Severity: "warning", Limits: AlertLimits{Nodes: of("edge-a")}}, true},
		"the state of every node": {AlertRule{Type: AlertNodeSilent, Severity: "warning"}, false},
		"the disk":                {AlertRule{Type: AlertDiskSpace, Severity: "warning"}, false},
	} {
		s := alertStore(t)
		s.Reserve(func() map[string][]string { return acmeOnly })
		err := s.Check(0, reservedDocument(x.r))
		if x.ok && err != nil || !x.ok && !errcode.Is(err, errcode.AlertDestinationTenants) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Requirements: 009/FR-024
func TestReservedAndTenantsChange(t *testing.T) {
	s := alertStore(t)
	reserved := acmeOnly
	s.Reserve(func() map[string][]string { return reserved })
	change := func(version int64, fn func(*Document)) error {
		d := s.Current().Document().Clone()
		fn(d)
		_, err := s.Change(version, "test", d, noRecord)
		return err
	}
	if _, err := s.Change(0, "test", reservedDocument(AlertRule{Limits: AlertLimits{Trunks: []string{"a1", "a2"}}}), noRecord); err != nil {
		t.Fatal(err)
	}
	move := func(d *Document) {
		d.Tenants[0].Trunks, d.Tenants[1].Trunks = []string{"a1"}, []string{"g1", "a2"}
	}
	err := change(1, move)
	if e, _ := errors.AsType[*errcode.Error](err); e == nil || e.Code != errcode.AlertTenantsChange || !slices.Equal(e.Args, []any{"rule", "acme-only"}) {
		t.Errorf("a trunk of the rule goes to another: %v", err)
	}
	if err := change(1, func(d *Document) { move(d); d.Alerts.Rules[0].Limits.Trunks = []string{"a1"} }); err != nil {
		t.Errorf("with the rule: %v", err)
	}
	// The configuration changes later: what has nothing to do with it goes on.
	reserved = map[string][]string{"all": {"globex"}}
	if err := change(2, func(d *Document) { d.Trunks = d.Trunks[:3] }); err != nil {
		t.Errorf("another change: %v", err)
	}
	if err := change(3, func(d *Document) { d.Alerts.Rules[0].Note = "x" }); !errcode.Is(err, errcode.AlertDestinationTenants) {
		t.Errorf("the rule: %v", err)
	}
}
