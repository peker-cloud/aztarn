// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"slices"
	"sync/atomic"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Legs are the calls that `group:` finds. No stored value answers it: the
// links lead to them, so whoever runs the query resolves it before
// (007 R-14). It can be read while Set runs.
type Legs struct {
	Of string // the identifier in the query

	list atomic.Pointer[[]string]
}

// Set replaces the calls.
func (l *Legs) Set(calls []string) { l.list.Store(&calls) }

// All returns the calls. The caller must not change them.
func (l *Legs) All() []string {
	if p := l.list.Load(); p != nil {
		return *p
	}
	return nil
}

// Has tells whether a call is one of them.
func (l *Legs) Has(call string) bool { return slices.Contains(l.All(), call) }

// WithLegs returns q with the calls of each `group:`, which find gives by the
// identifier. Without that condition it is q.
func (q *Query) WithLegs(find func(call string) ([]string, error)) (*Query, error) {
	if q.Root == nil || !q.asks("group") {
		return q, nil
	}
	known := map[string]*Legs{}
	var walk func(n *Node) (*Node, error)
	walk = func(n *Node) (*Node, error) {
		if n.Kind == Test {
			if n.Cond.Field.Name != "group" {
				return n, nil
			}
			l := known[n.Cond.Text]
			if l == nil {
				calls, err := find(n.Cond.Text)
				if err != nil {
					return nil, err
				}
				l = &Legs{Of: n.Cond.Text}
				l.Set(calls)
				known[l.Of] = l
			}
			c := *n.Cond
			c.Legs = l
			return &Node{Kind: Test, Cond: &c}, nil
		}
		out := &Node{Kind: n.Kind, Nodes: make([]*Node, len(n.Nodes))}
		for i, k := range n.Nodes {
			var err error
			if out.Nodes[i], err = walk(k); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	root, err := walk(q.Root)
	if err != nil {
		return nil, err
	}
	out := *q
	out.Root = root
	return &out, nil
}

// Legs returns the calls of each `group:` of a query that has them, each
// once.
func (q *Query) Legs() (out []*Legs) {
	q.Conditions(func(c *Condition) {
		if c.Legs != nil && !slices.Contains(out, c.Legs) {
			out = append(out, c.Legs)
		}
	})
	return out
}

func (q *Query) asks(field string) (found bool) {
	q.Conditions(func(c *Condition) { found = found || c.Field.Name == field })
	return found
}

// group reads the identifier of a call.
func group(c *Condition, t token) *Error {
	s := lower(t.text)
	ok := len(s) == 36
	for i := 0; ok && i < len(s); i++ {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			ok = s[i] == '-'
		} else {
			ok = s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'f'
		}
	}
	if !ok {
		return t.bad(say(i18n.Key("query.error.group")), "group:018f3c2e-7d10-7a4b-9c55-1f2e3d4c5b6a")
	}
	c.Text = s
	return nil
}
