// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"fmt"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Bounds of tenants (data-model.md of 008).
const (
	MaxTenants     = 200
	MaxTenantNames = 500
)

// Tenant is a customer whose calls are kept apart from those of the others
// (008 FR-014). Its name does not change, because it is stored with calls.
type Tenant struct {
	Name   string     `json:"name"`
	Label  string     `json:"label,omitempty"`
	Trunks []string   `json:"trunks,omitempty"` // each one in one tenant at most
	Nodes  []string   `json:"nodes,omitempty"`  // for the calls without a trunk of any tenant
	Since  *time.Time `json:"since,omitempty"`  // when it got its first trunk or node; the collector writes it
}

func withoutSince(list []Tenant) []Tenant {
	out := slices.Clone(list)
	for i := range out {
		out[i].Since = nil
	}
	return out
}

func (v *validator) tenants(list []Tenant, trunk map[string]bool) {
	v.most("tenants", len(list), MaxTenants)
	seen, trunks, nodes := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i := range list {
		t, path := &list[i], fmt.Sprintf("tenants[%d]", i)
		v.name(path+".name", t.Name, Reserved, seen)
		if !printable(t.Label, MaxLabel) {
			v.add(path+".label", i18n.Key("definitions.error.text"), MaxLabel)
		}
		v.most(path+".trunks", len(t.Trunks), MaxTenantNames)
		for j, name := range t.Trunks {
			at := fmt.Sprintf("%s.trunks[%d]", path, j)
			switch {
			case !trunk[name]:
				v.add(at, i18n.Key("definitions.error.trunk"))
			case trunks[name]:
				v.add(at, i18n.Key("definitions.error.tenant"), name)
			}
			trunks[name] = true
		}
		v.most(path+".nodes", len(t.Nodes), MaxTenantNames)
		for j, name := range t.Nodes {
			at := fmt.Sprintf("%s.nodes[%d]", path, j)
			switch {
			case name == "" || !printable(name, maxNode):
				v.add(at, i18n.Key("definitions.error.text"), maxNode)
			case nodes[name]:
				v.add(at, i18n.Key("definitions.error.tenant"), name)
			}
			nodes[name] = true
		}
	}
}

// keepSince writes since when each tenant has a trunk or node.
func (d *Document) keepSince(before *Document, now time.Time) {
	now = now.Truncate(time.Second)
	for i := range d.Tenants {
		t := &d.Tenants[i]
		t.Since = nil
		if j := slices.IndexFunc(before.Tenants, func(x Tenant) bool { return x.Name == t.Name }); j >= 0 {
			t.Since = before.Tenants[j].Since
		}
		if t.Since == nil && len(t.Trunks)+len(t.Nodes) > 0 {
			t.Since = &now
		}
	}
}

// tenants tells whose each trunk and node is.
type tenants struct {
	trunks, nodes map[string]string
	list          map[string]*Tenant
}

func compileTenants(list []Tenant) (out tenants) {
	if len(list) == 0 {
		return out
	}
	out = tenants{map[string]string{}, map[string]string{}, map[string]*Tenant{}}
	for i := range list {
		t := &list[i]
		out.list[t.Name] = t
		for _, name := range t.Trunks {
			out.trunks[name] = t.Name
		}
		for _, name := range t.Nodes {
			out.nodes[name] = t.Name
		}
	}
	return out
}

// TenantsOf returns the tenants of a call: that of its incoming trunk and,
// when it is another one, that of the outgoing trunk. Without a trunk of any
// tenant it is that of the node that observed the call first.
func (s *Set) TenantsOf(trunkIn, trunkOut, firstNode string) (tenant, other string) {
	if s.tenants.list == nil {
		return "", ""
	}
	in, out := s.tenants.trunks[trunkIn], s.tenants.trunks[trunkOut]
	switch {
	case in == "" && out == "":
		return s.tenants.nodes[firstNode], ""
	case in == "":
		return out, ""
	case in == out:
		return in, ""
	}
	return in, out
}

// Tenant returns a tenant, nil when there is none with that name. It must not
// be changed.
func (s *Set) Tenant(name string) *Tenant { return s.tenants.list[name] }

// Named returns a scope that knows which trunks and nodes are of its
// tenants, so that their names can be shown.
func (s *Set) Named(to access.Scope) access.Scope {
	if to.All() || s.tenants.list == nil {
		return to
	}
	return to.Named(func(tenant string) (trunks, nodes []string) {
		if t := s.tenants.list[tenant]; t != nil {
			return t.Trunks, t.Nodes
		}
		return nil, nil
	})
}

// Since returns the time from which on a scope can have calls, for who is
// limited only to tenants: the first moment of any of them. It is nil when
// that is not known, or there is no such time.
func (s *Set) Since(of access.Scope) *time.Time {
	var out *time.Time
	for _, l := range of.Limits() {
		if len(l.Tenants) == 0 || len(l.Trunks)+len(l.Nodes) > 0 {
			continue
		}
		var first *time.Time
		for _, name := range l.Tenants {
			if t := s.tenants.list[name]; t != nil && t.Since != nil && (first == nil || t.Since.Before(*first)) {
				first = t.Since
			}
		}
		if first != nil && (out == nil || first.After(*out)) {
			out = first
		}
	}
	return out
}
