// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package access

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access/places"
)

// MaxNames bounds each list of a limit (data-model.md Limits).
const MaxNames = 100

// Limits are what somebody is limited to. They add up: something is allowed
// when one of the names has to do with it. Each list is sorted, without
// repetition.
type Limits struct{ Tenants, Trunks, Nodes []string }

// Places are where a call was, as far as limits are concerned: at most two
// tenants and two trunks, empty when there is none, and the nodes that
// observed it.
type Places = places.Places

// Scope is what an identity can see. The zero value sees nothing, so a
// reading function that gets no scope returns nothing. It is written by the
// functions of this file, and cannot be changed.
type Scope struct {
	all bool
	// limits have to allow all of them: those of a token and of its owner
	// stay apart, because a tenant and a node cannot be compared.
	limits []Limits
	// tenants and trunks are the names that can be shown and searched. When
	// named is false, all of them can.
	named           bool
	tenants, trunks []string
	nodes           []string // that can be shown in a list
}

// Everything is the scope without a limit.
func Everything() Scope { return Scope{all: true} }

// ErrLimits refuses a limit.
var ErrLimits = errors.New("access: each list of a limit has at most 100 names, and none is empty")

// Limit returns the scope of a person or token with these limits. Without
// any it is everything.
func Limit(tenants, trunks, nodes []string) (Scope, error) {
	var l Limits
	for _, x := range []struct {
		to   *[]string
		from []string
	}{{&l.Tenants, tenants}, {&l.Trunks, trunks}, {&l.Nodes, nodes}} {
		n := slices.Clone(x.from)
		slices.Sort(n)
		n = slices.Compact(n)
		if len(n) > MaxNames || len(n) > 0 && n[0] == "" {
			return Scope{}, ErrLimits
		}
		*x.to = n
	}
	if len(tenants)+len(trunks)+len(nodes) == 0 {
		return Everything(), nil
	}
	s := Scope{limits: []Limits{l}}
	return s.Named(nil), nil
}

// Nodes returns the scope of who only sees what some nodes observed.
func Nodes(names ...string) (Scope, error) {
	if len(names) == 0 {
		return Scope{}, ErrLimits
	}
	return Limit(nil, nil, names)
}

// And returns the scope of what both allow.
func (s Scope) And(o Scope) Scope {
	switch {
	case s.all:
		return o
	case o.all:
		return s
	case len(s.limits) == 0 || len(o.limits) == 0:
		return Scope{}
	}
	return Scope{limits: slices.Concat(s.limits, o.limits)}.Named(nil)
}

// Named returns the scope knowing what each tenant has. Who is limited to
// tenants or trunks can only read the names of theirs (008 FR-020). Until
// this is called, that is what the limits name themselves. A limit by nodes
// does not keep customers apart, and hides no name of a trunk or tenant.
func (s Scope) Named(has func(tenant string) (trunks, nodes []string)) Scope {
	s.named, s.tenants, s.trunks, s.nodes = false, nil, nil, nil
	for i := range s.limits {
		l := &s.limits[i]
		trunks, nodes := l.Trunks, l.Nodes
		if has != nil && len(l.Tenants) > 0 {
			trunks, nodes = slices.Clone(trunks), slices.Clone(nodes)
			for _, t := range l.Tenants {
				x, y := has(t)
				trunks, nodes = append(trunks, x...), append(nodes, y...)
			}
			for _, x := range []*[]string{&trunks, &nodes} {
				slices.Sort(*x)
				*x = slices.Compact(*x)
			}
		}
		if i == 0 {
			s.nodes = nodes
		} else {
			s.nodes = common(s.nodes, nodes)
		}
		switch {
		case len(l.Tenants)+len(l.Trunks) == 0:
		case !s.named:
			s.named, s.tenants, s.trunks = true, l.Tenants, trunks
		default:
			s.tenants, s.trunks = common(s.tenants, l.Tenants), common(s.trunks, trunks)
		}
	}
	return s
}

func common(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(x string) bool { return !has(b, x) })
}

func has(sorted []string, name string) bool {
	if name == "" {
		return false
	}
	_, ok := slices.BinarySearch(sorted, name)
	return ok
}

// All tells whether there is no limit.
func (s Scope) All() bool { return s.all }

