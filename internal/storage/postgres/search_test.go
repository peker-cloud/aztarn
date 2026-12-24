// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build storage

package postgres

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/querytest"
	"github.com/peker-cloud/aztarn/internal/query/sqlgen"
	"github.com/peker-cloud/aztarn/internal/storage"
)

func searchStep(t *testing.T, text string, day storage.Date) storage.SearchStep {
	t.Helper()
	q, err := query.Parse(text, query.Calls)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return storage.SearchStep{Query: q, Scope: access.Everything(), From: day.Time(), To: day.Add(1).Time(), Limit: 50}
}

// plan explains a statement with its parameters, as the reader runs it.
func plan(t *testing.T, c *pgx.Conn, sql string, args []any) string {
	t.Helper()
	rows, err := c.Query(t.Context(), "EXPLAIN "+sql, append([]any{pgx.QueryExecModeDescribeExec}, args...)...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return strings.Join(lines, "\n")
}

// The searches that the catalog calls indexed use their index.
//
// Requirements: 004/FR-004, 004/FR-016, 004/FR-018
func TestSearchPlans(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	day := storage.DateOf(time.Now())
	d.open(t)
	admin := d.as(t, d.Admin)
	if _, err := admin.Exec(t.Context(), `INSERT INTO calls.call (day, call_uuid, start_at, end_at, call_id, partial, close_reason, hops, retransmissions, flows, nodes,
		caller, caller_digits, caller_rev, callee, callee_digits, callee_rev, src_ip, dst_ip, final_status)
		SELECT $1::date, gen_random_uuid(), $1::date + n * interval '1 second', $1::date + n * interval '1 second', 'c' || n || '@example.com', false, 'bye', 1, 0, 0, '{edge-a}',
		(5550000 + n)::text, (5550000 + n)::text, reverse((5550000 + n)::text), (15550000 + n)::text, (15550000 + n)::text, reverse((15550000 + n)::text),
		'10.0.0.0'::inet + n, '172.16.0.0'::inet + n, CASE WHEN n % 1000 = 0 THEN 503 ELSE 200 END FROM generate_series(1, 40000) n`, pgDate(day)); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(t.Context(), "ANALYZE calls.call"); err != nil {
		t.Fatal(err)
	}
	for text, index := range map[string]string{
		"from:5550123":          "caller_digits_idx",
		"from:555012*":          "caller_digits_idx",
		"from:*30123":           "caller_rev_idx",
		"to:15550123":           "callee_digits_idx",
		"to:*30123":             "callee_rev_idx",
		"number:*30123":         "BitmapOr",
		"callid:c7@example.com": "call_id_idx",
		"src:10.0.3.7":          "src_ip_idx",
		"src:10.0.3.0/24":       "src_ip_idx",
		"ip:172.16.3.7":         "BitmapOr",
		"code:503":              "final_status_idx",
		"node:edge-a":           "start_at_call_uuid_idx", // newest first, until the page is full
	} {
		step := searchStep(t, text, day)
		sql, args := searchStatement(selectCall, &step, []storage.Date{day})
		if p := plan(t, admin, sql, args); !strings.Contains(p, index) || strings.Contains(p, "Seq Scan") {
			t.Errorf("%s does not use %s:\n%s", text, index, p)
		}
	}
	// The summary rows are enough: no search reads a block.
	step := searchStep(t, `ua:x -codec:y (from:1* OR node:z)`, day)
	if sql, _ := searchStatement(selectCall, &step, []storage.Date{day}); strings.Contains(sql, "call_detail") || strings.Contains(sql, "block") {
		t.Errorf("reads the detail: %s", sql)
	}
}

// The server accepts the statement of every field, also those of the
// traffic outside calls, for the role that only reads.
//
// Requirements: 004/FR-002, 004/FR-033
func TestStatementsAreValid(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	d.open(t)
	reader := d.as(t, d.Reader)
	some, _ := access.Nodes("edge-a", "it's")
	for table, set := range map[string][]string{"calls.call": querytest.Queries, "calls.non_invite_tx": querytest.Transactions} {
		place := query.Calls
		if table != "calls.call" {
			place = query.Transactions
		}
		for _, text := range set {
			q, err := query.Parse(text, place)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []access.Scope{access.Everything(), some, {}} {
				f := sqlgen.Compile(sqlgen.PostgreSQL, q, s, 1)
				plan(t, reader, "SELECT 1 FROM "+table+" WHERE "+f.SQL, f.Args)
			}
		}
	}
}

// The user part and digits of an address follow the rule of the collector.
//
// Requirements: 004/FR-016, 004/FR-018
func TestUserPartInSQL(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	d.open(t)
	admin := d.as(t, d.Admin)
	uris := []string{
		"sip:+1-555-0001@example.com", "sips:(1)555.0001@example.com;x=y", "tel:+15550001;phone-context=x", "sip:alice@example.com", "sip:example.com",
		"5550001", "<sip:5550001@x>", "sip:@example.com", "sip:-+5@x", "sip:5+5@x", "sip:+@x", "sip:" + strings.Repeat("1", 65) + "@x", "sip:" + strings.Repeat("1", 64) + "@x", "SIP:5@x", "sip:sip:5@x", "sip:a\nb@x", "",
	}
	for i, u := range uris {
		if _, err := admin.Exec(t.Context(), `INSERT INTO calls.non_invite_tx (day, tx_uuid, start_at, src_port, dst_port, messages, dict_id, src_ip, dst_ip, node_id, method, from_uri)
			VALUES (current_date, gen_random_uuid(), now() + $1 * interval '1 second', 1, 1, 1, 1, '192.0.2.1', '192.0.2.1', 'a', 'OPTIONS', $2)`, i, u); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range []string{"from:15550001", "from:none", "from:*0001", "from:5*", "from:1*", "from:alice", "-from:5550001", "from:example.com", "from.raw:SIP*"} {
		q, err := query.Parse(text, query.Transactions)
		if err != nil {
			t.Fatal(err)
		}
		f := sqlgen.Compile(sqlgen.PostgreSQL, q, access.Everything(), 1)
		rows, err := admin.Query(t.Context(), "SELECT from_uri FROM calls.non_invite_tx WHERE "+f.SQL+" ORDER BY start_at", f.Args...)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, u := range uris {
			if q.Match(&query.Values{From: query.NewParty(query.UserPart(u))}) {
				want = append(want, u)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
}

// When a requester leaves, its statement ends in the server.
//
// Requirements: 004/FR-019
func TestCancelEndsStatement(t *testing.T) {
	t.Parallel()
	d := newDatabase(t)
	s := d.open(t)
	admin := d.as(t, d.Admin)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- s.Reader.readWithin(ctx, "search", time.Minute, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "SELECT pg_sleep(50)")
			return err
		})
	}()
	running := func() int {
		return value[int](t, admin, "SELECT count(*) FROM pg_stat_activity WHERE query LIKE '%pg_sleep(50)%' AND state = 'active' AND pid <> pg_backend_pid() AND datname = current_database()")
	}
	wait := func(n int) {
		for end := time.Now().Add(10 * time.Second); running() != n; time.Sleep(20 * time.Millisecond) { //aztarn:allow-sleep a real server starts and ends a statement
			if time.Now().After(end) {
				t.Fatalf("%d statements are running, want %d", running(), n)
			}
		}
	}
	wait(1)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	wait(0)
	if _, err := s.Search(t.Context(), searchStep(t, "", storage.DateOf(time.Now()))); err != nil {
		t.Errorf("the next search: %v", err)
	}
}
