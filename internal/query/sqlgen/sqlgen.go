// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlgen

import (
	"math"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/query"
)

// Dialect is a database.
type Dialect uint8

// Dialects.
const (
	PostgreSQL Dialect = iota
	SQLite
)

// Filter is the condition of a statement: SQL to write after WHERE, and
// the parameters that it numbers.
type Filter struct {
	SQL  string
	Args []any
}

// Compile returns the filter for the rows that q matches within s: rows of
// calls, or of transactions when q runs on those. Its parameters start at
// first. Without a scope nothing passes, whatever q is.
func Compile(d Dialect, q *query.Query, s access.Scope, first int) Filter {
	b := &builder{first: first, who: s}
	b.d = newDialect(d, b)
	b.columns = columnsOf(d, q.Place)
	sql := "(" + b.scope(s) + ")"
	if q.Root != nil {
		sql += " AND (" + b.holds(q.Root) + ")"
	}
	return Filter{SQL: string(sql), Args: b.args}
}

// CompileCounts returns the filter for the counts of calls per minute that s
// allows: those that have to do with one of its names.
func CompileCounts(d Dialect, s access.Scope, first int) Filter {
	b := &builder{first: first, who: s, columns: counts}
	b.d = newDialect(d, b)
	return Filter{SQL: "(" + string(b.scope(s)) + ")", Args: b.args}
}

// sql is a part of a statement. Only constants, numbers of parameters and
// other parts become one: a text of a query or scope is always a parameter.
type sql string

// dialect writes what differs between the databases.
type dialect interface {
	arg(v any) sql
	// fold is a text in lower case, only for A to Z.
	fold(x sql) sql
	// text compares a text with a parameter.
	text(x sql, op query.Operator, value string) sql
	// digits compares a column of digits, or its reverse, so that an index
	// can be used.
	digits(col, rev sql, op query.Operator, value string) sql
	block(col sql, c *query.Condition) sql
	// any tells whether an element of a list matches.
	any(col sql, c *query.Condition) sql
	filled(col sql) sql // the list has elements
	real(x sql) sql
	nodes(col sql, names []string) sql // the list has one of names
	node(col sql, names []string) sql  // the column is one of names
	calls(col sql, uuids []string) sql // the column is one of these identifiers
}

type builder struct {
	d       dialect
	columns map[string]column
	who     access.Scope
	first   int
	args    []any
}

// add keeps a parameter and returns its number.
func (b *builder) add(v any) sql {
	b.args = append(b.args, v)
	return sql(strconv.Itoa(b.first + len(b.args) - 1))
}

func (b *builder) scope(s access.Scope) sql {
	if s.All() {
		return "TRUE"
	}
	out := sql("")
	for _, l := range s.Limits() {
		if out != "" {
			out += " AND "
		}
		out += "(" + b.limit(l) + ")"
	}
	if out == "" {
		return "FALSE"
	}
	return out
}

// limit is what one of the limits allows. Traffic outside calls has neither
// a trunk nor a tenant.
func (b *builder) limit(l access.Limits) (out sql) {
	or := func(x sql) {
		if out != "" {
			out += " OR "
		}
		out += x
	}
	for _, f := range []struct {
		field string
		names []string
	}{{"tenant", l.Tenants}, {"trunk", l.Trunks}, {"node", l.Nodes}} {
		col := b.columns[f.field]
		for _, p := range col.of {
			switch {
			case len(f.names) == 0:
			case col.kind == inList:
				or(b.d.nodes(p.value, f.names))
			default:
				or(b.d.node(p.value, f.names))
			}
		}
	}
	if out == "" {
		return "FALSE"
	}
	return out
}

// holds is true for the rows for which n is true. SQL's own NOT is not
// used on a condition: fails says when it is false, and a row for which it
// is neither passes none of them (research R-02).
func (b *builder) holds(n *query.Node) sql {
	switch n.Kind {
	case query.And:
		return b.join(n.Nodes, " AND ", b.holds)
	case query.Or:
		return b.join(n.Nodes, " OR ", b.holds)
	case query.Not:
		return b.fails(n.Nodes[0])
	}
	if n.Cond.Header != "" {
		return "TRUE" // the messages decide, which a deep search reads
	}
	present, match := b.condition(n.Cond)
	if n.Cond.Op == query.OpNone {
		if known := b.columns[n.Cond.Field.Name].known; known != "" {
			return "(" + known + " AND NOT " + present + ")"
		}
		if n.Cond.Field.Name == "tenant" && !b.who.SeesAllNames() {
			return "FALSE" // calls without a tenant are for who has no limit
		}
		return "NOT " + present
	}
	return match
}

func (b *builder) fails(n *query.Node) sql {
	switch n.Kind {
	case query.And:
		return b.join(n.Nodes, " OR ", b.fails)
	case query.Or:
		return b.join(n.Nodes, " AND ", b.fails)
	case query.Not:
		return b.holds(n.Nodes[0])
	}
	present, match := b.condition(n.Cond)
	if n.Cond.Op == query.OpNone {
		return present
	}
	return "(" + present + " AND " + match + " IS NOT TRUE)"
}

func (b *builder) join(nodes []*query.Node, with sql, each func(*query.Node) sql) sql {
	out := sql("(")
	for i, n := range nodes {
		if i > 0 {
			out += with
		}
		out += each(n)
	}
	return out + ")"
}

