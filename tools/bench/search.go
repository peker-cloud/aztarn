// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
)

// The search benchmark (spec 004 SC-001, SC-002, SC-006): one day of
// dataset.calls_target_day calls without their detail in PostgreSQL, and at
// most searchSQLiteCalls in SQLite, which the server of the storage tests
// and the product read. Searches with an index give the budgets; the broad
// ones, which match nothing, show the steps and must end in their time.
func init() {
	RegisterSystem(SystemBench{Name: "search", Named: true, Budgets: []string{"search.1d_p95", "search.wildcard_p95", "search.overrun", "access.search_p95"}, Run: runSearch})
}

const (
	searchSQLiteCalls = 500_000
	searchRuns        = 100 // of each kind of indexed search
	searchNumbers     = 100_000_000
)

// searchNumber is the number after 5550 of the caller of call n. The callee
// has that of call n+1.
func searchNumber(n int) int { return n * 73_939_133 % searchNumbers }

// searchKind is a kind of search; text makes one of n calls.
type searchKind struct {
	name     string
	wildcard bool
	broad    bool
	node     string // the reader may only see calls of this node
	tenant   string // or of this tenant
	days     int    // range before the day, without calls
	text     func(calls int) string
}

func searchKinds() []searchKind {
	digits := func(calls int) string { return fmt.Sprintf("5550%08d", searchNumber(mrand.IntN(calls)+1)) }
	return []searchKind{
		{name: "exact number", text: func(n int) string { return "number:" + digits(n) }},
		{name: "number ending in 4 digits", wildcard: true, text: func(n int) string { return "from:*" + digits(n)[8:] }},
		{name: "either number ending in 4 digits", wildcard: true, text: func(n int) string { return "number:*" + digits(n)[8:] }},
		{name: "number beginning with 8 digits", wildcard: true, text: func(n int) string { return "to:" + digits(n)[:8] + "*" }},
		{name: "number beginning with 4 digits, every call", wildcard: true, text: func(int) string { return "from:5550*" }},
		{name: "Call-ID", text: func(n int) string { return fmt.Sprintf("callid:c%d@example.com", mrand.IntN(n)+1) }},
		{name: "source address", text: func(int) string { return fmt.Sprintf("src:198.18.%d.%d", mrand.IntN(5), mrand.IntN(250)) }},
		{name: "code 503, 1 of 200 calls", text: func(int) string { return "code:503" }},
		{name: "code 200, most calls", text: func(int) string { return "code:200" }},
		{name: "code 200 and a number", text: func(n int) string { return "code:200 from:*" + digits(n)[8:] }},
		{name: "node, 1 of 3 calls", text: func(int) string { return "node:edge-b" }},
		{name: "exact number, one node, 400 days", node: "edge-b", days: 399, text: func(n int) string { return "number:" + digits(n) }},
		{name: "most calls, one node", node: "edge-b", text: func(int) string { return "code:200" }},
		{name: "codec, most calls", text: func(int) string { return "codec:pcma" }},
		{name: "not a frequent code", text: func(int) string { return "-code:200" }},
		{name: "every call of a tenant with 30 %", tenant: "most", text: func(int) string { return "" }},
		{name: "answered calls of that tenant", tenant: "most", text: func(int) string { return "code:200" }},
		{name: "exact number, that tenant", tenant: "most", text: func(n int) string { return "number:" + digits(n) }},
		{name: "number ending in 4 digits, that tenant", tenant: "most", text: func(n int) string { return "from:*" + digits(n)[8:] }},
		{name: "every call of a tenant with 0.1 %", tenant: "few", text: func(int) string { return "" }},
		{name: "answered calls of that tenant", tenant: "few", text: func(int) string { return "code:200" }},
		{name: "exact number, that tenant", tenant: "few", text: func(n int) string { return "number:" + digits(n) }},
		{name: "every call of a tenant without any", tenant: "none", text: func(int) string { return "" }},
		{name: "answered calls of that tenant", tenant: "none", text: func(int) string { return "code:200" }},
		{name: "node outside the scope", node: "edge-z", broad: true, text: func(int) string { return "" }},
		{name: "codec that never matches", broad: true, text: func(int) string { return "codec:opus" }},
		{name: "port that never matches", broad: true, text: func(int) string { return "port:>6000" }},
		{name: "call without a node", broad: true, text: func(int) string { return "node:none" }},
		{name: "User-Agent beginning with, never matches", broad: true, text: func(int) string { return "ua:4.2*" }},
		{name: "node that never matches", broad: true, text: func(int) string { return "node:edge-z" }},
		{name: "duration that never matches", broad: true, text: func(int) string { return "duration:>20h" }},
		{name: "User-Agent that never matches", broad: true, text: func(int) string { return "ua:zzz" }},
		{name: "code 200 and that User-Agent", broad: true, text: func(int) string { return "code:200 ua:zzz" }},
	}
}

