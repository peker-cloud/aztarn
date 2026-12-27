// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/querytest"
	"github.com/peker-cloud/aztarn/internal/query/sqlgen"
)

// tree is a node without the positions of its conditions.
func tree(n *query.Node) *query.Node {
	if n == nil {
		return nil
	}
	out := &query.Node{Kind: n.Kind}
	if n.Cond != nil {
		c := *n.Cond
		c.Position, c.Length = 0, 0
		out.Cond = &c
	}
	for _, k := range n.Nodes {
		out.Nodes = append(out.Nodes, tree(k))
	}
	return out
}

// FuzzQuery checks that no text stops the parser, that a query written
// again is the same query, and that no character of it gets into a
// statement (SC-005).
//
// Requirements: 004/FR-002, 004/FR-017
func FuzzQuery(f *testing.F) {
	for _, s := range querytest.Queries {
		f.Add(s)
	}
	for _, s := range querytest.Transactions {
		f.Add(s)
	}
	for _, s := range []string{`header:"X-A=b c"`, "state:early", `ua:"' OR 1=1 --"`, "((((", "-", "a:b:c", "code:1..", `ua:"\"`, "from:*", "ua:\xff", "duration:1.000001h", "loss:0.00000000001"} {
		f.Add(s)
	}
	places := []query.Place{query.Calls, query.Live, query.Transactions, query.DeepSearch}
	f.Fuzz(func(t *testing.T, s string) {
		joined(t, s)
		for _, p := range places {
			q, err := query.Parse(s, p)
			for _, m := range query.Meant(s, p) {
				if m == s {
					t.Fatalf("%q means itself", s)
				}
			}
			if err != nil {
				e, ok := errors.AsType[*query.Error](err)
				if !ok || e.Position < 0 || e.Length < 0 || e.Position+e.Length > len(s) {
					t.Fatalf("%q: a mistake at no place: %v", s, err)
				}
				_ = e.Localized(i18n.For("es"))
				continue
			}
			sameParts(t, s, q)
			written := q.String()
			if len(written) <= query.MaxText {
				again, err := query.Parse(written, p)
				if err != nil {
					t.Fatalf("%q, written as %q: %v", s, written, err)
				}
				if !reflect.DeepEqual(tree(q.Root), tree(again.Root)) || again.String() != written {
					t.Fatalf("%q, written as %q, is another query: %q", s, written, again.String())
				}
			}
			q.Match(&query.Values{})
			for _, d := range []sqlgen.Dialect{sqlgen.PostgreSQL, sqlgen.SQLite} {
				if err := querytest.CheckStatement(sqlgen.Compile(d, q, access.Everything(), 1).SQL); err != nil {
					t.Fatalf("%q: %v", s, err)
				}
			}
		}
	})
}

// FuzzRange checks that an accepted range is one.
//
// Requirements: 004/FR-002, 004/FR-003
func FuzzRange(f *testing.F) {
	f.Add("2026-11-01T01:30:00", "2026-11-02", "", "America/New_York")
	f.Add("2026-12-01T10:00:00-03:00", "", "", "")
	f.Add("", "", "24h", "Europe/Madrid")
	f.Add("9999-12-31T23:59:59.999999999Z", "9999-12-31", "1s", "Pacific/Apia")
	now := time.Date(2026, 12, 23, 15, 30, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, from, to, last, zone string) {
		text := query.RangeText{From: from, To: to, Last: last, Zone: zone}
		r, err := text.Parse(now, time.Hour)
		if err != nil {
			_ = err.Error()
			return
		}
		if !r.From.Before(r.To) || r.From.Location() != time.UTC || r.From.Nanosecond()%1000 != 0 || r.To.Nanosecond()%1000 != 0 {
			t.Fatalf("%+v gives %v", text, r)
		}
	})
}
