// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package sqlite

import (
	"database/sql"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/querytest"
	"github.com/peker-cloud/aztarn/internal/query/sqlgen"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func parse(t *testing.T, text string, p query.Place) *query.Query {
	t.Helper()
	q, err := query.Parse(text, p)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return q
}

// plan explains a statement with its parameters.
func plan(t *testing.T, db *sql.DB, stmt string, args []any) string {
	t.Helper()
	lines, err := collect(t.Context(), db, func(row scanner) (s string, err error) {
		var a, b, c int
		err = row.Scan(&a, &b, &c, &s)
		return s, err
	}, "EXPLAIN QUERY PLAN "+stmt, args...)
	if err != nil {
		t.Fatalf("%s: %v", stmt, err)
	}
	return strings.Join(lines, "\n")
}

// A rare value leads the search through its index; for a frequent one the
// start times do.
//
// Requirements: 004/FR-004, 004/FR-016, 004/FR-018
func TestSearchLeads(t *testing.T) {
	t.Parallel()
	s := openStore(t, testOptions(t))
	now := time.Now()
	day := storage.DateOf(now)
	var batch []writeq.Record
	mine, err := access.Limit([]string{"rare"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	most, err := access.Limit([]string{"common"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range probeLimit + 100 {
		r := callAt(0, day.Time().Add(time.Duration(i)*time.Second))
		r.UUID = writeq.UUID{byte(i >> 8), byte(i), 1}
		n := fmt.Sprint(5_550_000 + i)
		b := []byte(n)
		slices.Reverse(b)
		r.Caller, r.CallerDigits, r.CallerRev, r.CallID = &n, &n, new(string(b)), n
		r.FinalStatus = new(200)
		switch i {
		case 7:
			r.Trunk, r.Tenant = new("rare-in"), new("rare")
		case 9:
			r.TrunkOut, r.Tenant, r.TenantOut = new("rare-out"), new("common"), new("rare")
		default:
			r.Trunk, r.Tenant = new("common"), new("common")
		}
		batch = append(batch, r)
	}
	if err := s.Write(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		"from:*1234":                          "call_caller_rev",
		"from:5551234":                        "call_caller_digits",
		"number:5551234":                      "call_callee_digits",
		"callid:5551234":                      "call_call_id",
		"code:486":                            "call_final_status", // none: found at once
		"trunk.in:rare-in":                    "call_trunk",
		"trunk.out:rare-out":                  "call_trunk_out",
		"trunk:rare-out":                      "call_trunk_out",
		"trunk:common":                        "call_start",
		"trunk.in:common":                     "call_start",
		"code:200":                            "call_start",
		"from:555*":                           "call_start",
		"code:200 from:*1234":                 "call_caller_rev",
		"from:*1234 code:200":                 "call_caller_rev",
		"from:*1234 OR code:486":              "call_final_status",
		"from:*1234 OR code:200":              "call_start",
		"from:*1234 OR node:edge-a":           "call_start",
		"node:edge-a":                         "call_start",
		"-from:5551234":                       "call_start",
		"src:192.0.2.0/24":                    "call_src_ip",
		"src:192.0.2.0/29":                    "call_src_ip",
		"src:2001:db8::/32":                   "call_start",
		"tenant:rare":                         "call_tenant_out",
		"tenant:common":                       "call_start",
		"mine|":                               "call_tenant_out", // the limit leads
		"mine|code:200":                       "call_tenant_out",
		"mine|callid:5551234":                 "call_call_id",
		"most|code:200":                       "call_start",
		"most|trunk:rare-in":                  "call_trunk",
		"(code:200 OR code:486) from:5551234": "call_caller_digits",
	} {
		who, q, limited := strings.Cut(text, "|")
		scope := access.Everything()
		switch {
		case !limited:
			q = text
		case who == "mine":
			scope = mine
		default:
			scope = most
		}
		step := storage.SearchStep{Query: parse(t, q, query.Calls), Scope: scope, From: day.Time(), To: day.Add(1).Time(), Limit: 50}
		if err := s.in(t.Context(), storage.TypeDay{Type: storage.TypeCall, Day: day}, func(db *sql.DB) error {
			for _, before := range []*storage.Cursor{nil, {Start: now, UUID: writeq.UUID{1}}} {
				step.Before = before
				stmt, args, err := searchStatement(t.Context(), db, selectCall, &step)
				if err != nil {
					return err
				}
				p := plan(t, db, stmt, args)
				if !strings.Contains(p, want+" ") || want != "call_start" && strings.Contains(p, "call_start") || strings.Contains(p, "SCAN call\n") {
					t.Errorf("%s is not led by %s:\n%s\n%s", text, want, p, stmt)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// SQLite accepts the statement of every field, and its functions follow the
// rules of the evaluator on the traffic outside calls.
//
// Requirements: 004/FR-002, 004/FR-016, 004/FR-018
func TestTransactionStatements(t *testing.T) {
	t.Parallel()
	s := openStore(t, testOptions(t))
	now := time.Now()
	day := storage.DateOf(now)
	uris := []string{"sip:+1-555-0001@example.com", "tel:(1)555.0001;x=y", "sip:alice@example.com", "sip:example.com", "sip:5550002@example.com", "sip:@x", ""}
	var txs []*writeq.NonInviteTx
	for i, u := range uris {
		x := &writeq.NonInviteTx{UUID: writeq.UUID{byte(i)}, Day: day, StartAt: now, Node: "edge-a", Method: "OPTIONS", Messages: 1, FromURI: &u, FinalStatus: new(200 + 200*(i%2))}
		x.Src, x.Dst = netip.MustParseAddrPort("192.0.2.1:5060"), netip.MustParseAddrPort("[2001:db8::1]:5080")
		if i == 0 {
			x.Method = "REGISTER"
		}
		if u == "" {
			x.FromURI = nil
		}
		if err := s.Write(t.Context(), []writeq.Record{x}); err != nil {
			t.Fatal(err)
		}
		txs = append(txs, x)
	}
	if err := s.in(t.Context(), storage.TypeDay{Type: storage.TypeNonInviteTx, Day: day}, func(db *sql.DB) error {
		for _, text := range append([]string{"from:none", "from:example.com", "from:*0001", "-from:15550001"}, querytest.Transactions...) {
			q := parse(t, text, query.Transactions)
			f := sqlgen.Compile(sqlgen.SQLite, q, access.Everything(), 1)
			got, err := collect(t.Context(), db, func(row scanner) (id int, err error) {
				var b []byte
				if err = row.Scan(&b); err == nil {
					id = int(b[0])
				}
				return id, err
			}, "SELECT tx_uuid FROM non_invite_tx WHERE "+f.SQL+" ORDER BY tx_uuid", f.Args...)
			if err != nil {
				return fmt.Errorf("%s: %w", text, err)
			}
			var want []int
			for i, x := range txs {
				v := &query.Values{Src: &x.Src, Dst: &x.Dst, Nodes: []string{x.Node}, Method: &x.Method, Code: x.FinalStatus}
				if x.FromURI != nil {
					v.From = query.NewParty(query.UserPart(*x.FromURI))
				}
				if q.Match(v) {
					want = append(want, i)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", text, got, want)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// The first batch of a day notes the start times before the file of the day
// exists. A search in that moment finds nothing: no day was dropped.
//
// Requirements: 004/FR-003, 004/FR-033
func TestSearchWhileADayGetsItsFile(t *testing.T) {
	t.Parallel()
	s := openStore(t, testOptions(t))
	now := time.Now()
	step := storage.SearchStep{Query: parse(t, "", query.Calls), Scope: access.Everything(), From: now.Add(-time.Hour), To: now.Add(time.Hour), Limit: 10}
	search := func() int {
		t.Helper()
		r, err := s.Search(t.Context(), step)
		if err != nil {
			t.Fatal(err)
		}
		return len(r.Rows)
	}
	asked := 0
	s.fault = func(name string, _ int) error {
		if files, _ := filepath.Glob(filepath.Join(s.o.Dir, "calls-*.db")); name == stepFile && len(files) == 0 {
			asked++
			if n := search(); n != 0 {
				t.Errorf("%d calls before their file", n)
			}
		}
		return nil
	}
	if err := s.Write(t.Context(), []writeq.Record{callAt(1, now)}); err != nil {
		t.Fatal(err)
	}
	if n := search(); asked == 0 || n != 1 {
		t.Errorf("%d searches before the file, %d calls after them", asked, n)
	}
}
