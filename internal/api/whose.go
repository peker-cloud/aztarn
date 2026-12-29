// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/search"
)

// Whose are the trunks and tenants of a call, with the names that who asks
// may know (008 FR-020).
type Whose struct {
	TrunkIn      *string `json:"trunk_in"`      // where the call comes from; null without a trunk
	TrunkOut     *string `json:"trunk_out"`     // where it goes
	TrunkHidden  bool    `json:"trunk_hidden"`  // it has a trunk that is not one of yours, whose name is not given
	Tenant       *string `json:"tenant"`        // of the incoming trunk, or else of the outgoing one, or else of the node that observed it first
	TenantOut    *string `json:"tenant_out"`    // of the outgoing trunk, when it is another one
	TenantHidden bool    `json:"tenant_hidden"` // it also belongs to a tenant that is not yours, whose name is not given
}

// whose hides the names that a scope does not see.
func whose(s *access.Scope, p access.Places) (out Whose) {
	show := func(name string, sees func(string) bool, to **string, hidden *bool) {
		switch {
		case name == "":
		case sees(name):
			*to = &name
		default:
			*hidden = true
		}
	}
	show(p.Trunks[0], s.SeesTrunk, &out.TrunkIn, &out.TrunkHidden)
	show(p.Trunks[1], s.SeesTrunk, &out.TrunkOut, &out.TrunkHidden)
	show(p.Tenants[0], s.SeesTenant, &out.Tenant, &out.TenantHidden)
	show(p.Tenants[1], s.SeesTenant, &out.TenantOut, &out.TenantHidden)
	return out
}

// within returns an identity, and a scope of it, that know whose each trunk
// is now.
func (s *Server) within(who *access.Identity, scope access.Scope) (*access.Identity, access.Scope) {
	if who == nil || who.Scope.All() || s.o.Definitions == nil {
		return who, scope
	}
	now := s.o.Definitions.Current()
	named := *who
	named.Scope = now.Named(who.Scope)
	return &named, now.Named(scope)
}

// tenantsChanged ends the streams of those who are limited when tenants are
// others: a stream keeps the names that it began with.
func (s *Server) tenantsChanged(set *definitions.Set) {
	now := set.Document().Tenants
	before := s.tenants.Swap(&now)
	if before == nil || slices.EqualFunc(*before, now, func(a, b definitions.Tenant) bool {
		return a.Name == b.Name && slices.Equal(a.Trunks, b.Trunks) && slices.Equal(a.Nodes, b.Nodes)
	}) {
		return
	}
	s.endStreams(endTenants, func(st *liveStream) bool { return !st.who.Scope.All() })
}

// Whose are the names of the trunks and tenants of a call that the caller may
// know.
func (c *Caller) Whose(p access.Places) Whose { return whose(&c.scope, p) }

// SeesTrunk tells whether the caller may know the name of a trunk.
func (c *Caller) SeesTrunk(name string) bool { return c.scope.SeesTrunk(name) }

// SeesTenant tells whether the caller may know the name of a tenant.
func (c *Caller) SeesTenant(name string) bool { return c.scope.SeesTenant(name) }

// SeesAllNames tells whether no name of a trunk or tenant is hidden from the
// caller.
func (c *Caller) SeesAllNames() bool { return c.scope.SeesAllNames() }

// SeesEverything tells whether the caller has no limit.
func (c *Caller) SeesEverything() bool { return c.scope.All() }

// SeesNode tells whether a node is in the lists of the caller.
func (c *Caller) SeesNode(name string) bool { return c.scope.SeesNode(name) }

// DataSince is when the first tenant of the caller got its first trunk or
// node, if that is after from: there is nothing to see before. nil otherwise.
func (c *Caller) DataSince(from time.Time) *time.Time {
	if c.scope.All() || c.s.o.Definitions == nil {
		return nil
	}
	if at := c.InUse().Since(c.scope); at != nil && at.After(from) {
		return at
	}
	return nil
}

func (c *Caller) pageInfo(p *search.Page) PageInfo {
	out := pageInfo(p)
	out.DataSince = c.DataSince(p.Range.From)
	return out
}
