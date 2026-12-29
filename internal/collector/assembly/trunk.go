// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assembly

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/definitions/numbers"
	"github.com/peker-cloud/aztarn/internal/definitions/trunk"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Names gives the calls their trunks, the form of their numbers and their
// destination group, by the definitions in use (006 R-09, R-10). The shards
// share it.
type Names struct {
	set     func() *definitions.Set
	trunks  definitions.Derived[*trunk.Matcher]
	numbers definitions.Derived[*numbers.Rules]
}

// NewNames returns Names that follow the definitions that set returns.
func NewNames(set func() *definitions.Set) *Names {
	n := &Names{set: set}
	n.trunks.Make, n.numbers.Make = trunk.Compile, numbers.Compile
	return n
}

// Trunks returns those in use.
func (n *Names) Trunks() *trunk.Matcher { return n.trunks.Of(n.set()) }

// Numbers returns the rules in use.
func (n *Names) Numbers() *numbers.Rules { return n.numbers.Of(n.set()) }

// Forms implements query.Forms with the general rules.
func (n *Names) Forms(side, digits string) (string, bool) { return n.Numbers().Written(side, digits) }

// Named is what the definitions say of a call. What it does not have is
// empty.
type Named struct {
	TrunkIn, TrunkOut string
	Caller, Callee    string // digits, as the rules write them
	Destination       string
	Tenant, TenantOut string // the second one only when it is another one
}

// named has the state of the call for which Named was made.
type named struct {
	Named
	set         *definitions.Set
	hops, nodes int
}

// Named returns the trunks and numbers of the call.
func (c *Call) Named() Named { return c.named.Named }

// name gives a call its names again when it has other messages or the
// definitions changed.
func (s *Shard) name(c *Call) {
	if s.d.Names == nil {
		return
	}
	set := s.d.Names.set()
	if n := &c.named; n.set != set || n.hops != len(c.Hops) || n.nodes != len(c.Nodes) {
		c.named = named{s.d.Names.of(c, set), set, len(c.Hops), len(c.Nodes)}
	}
}

func (n *Names) of(c *Call, set *definitions.Set) (out Named) {
	if m := n.trunks.Of(set); !m.Empty() {
		out.TrunkIn, out.TrunkOut = m.Find(c.path())
	}
	first := ""
	if len(c.Hops) > 0 {
		first = c.Hops[0].First().Node
	}
	out.Tenant, out.TenantOut = set.TenantsOf(out.TrunkIn, out.TrunkOut, first)
	r := n.numbers.Of(set)
	if d, ok := query.Digits(UserPart(c.FromURI)); ok {
		out.Caller = r.Normalize(definitions.SideCaller, d, out.TrunkIn, out.TrunkOut)
	}
	if d, ok := query.Digits(UserPart(c.ToURI)); ok {
		out.Callee = r.Normalize(definitions.SideCallee, d, out.TrunkIn, out.TrunkOut)
		out.Destination = r.Destination(out.Callee)
	}
	return out
}

// path is the way of the initial INVITE, with the branches that were
// answered.
func (c *Call) path() []trunk.Hop {
	invites := c.InitialInvites()
	if len(invites) == 0 {
		return nil
	}
	var answered []string
	for _, h := range c.Hops {
		if !h.IsRequest && h.Key.CSeqMethod == "INVITE" && h.Key.Status/100 == 2 && h.Key.CSeq == invites[0].Key.CSeq {
			answered = append(answered, h.Key.Branch)
		}
	}
	out := make([]trunk.Hop, len(invites))
	for i, h := range invites {
		o := h.First()
		out[i] = trunk.Hop{Src: o.Src, Dst: o.Dst, Raw: o.Raw, Answered: slices.Contains(answered, h.Key.Branch), Nodes: make([]string, len(h.Observations))}
		for j := range h.Observations {
			out[i].Nodes[j] = h.Observations[j].Node
		}
	}
	return out
}
