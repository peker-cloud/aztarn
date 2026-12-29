// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Visible tells whether somebody can see an alert: whoever has a limit, only
// those about a tenant, trunk or node of theirs. One about everything, a
// destination group or Aztarn itself is not theirs, because its numbers are
// also of others (R-17).
func (a *Alert) Visible(s access.Scope) bool {
	if s.All() {
		return true
	}
	trunk, node, tenant := a.Object.places()
	p := access.Places{Tenants: [2]string{tenant}, Trunks: [2]string{trunk}}
	if node != "" {
		p.Nodes = []string{node}
	}
	return s.Allows(p)
}

// Withhold takes away the links that name a trunk, node or tenant of others:
// the search of a rule can have several, and the alert is about one.
func (a *Alert) Withhold(s access.Scope) {
	if s.All() {
		return
	}
	if !a.Link.seenBy(s) {
		a.Link = Link{}
	}
	if a.HighestLink != nil && !a.HighestLink.seenBy(s) {
		a.HighestLink = nil
	}
}

func (l *Link) seenBy(s access.Scope) bool {
	place := query.Calls
	switch l.Kind {
	case LinkState:
		return false // it is about the whole installation
	case LinkLive:
		place = query.Live
	case LinkSearch:
	default:
		return true
	}
	q, err := query.Parse(l.Query, place)
	if err != nil {
		return false
	}
	ok := true
	q.Conditions(func(c *query.Condition) {
		if c.Op == query.OpNone {
			return
		}
		switch c.Field.Name {
		case "tenant":
			ok = ok && s.SeesTenant(c.Text)
		case "trunk", "trunk.in", "trunk.out":
			ok = ok && s.SeesTrunk(c.Text)
		case "node", "node.first":
			ok = ok && s.SeesNode(c.Text)
		}
	})
	return ok
}