func runSearch(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	calls, err := callsPerDay(env.Profile.Dataset.CallsTargetDay)
	if err != nil || calls < 1 {
		return nil, errors.Join(err, errors.New("the profile has no dataset"))
	}
	day := storage.DateOf(time.Now()).Add(-1)
	// Both are filled at the same time and measured one after the other.
	var pg, lite search.Storage
	var pgErr, liteErr error
	stopPG, stopLite := func() {}, func() {}
	defer func() { stopPG(); stopLite() }()
	var wg sync.WaitGroup
	wg.Go(func() { pg, stopPG, pgErr = fillSearchPostgres(ctx, day, calls) })
	wg.Go(func() { lite, stopLite, liteErr = fillSearchSQLite(ctx, day, min(calls, searchSQLiteCalls)) })
	wg.Wait()
	if err := errors.Join(pgErr, liteErr); err != nil {
		return nil, err
	}
	fmt.Fprintln(os.Stderr, "bench: search: PostgreSQL")
	indexed, wildcard, limited, over, err := measureSearch(ctx, pg, day, calls)
	if err != nil {
		return nil, err
	}
	stopPG()
	stopPG = func() {}
	fmt.Fprintln(os.Stderr, "bench: search: SQLite")
	i, w, l, o, err := measureSearch(ctx, lite, day, min(calls, searchSQLiteCalls))
	if err != nil {
		return nil, err
	}
	return []Measurement{
		{BudgetID: "search.1d_p95", Values: []float64{indexed, i}},
		{BudgetID: "search.wildcard_p95", Values: []float64{wildcard, w}},
		{BudgetID: "search.overrun", Values: []float64{over, o}},
		{BudgetID: "access.search_p95", Values: []float64{limited, l}},
	}, nil
}

// fillSearchPostgres and fillSearchSQLite return a storage with one day of
// calls. stop is never nil.
func fillSearchPostgres(ctx context.Context, day storage.Date, calls int) (st search.Storage, stop func(), err error) {
	stop = func() {}
	db, err := startBenchDB()
	if err != nil {
		return nil, stop, err
	}
	stop = db.stop
	s, err := db.open(ctx, day)
	if err != nil {
		return nil, stop, err
	}
	stop = func() { s.Close(); db.stop() }
	start := time.Now()
	const writers = 4
	errs := make([]error, writers)
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			errs[i] = db.admin(ctx, func(c *pgx.Conn) error {
				_, err := c.Exec(ctx, "SET synchronous_commit = off")
				if err == nil {
					_, err = c.Exec(ctx, searchRows, pgx.QueryExecModeExec, day.String(), calls, calls*i/writers+1, calls*(i+1)/writers)
				}
				return err
			})
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, stop, err
	}
	if err := db.admin(ctx, func(c *pgx.Conn) error {
		_, err := c.Exec(ctx, "UPDATE ops.storage_day d SET min_start = x.a, max_start = x.b FROM (SELECT min(start_at) a, max(start_at) b FROM calls.call) x WHERE d.type = 'call' AND d.day = '"+day.String()+"'")
		if err == nil {
			_, err = c.Exec(ctx, "VACUUM (FREEZE, ANALYZE) calls.call")
		}
		return err
	}); err != nil {
		return nil, stop, err
	}
	bytes, err := totalBytes(ctx, s)
	if err != nil {
		return nil, stop, err
	}
	fmt.Fprintf(os.Stderr, "bench: search: PostgreSQL, one day of %d calls without detail, %d MiB, written in %s\n", calls, bytes>>20, time.Since(start).Round(time.Second))
	return s, stop, nil
}

