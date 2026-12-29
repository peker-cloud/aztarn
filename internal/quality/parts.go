// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// filter are the names of one column that a part reads; nil is any of them.
type filter []string

// and returns the names that both have. ok is false when there is none.
func (f filter) and(o []string) (both filter, ok bool) {
	switch {
	case o == nil:
		return f, true
	case f == nil:
		return o, true
	}
	both = filter{}
	for _, n := range f {
		if slices.Contains(o, n) {
			both = append(both, n)
		}
	}
	return both, len(both) > 0
}

// part is a set of rows that are read together. A row says which node, trunk,
// destination and tenant it counts, and not whose its calls are otherwise, so
// that each limit of a person is a set of rows of its own (008 R-09).
type part struct {
	scope                                string
	byTenant                             bool // the rows of the tenants
	nodes, trunks, destinations, tenants filter
}

// partsOf returns the rows that a request asks for, within what who asks can
// see.
func partsOf(r *Request) ([]part, error) {
	s := r.Identity.Scope
	list := []part{{}}
	if !s.All() {
		list = nil
		for i, l := range limitsOf(s) {
			var of []part
			for _, x := range []part{{tenants: l.Tenants}, {trunks: l.Trunks}, {nodes: l.Nodes}} {
				if len(x.tenants)+len(x.trunks)+len(x.nodes) == 0 {
					continue
				}
				if i == 0 {
					of = append(of, x)
					continue
				}
				for _, y := range list {
					if both, ok := y.and(&x); ok {
						of = append(of, both)
					}
				}
			}
			list = of
		}
	}
	// A name that somebody may not know has nothing, as one that does not
	// exist.
	known := func(names []string, sees func(string) bool) []string {
		return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n != None && n != Other && !sees(n) })
	}
	asked := part{nodes: some(r.Nodes), trunks: some(r.Trunks), destinations: some(r.Destinations), tenants: some(r.Tenants)}
	if asked.trunks != nil {
		asked.trunks = known(r.Trunks, s.SeesTrunk)
	}
	if asked.tenants != nil {
		asked.tenants = known(r.Tenants, s.SeesTenant)
	}
	if asked.trunks != nil && len(asked.trunks) == 0 || asked.tenants != nil && len(asked.tenants) == 0 {
		return nil, nil
	}
	out := list[:0]
	for _, x := range list {
		x, ok := x.and(&asked)
		if !ok {
			continue
		}
		if err := x.choose(r.By); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// Divides tells whether the statistics that a scope allows are kept by
// something: those of a trunk are not by destination, for example.
func Divides(s access.Scope, by string) bool {
	_, err := partsOf(&Request{Identity: &access.Identity{Scope: s}, By: by})
	return err == nil
}

func some(names []string) filter {
	if len(names) == 0 {
		return nil
	}
	return names
}

// limitsOf returns the limits, without one that allows all that another one
// does.
func limitsOf(s access.Scope) (out []access.Limits) {
	of := func(l access.Limits) access.Scope {
		x, _ := access.Limit(l.Tenants, l.Trunks, l.Nodes) // it came from there
		return x
	}
	for i, l := range s.Limits() {
		if !slices.ContainsFunc(s.Limits()[i+1:], func(o access.Limits) bool { return of(l).Contains(of(o)) }) &&
			!slices.ContainsFunc(out, func(o access.Limits) bool { return of(l).Contains(of(o)) }) {
			out = append(out, l)
		}
	}
	return out
}

// and returns the rows that both have. A call between two tenants, or two
// trunks, that each of two limits allows for another one of them is not in
// any such row.
func (p part) and(o *part) (_ part, ok bool) {
	out := p
	for _, x := range []struct {
		to       *filter
		one, two filter
	}{{&out.nodes, p.nodes, o.nodes}, {&out.trunks, p.trunks, o.trunks}, {&out.destinations, p.destinations, o.destinations}, {&out.tenants, p.tenants, o.tenants}} {
		if *x.to, ok = x.one.and(x.two); !ok {
			return part{}, false
		}
	}
	return out, true
}

// choose finds the scope whose rows have what a part needs.
func (p *part) choose(by string) error {
	node, trunk := by == ByNode || p.nodes != nil, by == ByTrunk || p.trunks != nil
	destination := by == ByDestination || p.destinations != nil
	p.byTenant = by == ByTenant || p.tenants != nil
	switch {
	case trunk && destination:
		return invalid("statistics are not kept for a trunk with a destination; the search finds those calls")
	case p.byTenant && node && trunk:
		return invalid("statistics are not kept for a tenant with a node and a trunk; the search finds those calls")
	case p.byTenant && node && destination:
		return invalid("statistics are not kept for a tenant with a node and a destination; the search finds those calls")
	case trunk && node:
		p.scope = writeq.ScopeNodeTrunk
	case trunk:
		p.scope = writeq.ScopeTrunk
	case destination && node:
		p.scope = writeq.ScopeNodeDestination
	case destination:
		p.scope = writeq.ScopeDestination
	case node:
		p.scope = writeq.ScopeNode
	default:
		p.scope = writeq.ScopeTotal
	}
	return nil
}

// has tells whether a row is one of the part.
func (p *part) has(k *Key) bool {
	any := func(f filter, name string) bool { return f == nil || slices.Contains(f, name) }
	return k.Scope == p.scope && (k.Tenant != "") == p.byTenant && any(p.nodes, k.Node) && any(p.trunks, k.Trunk) && any(p.destinations, k.Destination) && any(p.tenants, k.Tenant)
}

// first tells whether no part before one has a row, so that it counts once.
func first(list []part, i int, k *Key) bool {
	return !slices.ContainsFunc(list[:i], func(p part) bool { return p.has(k) })
}

// in tells whether a row that was not written yet is one of the parts.
func in(list []part, k *Key) bool {
	return slices.ContainsFunc(list, func(p part) bool { return p.has(k) })
}

// read is the part of the storage that has it.
func (p *plan) read(x *part, from, to time.Time) storage.QualityRange {
	return storage.QualityRange{
		Quarters: p.quarters, From: from, To: to, Scope: x.scope, Nodes: x.nodes, Trunks: x.trunks, Destinations: x.destinations, Tenants: x.tenants, ByTenant: x.byTenant,
		Access: p.r.Identity.Scope,
	}
}

// page are the parts with only the groups of a page.
func (p *plan) page(groups []Group) (out []part) {
	if len(groups) == 0 {
		return nil
	}
	var only part
	switch names := names(groups); p.r.By {
	case ByTrunk:
		only.trunks = names
	case ByDestination:
		only.destinations = names
	case ByNode:
		only.nodes = names
	case ByTenant:
		only.tenants = names
	}
	for _, x := range p.parts {
		if both, ok := x.and(&only); ok {
			out = append(out, both)
		}
	}
	return out
}

// several tells whether a group can have the rows of more than one place,
// and twice whether a call can be in more than one of them.
func (p *plan) several() (several, twice bool) {
	for i := range p.parts {
		x := &p.parts[i]
		// The rows of a trunk are of one tenant each, except when a call
		// changes hands with it.
		many := func(f filter, by string) bool { return p.r.By != by && f != nil && len(f) > 1 }
		several = several || many(x.nodes, ByNode) || many(x.trunks, ByTrunk) || many(x.destinations, ByDestination) || many(x.tenants, ByTenant)
		twice = twice || many(x.trunks, ByTrunk) || many(x.tenants, ByTenant) && x.scope != writeq.ScopeTrunk
	}
	return several || len(p.parts) > 1, twice || len(p.parts) > 1
}

// place tells the rows of a group apart.
func place(k *Key) string {
	return strings.Join([]string{k.Node, k.Trunk, k.Destination, k.Tenant}, "\x00")
}