// Limits returns the limits, which have to allow all of them; none for
// everything, and for nothing. They are not to be changed.
func (s Scope) Limits() []Limits { return s.limits }

// OnlyNodes returns the nodes that every limit has, when all of them only
// have nodes.
func (s Scope) OnlyNodes() (names []string, ok bool) {
	for i := range s.limits {
		l := &s.limits[i]
		if len(l.Tenants)+len(l.Trunks) > 0 {
			return nil, false
		}
		if i == 0 {
			names = slices.Clone(l.Nodes)
		} else {
			names = common(names, l.Nodes)
		}
	}
	return names, len(s.limits) > 0
}

// Key is a text that only scopes with the same limits have.
func (s Scope) Key() string {
	if s.all {
		return "*"
	}
	var b strings.Builder
	for _, l := range s.limits {
		for _, x := range [][]string{l.Tenants, l.Trunks, l.Nodes, s.tenants, s.trunks, s.nodes} {
			for _, n := range x {
				b.WriteString(strconv.Quote(n))
			}
			b.WriteByte('/')
		}
		b.WriteByte('&')
	}
	return b.String()
}

// NamedKey is Key for who also keeps names: it is another one when a tenant
// has other trunks or nodes.
func (s Scope) NamedKey() string {
	return strings.Join([]string{s.Key(), strings.Join(s.tenants, "\x01"), strings.Join(s.trunks, "\x01"), strings.Join(s.nodes, "\x01")}, "\x02")
}

// allows tells whether every limit allows something.
func (s *Scope) allows(one func(*Limits) bool) bool {
	if s.all {
		return true
	}
	for i := range s.limits {
		if !one(&s.limits[i]) {
			return false
		}
	}
	return len(s.limits) > 0
}

// Allows tells whether a call can be seen. Its cost is that of the names of
// the call: every live call is tested for every subscriber.
func (s Scope) Allows(p Places) bool {
	return s.allows(func(l *Limits) bool {
		return has(l.Tenants, p.Tenants[0]) || has(l.Tenants, p.Tenants[1]) || has(l.Trunks, p.Trunks[0]) || has(l.Trunks, p.Trunks[1]) ||
			len(l.Nodes) > 0 && slices.ContainsFunc(p.Nodes, func(n string) bool { return has(l.Nodes, n) })
	})
}

// AllowsNode tells whether what one node observed outside calls can be seen.
// It has neither a trunk nor a tenant.
func (s Scope) AllowsNode(node string) bool {
	return s.allows(func(l *Limits) bool { return has(l.Nodes, node) })
}

// SeesAllNames tells whether no name of a trunk or tenant is hidden.
func (s Scope) SeesAllNames() bool { return s.all || len(s.limits) > 0 && !s.named }

// SeesTrunk tells whether the name of a trunk can be shown.
func (s Scope) SeesTrunk(name string) bool { return s.SeesAllNames() || has(s.trunks, name) }

// SeesTenant tells whether the name of a tenant can be shown.
func (s Scope) SeesTenant(name string) bool { return s.SeesAllNames() || has(s.tenants, name) }

// SeesNode tells whether a node can be shown in a list of them. A call that
// can be seen has the names of all its nodes.
func (s Scope) SeesNode(name string) bool { return s.all || has(s.nodes, name) }

// Names returns the trunks and tenants whose names can be shown, for who does
// not see all of them. They are not to be changed.
func (s Scope) Names() (tenants, trunks []string) { return s.tenants, s.trunks }

// Contains tells whether whoever has s sees everything that o allows. It can
// be false when the names are different but mean the same.
func (s Scope) Contains(o Scope) bool {
	if s.all || !o.all && len(o.limits) == 0 {
		return true
	}
	if o.all || len(s.limits) == 0 {
		return false
	}
	within := func(a, b []string) bool {
		return !slices.ContainsFunc(a, func(x string) bool { return !has(b, x) })
	}
	return s.allows(func(l *Limits) bool {
		return slices.ContainsFunc(o.limits, func(m Limits) bool {
			return within(m.Tenants, l.Tenants) && within(m.Trunks, l.Trunks) && within(m.Nodes, l.Nodes)
		})
	})
}