// searchRows writes the calls $3 to $4 of a day of $2.
const searchRows = `INSERT INTO calls.call (day, call_uuid, start_at, end_at, answer_at, setup_ms, duration_ms, final_status, released_by, partial, close_reason,
	hops, retransmissions, flows, call_id, caller, caller_digits, caller_rev, callee, callee_digits, callee_rev, from_uri, to_uri, src_ip, src_port, dst_ip, dst_port, nodes, user_agents, codecs, corrections, tenant, tenant_out)
SELECT $1::text::date, gen_random_uuid(), at, at + interval '90 seconds', CASE WHEN n % 5 < 3 THEN at + interval '2 seconds' END, 500 + n % 3000, CASE WHEN n % 5 < 3 THEN 1000 * (n % 600) END,
	CASE WHEN n % 5 < 3 THEN 200 WHEN n % 200 = 4 THEN 503 WHEN n % 5 = 3 THEN 486 ELSE 487 END, 'caller', false, 'bye',
	14, 0, 4, 'c' || n || '@example.com', a, a, reverse(a), b, b, reverse(b), 'sip:' || a || '@example.com', 'sip:' || b || '@example.org',
	'198.18.0.0'::inet + (n % 5) * 256 + (n / 5) % 250, 5060, '203.0.113.0'::inet + n % 250, 5060, ARRAY['edge-' || chr(97 + n % 3)], ARRAY['Phone ' || n % 40 || '/2.1', 'Example PBX 4.2'], ARRAY['PCMA'], '[]',
	CASE WHEN n % 2000 = 7 THEN 'few' WHEN n % 4 = 0 THEN 'most' ELSE 'rest' END, CASE WHEN n % 2000 = 11 THEN 'few' WHEN n % 20 = 1 THEN 'most' END
FROM (SELECT n, $1::text::date::timestamp AT TIME ZONE 'UTC' + (n - 1) * (interval '1 day' / $2::int) AS at,
	'5550' || lpad((n::bigint * 73939133 % 100000000)::text, 8, '0') AS a, '5550' || lpad(((n + 1)::bigint * 73939133 % 100000000)::text, 8, '0') AS b
	FROM generate_series($3::int, $4::int) n) x`

// searchRecord is the call n of the same data set.
func searchRecord(day storage.Date, n, calls int) *writeq.CallRecord {
	at := day.Time().Add(time.Duration(n-1) * (24 * time.Hour / time.Duration(calls)))
	number := func(n int) (s, rev *string) {
		v := fmt.Sprintf("5550%08d", searchNumber(n))
		b := []byte(v)
		slices.Reverse(b)
		return &v, new(string(b))
	}
	addr := func(a, b, c, d int) *netip.AddrPort {
		return new(netip.AddrPortFrom(netip.AddrFrom4([4]byte{byte(a), byte(b), byte(c), byte(d)}), 5060))
	}
	r := &writeq.CallRecord{
		Day: day, CallID: fmt.Sprintf("c%d@example.com", n), CloseReason: "bye", FirstAt: at, LastAt: at.Add(90 * time.Second),
		SetupMS: new(int64(500 + n%3000)), Hops: 14, Flows: 4, ReleasedBy: new(writeq.ReleasedByCaller),
		Src: addr(198, 18, n%5, n/5%250), Dst: addr(203, 0, 113, n%250), Nodes: []string{"edge-" + string(rune('a'+n%3))},
		UserAgents: []string{fmt.Sprintf("Phone %d/2.1", n%40), "Example PBX 4.2"}, Codecs: []string{"PCMA"},
	}
	for i := range r.UUID {
		r.UUID[i] = byte(mrand.Uint32())
	}
	r.Caller, r.CallerRev = number(n)
	r.Callee, r.CalleeRev = number(n + 1)
	r.CallerDigits, r.CalleeDigits = r.Caller, r.Callee
	r.FromURI, r.ToURI = new("sip:"+*r.Caller+"@example.com"), new("sip:"+*r.Callee+"@example.org")
	r.Tenant = new("rest")
	switch {
	case n%2000 == 7:
		r.Tenant = new("few")
	case n%4 == 0:
		r.Tenant = new("most")
	}
	switch {
	case n%2000 == 11:
		r.TenantOut = new("few")
	case n%20 == 1:
		r.TenantOut = new("most")
	}
	switch {
	case n%5 < 3:
		r.FinalStatus, r.AnswerAt, r.DurationMS = new(200), new(at.Add(2*time.Second)), new(int64(1000*(n%600)))
	case n%200 == 4:
		r.FinalStatus = new(503)
	case n%5 == 3:
		r.FinalStatus = new(486)
	default:
		r.FinalStatus = new(487)
	}
	return r
}

