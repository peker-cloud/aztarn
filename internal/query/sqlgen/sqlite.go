// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlgen

import (
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/query"
)

// Functions that the SQLite backend registers for the statements of this
// package.
const (
	// FuncInBlock (address, first address, bits) is 1 for an address in a
	// block, 0 for another and NULL for NULL.
	FuncInBlock = "aztarn_in_block"
	// FuncUser is the user part of a SIP or tel address, or NULL.
	FuncUser = "aztarn_user"
	// FuncDigits is the digits of a user part, or NULL.
	FuncDigits = "aztarn_digits"
)

type sqlite struct{ b *builder }

func (d *sqlite) arg(v any) sql {
	switch x := v.(type) {
	case netip.Addr:
		v = x.String()
	case time.Time:
		v = x.UnixMicro()
	}
	return "?" + d.b.add(v)
}

// SQLite's lower changes only A to Z.
func (d *sqlite) fold(x sql) sql { return "lower(" + x + ")" }

func (d *sqlite) text(x sql, op query.Operator, value string) sql {
	switch a := d.arg(value); op {
	case query.OpPrefix:
		return "instr(" + x + ", " + a + ") = 1"
	case query.OpSuffix:
		return "substr(" + x + ", -length(" + a + ")) = " + a
	case query.OpContains:
		return "instr(" + x + ", " + a + ") > 0"
	default:
		return x + " = " + a
	}
}

func (d *sqlite) digits(col, rev sql, op query.Operator, value string) sql {
	switch op {
	case query.OpSuffix:
		col, value = rev, reverse(value)
	case query.OpPrefix:
	default:
		return d.text(col, op, value)
	}
	return d.between(col, value)
}

// between selects the texts that start with s, in a way that an index can
// use.
func (d *sqlite) between(col sql, s string) sql {
	return "(" + col + " >= " + d.arg(s) + " AND " + col + " < " + d.arg(after(s)) + ")"
}

// block compares addresses, which are stored as text. For IPv4 the whole
// numbers of the block are a prefix of that text, which an index can use.
func (d *sqlite) block(col sql, c *query.Condition) sql {
	p := c.Block
	if p.IsSingleIP() {
		return col + " = " + d.arg(p.Addr())
	}
	prefix := ""
	if p.Addr().Is4() && p.Bits() >= 8 {
		prefix = strings.Join(strings.Split(p.Addr().String(), ".")[:p.Bits()/8], ".") + "."
		if p.Bits()%8 == 0 {
			return d.between(col, prefix)
		}
	}
	in := sql(FuncInBlock) + "(" + col + ", " + d.arg(p.Addr()) + ", " + d.arg(int64(p.Bits())) + ")"
	if prefix == "" {
		return in
	}
	return "(" + d.between(col, prefix) + " AND " + in + ")"
}

func (d *sqlite) any(col sql, c *query.Condition) sql {
	each := "EXISTS (SELECT 1 FROM json_each(" + col + ") WHERE " + d.text("lower(value)", c.Op, c.Compared()) + ")"
	if !plainJSON(c.Compared()) {
		return each
	}
	// The whole list as it is stored is tested first (research R-05).
	return "(" + d.text(d.fold(col), query.OpContains, c.Compared()) + " AND " + each + ")"
}

// plainJSON tells whether a text is written in JSON as it is.
func plainJSON(s string) bool {
	b, err := json.Marshal(s)
	return err == nil && string(b) == `"`+s+`"`
}

func (d *sqlite) filled(col sql) sql { return "COALESCE(" + col + ", '[]') <> '[]'" }
func (d *sqlite) real(x sql) sql     { return "CAST(" + x + " AS REAL)" }

func (d *sqlite) nodes(col sql, names []string) sql {
	return "EXISTS (SELECT 1 FROM json_each(" + col + ") WHERE " + d.node("value", names) + ")"
}

func (d *sqlite) calls(col sql, uuids []string) sql {
	out := col + " IN ("
	for i, u := range uuids {
		if i > 0 {
			out += ", "
		}
		b, _ := hex.DecodeString(strings.ReplaceAll(u, "-", ""))
		out += d.arg(b)
	}
	return out + ")"
}

func (d *sqlite) node(col sql, names []string) sql {
	b, _ := json.Marshal(names) // a list of texts always has one
	return col + " IN (SELECT value FROM json_each(" + d.arg(string(b)) + "))"
}

func userSQLite(uri sql) place {
	user := sql(FuncUser) + "(" + uri + ")"
	return place{value: user, digits: sql(FuncDigits) + "(" + user + ")"}
}
