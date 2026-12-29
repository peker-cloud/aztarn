// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlgen

import (
	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Lead is a way to find the calls of a query in SQLite through indexes: the
// calls that it selects include every match. SQLite chooses the wrong index
// too often to leave the choice to it (research R-07).
type Lead struct{ parts []part }

// part is one index and the condition that it answers.
type part struct {
	index sql
	col   place
	kind  kind
	cond  *query.Condition
	names []string // instead of a condition: the column is one of them
}

// Leads returns the ways to lead q, none when no index does.
func Leads(q *query.Query) []Lead {
	if q.Root == nil {
		return nil
	}
	return leads(q.Root)
}

func leads(n *query.Node) []Lead {
	switch n.Kind {
	case query.Test:
		if l, ok := lead(n.Cond); ok {
			return []Lead{l}
		}
	case query.And: // any of them is enough
		var out []Lead
		for _, k := range n.Nodes {
			out = append(out, leads(k)...)
		}
		return out
	case query.Or: // one of every branch
		var all Lead
		for _, k := range n.Nodes {
			l := leads(k)
			if len(l) == 0 {
				return nil
			}
			all.parts = append(all.parts, l[0].parts...)
		}
		return []Lead{all}
	}
	return nil
}

// indexes of the file of calls, by column.
var indexes = map[sql]sql{
	"caller_digits": "call_caller_digits", "callee_digits": "call_callee_digits", "caller_rev": "call_caller_rev", "callee_rev": "call_callee_rev",
	"call_id": "call_call_id", "src_ip": "call_src_ip", "dst_ip": "call_dst_ip", "final_status": "call_final_status",
	"trunk": "call_trunk", "trunk_out": "call_trunk_out", "tenant": "call_tenant", "tenant_out": "call_tenant_out",
}

func lead(c *query.Condition) (l Lead, ok bool) {
	if !c.Indexed() || c.Op == query.OpBlock && (!c.Block.Addr().Is4() || c.Block.Bits() < 8) {
		return l, false
	}
	col := calls[SQLite][c.Field.Name]
	for _, p := range col.of {
		by := p.value
		if col.kind == inNumber {
			if by = p.digits; c.Op == query.OpSuffix {
				by = p.rev
			}
		}
		index, ok := indexes[by]
		if !ok {
			return l, false
		}
		l.parts = append(l.parts, part{index: index, col: p, kind: col.kind, cond: c})
	}
	return l, true
}

// ScopeLeads returns the ways to lead a search through the limits of who
// asks: one for each limit without nodes, which have no index.
func ScopeLeads(s access.Scope) (out []Lead) {
	for _, l := range s.Limits() {
		if len(l.Nodes) > 0 {
			continue
		}
		var lead Lead
		for _, f := range []struct {
			field string
			names []string
		}{{"tenant", l.Tenants}, {"trunk", l.Trunks}} {
			if len(f.names) == 0 {
				continue
			}
			for _, p := range calls[SQLite][f.field].of {
				lead.parts = append(lead.parts, part{index: indexes[p.value], col: p, names: f.names})
			}
		}
		out = append(out, lead)
	}
	return out
}

// Rows selects the row numbers that the lead finds, with parameters from
// first.
func (l Lead) Rows(first int) Filter {
	b := &builder{first: first}
	b.d = &sqlite{b}
	out := sql("")
	for i, p := range l.parts {
		if i > 0 {
			out += " UNION ALL "
		}
		out += "SELECT rowid FROM call INDEXED BY " + p.index + " WHERE "
		if p.names != nil {
			out += b.d.node(p.col.value, p.names)
		} else {
			out += b.compare(p.kind, p.col, p.cond)
		}
	}
	return Filter{SQL: string(out), Args: b.args}
}