func fillSearchSQLite(ctx context.Context, day storage.Date, calls int) (st search.Storage, stop func(), err error) {
	stop = func() {}
	dir, err := os.MkdirTemp("", "aztarn-bench-search")
	if err != nil {
		return nil, stop, err
	}
	stop = func() { os.RemoveAll(dir) }
	s, err := sqlite.Open(ctx, sqlite.Options{Dir: filepath.Join(dir, "data"), Metrics: metrics.New()}, sqlite.StartOptions{Days: []storage.Date{day, storage.DateOf(time.Now())}})
	if err != nil {
		return nil, stop, err
	}
	stop = func() { _ = s.Close(); os.RemoveAll(dir) }
	start := time.Now()
	batch := make([]writeq.Record, 0, benchBatch)
	for n := 1; n <= calls; n++ {
		if batch = append(batch, searchRecord(day, n, calls)); len(batch) == benchBatch || n == calls {
			if err := s.Write(ctx, batch); err != nil {
				return nil, stop, err
			}
			batch = batch[:0]
		}
	}
	sizes, err := s.Measure(ctx)
	if err != nil {
		return nil, stop, err
	}
	fmt.Fprintf(os.Stderr, "bench: search: SQLite, one day of %d calls without detail, %d MiB, written in %s\n", calls, sizes[storage.TypeCall]>>20, time.Since(start).Round(time.Second))
	return s, stop, nil
}

// measureSearch returns the p95 of the first page over the indexed searches,
// over those with a wildcard and over those of a tenant, taking the slowest kind, and by how much
// a search went over its time at most. Values are in milliseconds.
func measureSearch(ctx context.Context, s search.Storage, day storage.Date, calls int) (indexed, wildcard, limited, over float64, err error) {
	cfg := config.Defaults().Search
	reg := metrics.New()
	sr := search.New(search.Options{Storage: s, Config: func() config.Search { return cfg }, Clock: clock.Real(), Metrics: reg})
	run := func(who, text string, k searchKind) (*search.Page, float64, error) {
		scope := access.Everything()
		var err error
		switch {
		case k.node != "":
			scope, err = access.Nodes(k.node)
		case k.tenant != "":
			scope, err = access.Limit([]string{k.tenant}, nil, nil)
		}
		if err != nil {
			return nil, 0, err
		}
		start := time.Now()
		p, err := sr.Calls(ctx, search.Request{
			Identity: &access.Identity{Kind: access.KindToken, ID: who, Scope: scope}, Endpoint: "calls", Query: text,
			Range: query.RangeText{From: day.Add(-k.days).String(), To: day.Add(1).String()},
		})
		return p, float64(time.Since(start).Microseconds()) / 1000, err
	}
	for _, k := range searchKinds() {
		n := searchRuns
		if k.broad {
			n = 3
		}
		var took []float64
		var last *search.Page
		for range n + 1 {
			p, ms, err := run("1", k.text(calls), k)
			if err != nil {
				return 0, 0, 0, 0, fmt.Errorf("%s: %w", k.name, err)
			}
			took, last = append(took, ms), p
		}
		took = took[1:] // the first one opens the connection and fills the caches
		slices.Sort(took)
		p50, p95 := took[(len(took)-1)/2], took[(len(took)*95+99)/100-1]
		covered := ""
		if last.Partial {
			covered = fmt.Sprintf("; partial, %s of the day covered", day.Add(1).Time().Sub(last.CompleteFrom).Round(time.Minute))
		}
		fmt.Fprintf(os.Stderr, "bench: search:   %-44s p50 %8.1f ms  p95 %8.1f ms, %d calls%s\n", k.name, p50, p95, len(last.Calls), covered)
		switch {
		case k.broad:
		case k.tenant != "":
			limited = max(limited, p95)
		case k.wildcard:
			wildcard = max(wildcard, p95)
		default:
			indexed = max(indexed, p95)
		}
	}
	// Three broad searches at a time with a short limit: each ends in it.
	cfg.Timeout = config.Duration(time.Second)
	var mu sync.Mutex
	var wg sync.WaitGroup
	refused := 0 // no turn came in time, or no step ended in what was left
	var errs []error
	for i := range 6 {
		wg.Go(func() {
			for range 5 {
				_, ms, err := run(fmt.Sprint(i%3), "ua:zzz", searchKind{})
				mu.Lock()
				over = max(over, ms-1000)
				if errcode.Is(err, errcode.SearchBusy) || errcode.Is(err, errcode.SearchNoProgress) {
					refused++
				} else if err != nil {
					errs = append(errs, err)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	fmt.Fprintf(os.Stderr, "bench: search:   30 broad searches of 1 s, 3 at a time: at most %.0f ms over it, %d refused, %d steps cut\n", over, refused, reg.Counter("collector_search_steps_cut_total").Value())
	return indexed, wildcard, limited, over, errors.Join(errs...)
}
