// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Requires tells whether every match of q meets a condition that ok
// accepts: one beside the others, or one in every branch of an OR.
func (q *Query) Requires(ok func(*Condition) bool) bool { return q.Root != nil && q.Root.requires(ok) }

func (n *Node) requires(ok func(*Condition) bool) bool {
	switch n.Kind {
	case Test:
		return ok(n.Cond)
	case And:
		for _, k := range n.Nodes {
			if k.requires(ok) {
				return true
			}
		}
	case Or:
		for _, k := range n.Nodes {
			if !k.requires(ok) {
				return false
			}
		}
		return true
	}
	return false
}

// Exact tells whether q asks for an exact number or Call-ID, which may be
// searched over every stored day (FR-005).
func (q *Query) Exact() bool {
	return q.Requires(func(c *Condition) bool {
		return c.Op == OpEqual && (c.Field.Type == TypeNumber || c.Field.Name == "callid")
	})
}

// Indexed tells whether an index of the stored calls leads the search.
func (q *Query) Indexed() bool { return q.Requires((*Condition).Indexed) }

// Indexed tells whether an index answers the condition alone.
func (c *Condition) Indexed() bool {
	switch {
	case !c.Field.Indexed || c.Op == OpNone || c.Op == OpContains:
		return false
	case c.Field.Type == TypeNumber:
		return c.Digits
	case c.Field.Name == "callid", c.Field.Name == "group", c.Field.name:
		return c.Op == OpEqual
	}
	return true
}

// Forms returns the other form that the definitions give to the digits of a
// side, `caller` or `callee`, and false when there is none (006 R-10).
type Forms func(side, digits string) (string, bool)

// WithForms returns q so that an exact number is looked for as it was written
// and also in its other form. Without forms it is q.
func (q *Query) WithForms(form Forms) *Query {
	if q.Root == nil || form == nil {
		return q
	}
	out := *q
	out.Root = q.Root.withForms(form)
	return &out
}

func (n *Node) withForms(form Forms) *Node {
	if n.Kind != Test {
		out := &Node{Kind: n.Kind}
		for _, k := range n.Nodes {
			k = k.withForms(form)
			if k.Kind == Or && n.Kind == Or {
				out.Nodes = append(out.Nodes, k.Nodes...)
			} else {
				out.Nodes = append(out.Nodes, k)
			}
		}
		return out
	}
	c := n.Cond
	if c.Op != OpEqual || !c.Digits {
		return n
	}
	out := &Node{Kind: Or, Nodes: []*Node{n}}
	for _, x := range [...][2]string{{"from", "caller"}, {"to", "callee"}} {
		if c.Field.Name != x[0] && c.Field.Name != "number" {
			continue
		}
		if to, ok := form(x[1], c.Text); ok {
			other := *c
			other.Field, other.Text, other.fold = Lookup(x[0]), to, to
			out.Nodes = append(out.Nodes, &Node{Kind: Test, Cond: &other})
		}
	}
	if len(out.Nodes) == 1 {
		return n
	}
	return out
}

// Conditions calls fn for every condition of q, in order.
func (q *Query) Conditions(fn func(*Condition)) {
	var walk func(n *Node)
	walk = func(n *Node) {
		if n.Kind == Test {
			fn(n.Cond)
		}
		for _, k := range n.Nodes {
			walk(k)
		}
	}
	if q.Root != nil {
		walk(q.Root)
	}
}

// And returns the calls of q that also meet the other one, which was read for
// the same place.
func (q *Query) And(o *Query) *Query {
	out := *q
	switch {
	case o.Root == nil:
	case q.Root == nil:
		out.Root = o.Root
	default:
		out.Root = join(And, []*Node{q.Root, o.Root})
	}
	return &out
}

