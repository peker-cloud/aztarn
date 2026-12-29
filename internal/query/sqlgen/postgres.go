// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlgen

import (
	"net/netip"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/query"
)

type postgres struct{ b *builder }

func (d *postgres) arg(v any) sql {
	cast := sql("::bigint")
	switch v.(type) {
	case string:
		cast = "::text"
	case []string:
		cast = "::text[]"
	case float64:
		cast = "::float8"
	case netip.Addr:
		cast = "::inet"
	case time.Time:
		cast = "::timestamptz"
	}
	return "$" + d.b.add(v) + cast
}

// The rules of the locale "C" do not depend on the database or its
// version: they change only A to Z.
func (d *postgres) fold(x sql) sql { return `lower(` + x + ` COLLATE "C")` }

func (d *postgres) text(x sql, op query.Operator, value string) sql {
	switch a := d.arg(value); op {
	case query.OpPrefix:
		return "starts_with(" + x + ", " + a + ")"
	case query.OpSuffix:
		return "right(" + x + ", length(" + a + ")) = " + a
	case query.OpContains:
		return "position(" + a + " IN " + x + ") > 0"
	default:
		return x + " = " + a
	}
}

// digits uses the operators of the index, which compares bytes.
func (d *postgres) digits(col, rev sql, op query.Operator, value string) sql {
	switch op {
	case query.OpSuffix:
		col, value = rev, reverse(value)
	case query.OpPrefix:
	default:
		return d.text(col, op, value)
	}
	return "(" + col + " ~>=~ " + d.arg(value) + " AND " + col + " ~<~ " + d.arg(after(value)) + ")"
}

func (d *postgres) block(col sql, c *query.Condition) sql {
	first, last := bounds(c.Block)
	if first == last {
		return col + " = " + d.arg(first)
	}
	return "(" + col + " >= " + d.arg(first) + " AND " + col + " <= " + d.arg(last) + ")"
}

func (d *postgres) any(col sql, c *query.Condition) sql {
	// The whole list as one text is tested first, which is four times
	// faster than its elements and passes few rows (research R-05).
	quick := d.text(d.fold("array_to_string("+col+", chr(31))"), query.OpContains, c.Compared())
	if c.Op == query.OpContains {
		return quick // no value of a query contains the separator
	}
	return "(" + quick + " AND EXISTS (SELECT 1 FROM unnest(" + col + ") AS e(v) WHERE " + d.text(d.fold("v"), c.Op, c.Compared()) + "))"
}

func (d *postgres) filled(col sql) sql { return "COALESCE(cardinality(" + col + "), 0) > 0" }
func (d *postgres) real(x sql) sql     { return x + "::float8" }

func (d *postgres) nodes(col sql, names []string) sql { return col + " && " + d.arg(names) }
func (d *postgres) calls(col sql, uuids []string) sql {
	return col + " = ANY (" + d.arg(uuids) + "::uuid[])"
}

func (d *postgres) node(col sql, names []string) sql {
	return col + " = ANY (" + d.arg(names) + ")"
}

// userPostgres takes the user part and its digits out of an address, by the
// rules of the collector and of query.Digits.
func userPostgres(uri sql) place {
	user := "NULLIF(substring(" + uri + " from '^(?:sips:|sip:|tel:)?([^@;>]*)'), '')"
	return place{
		value: user,
		digits: "(CASE WHEN " + user + " ~ '^[+]?[0-9(). -]+$' THEN substring(translate(" + user +
			", '+-.() ', '') from '^[0-9]{1,64}$') END)",
	}
}

// bounds returns the first and last address of a block.
func bounds(p netip.Prefix) (first, last netip.Addr) {
	first = p.Masked().Addr()
	b := first.AsSlice()
	for i := p.Bits(); i < 8*len(b); i++ {
		b[i/8] |= 0x80 >> (i % 8)
	}
	last, _ = netip.AddrFromSlice(b)
	return first, last
}

func reverse(s string) string {
	b := []byte(s)
	slices.Reverse(b)
	return string(b)
}

// after returns the first text behind those that start with s, whose bytes
// are digits or points.
func after(s string) string { return s[:len(s)-1] + string(rune(s[len(s)-1]+1)) }