// kind is how a column holds the values of a field.
type kind uint8

const (
	inText   kind = iota // compared as it is, or folded
	inNumber             // text with digits beside it
	inDigits             // text with an expression for its digits
	inBlock
	inInteger
	inMillis
	inMicros
	inTime
	inReal
	inList
	inFlag
	inRank // from the position of the value in the list of the field on
	inRelease
	inCalls // the calls that a condition was resolved to
)

// column is where the values of a field are. A field with two sides has two
// of them: it is absent when neither is known.
type column struct {
	kind kind
	of   []place
	// known, when it is not empty, is whether an absent value says something.
	known sql
	// names tells that the values are names that the scope can hide.
	names names
}

// names is whose names a column has.
type names uint8

const (
	ofNobody names = iota
	ofTrunks
	ofTenants
)

// place is one value: an expression, and those of its digits.
type place struct {
	value       sql
	digits, rev sql
}

// condition returns when the field is present and when the condition is
// true. match can be NULL where it is not true.
func (b *builder) condition(c *query.Condition) (present, match sql) {
	col, ok := b.columns[c.Field.Name]
	if !ok { // the parser refuses fields that do not work here
		return "FALSE", "FALSE"
	}
	none := c.Op == query.OpNone
	if col.kind == inRelease {
		cause, by := col.of[0].value, col.of[1].value
		switch {
		case none:
			return "(" + cause + " IS NOT NULL OR " + by + " IS NOT NULL)", ""
		case c.Text == "":
			return "(" + cause + " IS NOT NULL)", "(" + cause + " = " + b.d.arg(c.Int[0]) + ")"
		}
		return "(" + by + " IS NOT NULL)", "(" + b.d.text(by, query.OpEqual, c.Text) + ")"
	}
	present, match = "(", "("
	for i, p := range col.of {
		if i > 0 {
			present, match = present+" OR ", match+" OR "
		}
		if col.kind == inList {
			present += b.d.filled(p.value)
		} else {
			present += p.value + " IS NOT NULL"
		}
		if !none {
			match += b.visible(col.names, p, b.compare(col.kind, p, c))
		}
	}
	return present + ")", match + ")"
}

// visible adds to a comparison that the name can be shown to who asks: a
// search by another one finds nothing, as if it did not exist (008 FR-020).
func (b *builder) visible(of names, p place, compared sql) sql {
	if of == ofNobody || b.who.SeesAllNames() {
		return compared
	}
	list, trunks := b.who.Names()
	if of == ofTrunks {
		list = trunks
	}
	return "(" + b.d.node(p.value, list) + " AND " + compared + ")"
}

func (b *builder) compare(k kind, p place, c *query.Condition) sql {
	switch k {
	case inNumber, inDigits:
		switch {
		case !c.Digits:
			return b.d.text(b.d.fold(p.value), c.Op, c.Compared())
		case k == inDigits:
			return b.d.text(p.digits, c.Op, c.Text)
		}
		return b.d.digits(p.digits, p.rev, c.Op, c.Text)
	case inText:
		if c.CaseSensitive() || c.Field.Type == query.TypeEnum {
			return b.d.text(p.value, c.Op, c.Text)
		}
		return b.d.text(b.d.fold(p.value), c.Op, c.Compared())
	case inBlock:
		return b.d.block(p.value, c)
	case inInteger, inMicros:
		return b.measure(p.value, c.Op, c.Int[0], c.Int[1])
	case inMillis:
		return b.millis(p.value, c)
	case inTime:
		return b.measure(p.value, c.Op, time.UnixMicro(c.Int[0]).UTC(), time.UnixMicro(c.Int[1]).UTC())
	case inReal:
		return b.measure(p.value, c.Op, c.Dec[0], c.Dec[1])
	case inList:
		return b.d.any(p.value, c)
	case inFlag:
		if c.Text == "yes" {
			return p.value
		}
		return "NOT " + p.value
	case inCalls:
		if c.Legs == nil || len(c.Legs.All()) == 0 {
			return "FALSE"
		}
		return b.d.calls(p.value, c.Legs.All())
	case inRank:
		for i, v := range c.Field.Values {
			if v == c.Text {
				return p.value + " >= " + b.d.arg(int64(i+1))
			}
		}
	}
	return "FALSE"
}

func (b *builder) measure(x sql, op query.Operator, low, high any) sql {
	switch op {
	case query.OpGreater:
		return x + " > " + b.d.arg(low)
	case query.OpGreaterEqual:
		return x + " >= " + b.d.arg(low)
	case query.OpLess:
		return x + " < " + b.d.arg(low)
	case query.OpLessEqual:
		return x + " <= " + b.d.arg(low)
	case query.OpRange:
		return "(" + x + " >= " + b.d.arg(low) + " AND " + x + " <= " + b.d.arg(high) + ")"
	}
	return x + " = " + b.d.arg(low)
}

// millis compares a column in milliseconds with microseconds: the limits
// are rounded towards the values that pass.
func (b *builder) millis(x sql, c *query.Condition) sql {
	low, high := c.Int[0]/1000, c.Int[1]/1000
	up := (c.Int[0] + 999) / 1000
	switch c.Op {
	case query.OpEqual:
		if up != low {
			low = math.MinInt64 // no whole millisecond is equal
		}
	case query.OpGreaterEqual, query.OpLess, query.OpRange:
		low = up
	}
	return b.measure(x, c.Op, low, high)
}