// NotMeasured lists the fields of q that this version does not measure.
func (q *Query) NotMeasured() []string {
	out, seen := []string{}, map[string]bool{}
	q.Conditions(func(c *Condition) {
		if !c.Field.Measured && !seen[c.Field.Name] {
			seen[c.Field.Name] = true
			out = append(out, c.Field.Name)
		}
	})
	return out
}

// String writes q in one form: two texts with the same meaning give the
// same one, and parsing it gives the same tree.
func (q *Query) String() string {
	if q.Root == nil {
		return ""
	}
	var b strings.Builder
	q.Root.write(&b)
	return b.String()
}

func (n *Node) write(b *strings.Builder) {
	group := func(k *Node, parentheses bool) {
		if parentheses {
			b.WriteByte('(')
		}
		k.write(b)
		if parentheses {
			b.WriteByte(')')
		}
	}
	switch n.Kind {
	case Test:
		n.Cond.write(b)
	case Not:
		b.WriteByte('-')
		group(n.Nodes[0], n.Nodes[0].Kind != Test)
	case And:
		for i, k := range n.Nodes {
			if i > 0 {
				b.WriteByte(' ')
			}
			group(k, k.Kind == Or)
		}
	case Or:
		for i, k := range n.Nodes {
			if i > 0 {
				b.WriteString(" OR ")
			}
			group(k, false)
		}
	}
}

func (c *Condition) write(b *strings.Builder) {
	b.WriteString(c.Field.Name)
	b.WriteByte(':')
	switch c.Op {
	case OpNone:
		b.WriteString("none")
		return
	case OpExists:
		b.WriteString(quote(c.Header))
		return
	case OpGreater:
		b.WriteByte('>')
	case OpGreaterEqual:
		b.WriteString(">=")
	case OpLess:
		b.WriteByte('<')
	case OpLessEqual:
		b.WriteString("<=")
	}
	switch c.Field.Type {
	case TypeInteger, TypeDecimal, TypeDuration, TypeTime:
		b.WriteString(c.number(0))
		if c.Op == OpRange {
			b.WriteString("..")
			b.WriteString(c.number(1))
		}
		return
	case TypeAddress:
		if c.Op == OpEqual {
			b.WriteString(c.Block.Addr().String())
		} else {
			b.WriteString(c.Block.String())
		}
		return
	}
	switch {
	case c.Header != "":
		b.WriteString(quote(c.Header + "=" + c.Text))
	case c.Field.Name == "release" && c.Text == "":
		b.WriteString(strconv.FormatInt(c.Int[0], 10))
	case c.Op == OpPrefix:
		b.WriteString(c.Text + "*")
	case c.Op == OpSuffix:
		b.WriteString("*" + c.Text)
	case c.Op == OpContains && c.Field.Name != "ua":
		b.WriteString("*" + c.Text + "*")
	default:
		b.WriteString(quote(c.Text))
	}
}

func (c *Condition) number(i int) string {
	n := c.Int[i]
	switch c.Field.Type {
	case TypeInteger:
		return strconv.FormatInt(n, 10)
	case TypeDecimal:
		return strconv.FormatFloat(c.Dec[i], 'f', -1, 64)
	case TypeTime:
		return time.UnixMicro(n).UTC().Format(time.RFC3339Nano)
	}
	switch {
	case n%1_000_000 == 0:
		return strconv.FormatInt(n/1_000_000, 10) + "s"
	case n%1000 == 0:
		return strconv.FormatInt(n/1000, 10) + "ms"
	}
	return strings.TrimRight(fmt.Sprintf("%d.%03d", n/1000, n%1000), "0") + "ms"
}

// quote writes a value as a word when it reads back as the same value.
func quote(s string) string {
	plain := s != "" && lower(s) != "none"
	for i := range len(s) {
		c := s[i]
		if ends(c) || c == '"' || c == '*' || c == '.' && i+1 < len(s) && s[i+1] == '.' || i == 0 && (c == '<' || c == '>') {
			plain = false
		}
	}
	if plain {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
