// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math"
	mrand "math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/golden"
	"github.com/peker-cloud/aztarn/internal/pcapio"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/maintain"
	"github.com/peker-cloud/aztarn/internal/storage/postgres"
	"github.com/peker-cloud/aztarn/internal/synth"
	"github.com/peker-cloud/aztarn/internal/testkit/pg"
)

// The storage benchmarks (spec 003 SC-001, SC-002) run on every platform.
// They use the server of the storage tests, started so that it writes to
// the disk as a production one does, and remove their data.
//
// storage-size stores typical calls and those of the golden corpus, and
// reports the bytes on disk per call with every index.
//
// storage-retention applies the retention to a day of
// dataset.calls_target_day calls.
//
// storage-outage takes the database away while calls close, and counts
// the calls that are missing or repeated afterwards.
//
// storage-open fills dataset.days days and opens calls chosen at random.
//
// AZTARN_BENCH_STORAGE_CALLS sets the calls of the fullest day, for
// machines without the space for the data set of the profile.
func init() {
	RegisterSystem(SystemBench{Name: "storage-outage", Named: true, Budgets: []string{"storage.missing_calls", "storage.repeated_calls"}, Run: runStorageOutage})
	RegisterSystem(SystemBench{Name: "storage-size", Named: true, Budgets: []string{"storage.call_size", "storage.bytes_per_call"}, Run: runStorageSize})
	RegisterSystem(SystemBench{Name: "storage-retention", Named: true, Budgets: []string{"storage.drop_day", "storage.deleted_rows"}, Run: runStorageRetention})
	RegisterSystem(SystemBench{Name: "storage-open", Named: true, Budgets: []string{"call.open_p95"}, Run: runStorageOpen})
}

const (
	benchTemplates = 100  // different calls; the stored ones repeat their content
	benchBatch     = 500  // writeq.batch
	benchOpens     = 1000 // calls opened each way
	sizeCalls      = 20_000
)

// callsPerDay is AZTARN_BENCH_STORAGE_CALLS or def.
func callsPerDay(def int) (int, error) {
	v := os.Getenv("AZTARN_BENCH_STORAGE_CALLS")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < benchBatch {
		return 0, fmt.Errorf("AZTARN_BENCH_STORAGE_CALLS=%q is not a number of at least %d", v, benchBatch)
	}
	return n, nil
}

// benchDB is a database for one benchmark.
type benchDB struct {
	pg.Roles
	stop func()
}

func startBenchDB() (*benchDB, error) {
	admin, stop, err := pg.Start(true)
	if err != nil {
		return nil, err
	}
	if stop == nil {
		stop = func() {}
	}
	r, drop, err := pg.CreateRoles(admin)
	if err != nil {
		stop()
		return nil, err
	}
	return &benchDB{Roles: r, stop: func() { drop(); stop() }}, nil
}

func (d *benchDB) options() postgres.Options {
	return postgres.Options{
		DSN: func(r postgres.Role) (string, error) {
			return map[postgres.Role]string{postgres.RoleWriter: d.Writer, postgres.RoleReader: d.Reader, postgres.RoleMaintenance: d.Maintenance}[r], nil
		},
		WriterRole: d.WriterRole, ReaderRole: d.ReaderRole,
	}
}

func (d *benchDB) open(ctx context.Context, days ...storage.Date) (*postgres.Store, error) {
	return postgres.Open(ctx, d.options(), postgres.StartOptions{Maintain: true, Days: append(days, storage.DateOf(time.Now()))})
}

// admin runs fn with a superuser connection.
func (d *benchDB) admin(ctx context.Context, fn func(c *pgx.Conn) error) error {
	c, err := pgx.Connect(ctx, d.Admin)
	if err != nil {
		return err
	}
	defer c.Close(ctx)
	return fn(c)
}

// written returns the bytes that the whole server wrote since its start:
// tables and indexes, and the write-ahead log. A checkpoint first writes
// what is still in memory.
func (d *benchDB) written(ctx context.Context) (n int64, err error) {
	err = d.admin(ctx, func(c *pgx.Conn) error {
		if _, err := c.Exec(ctx, "CHECKPOINT"); err != nil {
			return err
		}
		return c.QueryRow(ctx, "SELECT (SELECT sum((coalesce(writes, 0) + coalesce(extends, 0)) * op_bytes) FROM pg_stat_io)::bigint + (SELECT wal_bytes FROM pg_stat_wal)::bigint").Scan(&n)
	})
	return n, err
}

// closeAll turns the calls of a capture into records, analyzed as the
// collector does.
func closeAll(c *golden.Case) ([]*writeq.CallRecord, error) {
	r, err := goldenstage.Load(c)
	if err != nil {
		return nil, err
	}
	closed, _ := goldenstage.Assemble(r)
	set := definitions.Compile(&definitions.Document{})
	reg := metrics.New()
	cl, err := closer.New(func(writeq.Record) {}, closer.NewAnalysis(closer.AnalysisDeps{Set: func() *definitions.Set { return set }, Rules: rules.All, Metrics: reg}), reg)
	if err != nil {
		return nil, err
	}
	out := make([]*writeq.CallRecord, len(closed))
	for i, call := range closed {
		out[i] = cl.Record(call)
	}
	return out, nil
}

// typicalCalls returns the typical call of SC-001 in benchTemplates
// variants: one INVITE dialog seen by two nodes, with media and RTCP.
func typicalCalls() ([]*writeq.CallRecord, error) {
	frames, _ := synth.Generate(&synth.Profile{
		Seed: 3, CallMix: synth.CallMix{AnswerRatio: 1}, Duration: synth.Duration{Mu: math.Log(15), Sigma: 0.2, CapS: 20},
		Codecs: []synth.Codec{{Name: "PCMA", PayloadType: 8, Bytes: 160, Weight: 1}}, Topology: synth.Topology{B2BUALegs: 1},
	}, synth.Options{Calls: benchTemplates, CPS: 20})
	dir, err := os.MkdirTemp("", "aztarn-bench-storage")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := twoNodeCapture(filepath.Join(dir, "capture.pcapng"), frames); err != nil {
		return nil, err
	}
	calls, err := closeAll(&golden.Case{Dir: dir})
	if err == nil && len(calls) != benchTemplates {
		err = fmt.Errorf("%d calls assembled, want %d", len(calls), benchTemplates)
	}
	return calls, err
}

func twoNodeCapture(path string, frames []synth.Frame) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := pcapio.NewWriter(f, pcapio.WriterOptions{})
	if err != nil {
		return err
	}
	for _, n := range []string{"node-a", "node-b"} {
		if _, err := w.AddInterface(pcapio.Interface{Name: n, LinkType: 1}); err != nil {
			return err
		}
	}
	for _, fr := range frames {
		for i := range 2 {
			if err := w.WritePacket(&pcapio.Packet{Interface: i, Time: fr.Time.Add(time.Duration(i) * time.Millisecond), Data: fr.Data, OrigLen: len(fr.Data)}); err != nil {
				return err
			}
		}
	}
	return errors.Join(w.Flush(), f.Close())
}

// goldenCalls are the calls of the golden corpus.
func goldenCalls(root string) ([]*writeq.CallRecord, error) {
	cases, errs := golden.LoadCorpus(filepath.Join(root, "testdata", "golden"))
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	var out []*writeq.CallRecord
	for _, c := range cases {
		calls, err := closeAll(c)
		if err != nil {
			return nil, err
		}
		out = append(out, calls...)
	}
	return out, nil
}

// copyOf returns a call with the content of t and its own identity, so
// that indexes grow as they do with real calls: identifiers and numbers
// arrive in no order, times do.
func copyOf(t *writeq.CallRecord, at time.Time) *writeq.CallRecord {
	r := *t
	_, _ = rand.Read(r.UUID[:])
	r.Day = storage.DateOf(at)
	move := at.Sub(t.FirstAt)
	r.FirstAt, r.LastAt = at, t.LastAt.Add(move)
	if t.AnswerAt != nil {
		v := t.AnswerAt.Add(move)
		r.AnswerAt = &v
	}
	r.CallID = r.UUID.String() + "@example.com"
	number := func(have *string) *string {
		if have == nil {
			return nil
		}
		s := fmt.Sprintf("5550%08d", mrand.IntN(100_000_000))
		return &s
	}
	reverse := func(s *string) *string {
		if s == nil {
			return nil
		}
		b := []byte(*s)
		slices.Reverse(b)
		v := string(b)
		return &v
	}
	r.Caller, r.Callee = number(t.Caller), number(t.Callee)
	r.CallerDigits, r.CalleeDigits = r.Caller, r.Callee
	r.CallerRev, r.CalleeRev = reverse(r.Caller), reverse(r.Callee)
	return &r
}

// fill stores n calls spread over day and returns the identifiers of one
// in every step.
func fill(ctx context.Context, w storage.Writer, templates []*writeq.CallRecord, day storage.Date, n, step int) ([]writeq.UUID, error) {
	var ids []writeq.UUID
	batch := make([]writeq.Record, 0, benchBatch)
	for i := range n {
		r := copyOf(templates[mrand.IntN(len(templates))], day.Time().Add(time.Duration(i)*(24*time.Hour/time.Duration(n))))
		if i%step == 0 {
			ids = append(ids, r.UUID)
		}
		if batch = append(batch, r); len(batch) == benchBatch || i == n-1 {
			if err := w.Write(ctx, batch); err != nil {
				return nil, err
			}
			batch = batch[:0]
		}
	}
	return ids, nil
}

func totalBytes(ctx context.Context, s *postgres.Store) (n int64, err error) {
	sizes, err := s.Measure(ctx)
	for _, b := range sizes {
		n += b
	}
	return n, err
}

func runStorageSize(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	typical, err := typicalCalls()
	if err != nil {
		return nil, err
	}
	corpus, err := goldenCalls(env.Root)
	if err != nil {
		return nil, err
	}
	calls, err := callsPerDay(sizeCalls)
	if err != nil {
		return nil, err
	}
	perCall := func(templates []*writeq.CallRecord) (total, detail, wrote float64, err error) {
		db, err := startBenchDB()
		if err != nil {
			return 0, 0, 0, err
		}
		defer db.stop()
		s, err := db.open(ctx)
		if err != nil {
			return 0, 0, 0, err
		}
		defer s.Close()
		empty, err := totalBytes(ctx, s)
		if err != nil {
			return 0, 0, 0, err
		}
		before, err := db.written(ctx)
		if err != nil {
			return 0, 0, 0, err
		}
		if _, err := fill(ctx, s, templates, storage.DateOf(time.Now()), calls, calls); err != nil {
			return 0, 0, 0, err
		}
		after, err := db.written(ctx)
		if err != nil {
			return 0, 0, 0, err
		}
		full, err := totalBytes(ctx, s)
		if err != nil {
			return 0, 0, 0, err
		}
		sizes, err := s.Measure(ctx)
		n := float64(calls)
		return float64(full-empty) / n, float64(sizes[storage.TypeDetail]) / n, float64(after-before) / n, err
	}
	t, td, tw, err := perCall(typical)
	if err != nil {
		return nil, err
	}
	g, gd, gw, err := perCall(corpus)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "bench: storage-size: %d calls each; typical call %.0f bytes (%.0f of them detail), %.0f bytes written; call of the golden corpus %.0f bytes (%.0f of them detail), %.0f bytes written\n",
		calls, t, td, tw, g, gd, gw)
	return []Measurement{{BudgetID: "storage.call_size", Values: []float64{t}}, {BudgetID: "storage.bytes_per_call", Values: []float64{g}}}, nil
}

// openData is dataset.days days of typical calls, and calls to open.
type openData struct {
	db    *benchDB
	s     *postgres.Store
	refs  []storage.CallRef // half of them in the fullest day
	about string            // its size, for the report
}

func (d *openData) close() {
	d.s.Close()
	d.db.stop()
}

func fillOpenData(ctx context.Context, env *SystemEnv) (d *openData, err error) {
	ds := env.Profile.Dataset
	if ds.Days < 1 || ds.CallsTargetDay < 1 {
		return nil, errors.New("the profile has no dataset")
	}
	full, err := callsPerDay(ds.CallsTargetDay)
	if err != nil {
		return nil, err
	}
	other := max(int(float64(full)*ds.DensityOtherDays), benchBatch)
	templates, err := typicalCalls()
	if err != nil {
		return nil, err
	}
	db, err := startBenchDB()
	if err != nil {
		return nil, err
	}
	last := storage.DateOf(time.Now()).Add(-1)
	var days []storage.Date
	for i := range ds.Days {
		days = append(days, last.Add(-i))
	}
	s, err := db.open(ctx, days...)
	if err != nil {
		db.stop()
		return nil, err
	}
	d = &openData{db: db, s: s}
	defer func() {
		if err != nil {
			d.close()
		}
	}()
	start := time.Now()
	total := 0
	for i, day := range days {
		n, step := other, max(1, other*ds.Days/benchOpens)
		if i == 0 { // half of the calls to open are in the full day
			n, step = full, max(1, full/benchOpens)
		}
		ids, err := fill(ctx, s, templates, day, n, step)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			d.refs = append(d.refs, storage.CallRef{UUID: id, Day: day})
		}
		total += n
	}
	filled := time.Since(start)
	if err := db.admin(ctx, func(c *pgx.Conn) error { _, err := c.Exec(ctx, "VACUUM (FREEZE, ANALYZE)"); return err }); err != nil {
		return nil, err
	}
	bytes, err := totalBytes(ctx, s)
	if err != nil {
		return nil, err
	}
	d.about = fmt.Sprintf("%d calls in %d days, %d in the fullest, %d MiB, written in %s", total, len(days), full, bytes>>20, filled.Round(time.Second))
	return d, nil
}

// times opens up to benchOpens of the calls in random order, one after the
// other, and returns the milliseconds that each took.
func (d *openData) times(open func(storage.CallRef) error) ([]float64, error) {
	mrand.Shuffle(len(d.refs), func(i, j int) { d.refs[i], d.refs[j] = d.refs[j], d.refs[i] })
	var took []float64
	for _, ref := range d.refs[:min(len(d.refs), benchOpens)] {
		start := time.Now()
		if err := open(ref); err != nil {
			return nil, fmt.Errorf("opening %s: %w", ref.UUID, err)
		}
		took = append(took, float64(time.Since(start).Microseconds())/1000)
	}
	return took, nil
}

func runStorageOpen(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	d, err := fillOpenData(ctx, env)
	if err != nil {
		return nil, err
	}
	defer d.close()
	// One read opens the connection; it is not measured.
	if _, err := d.s.Days(ctx); err != nil {
		return nil, err
	}
	p95 := func(withDay bool) (float64, error) {
		took, err := d.times(func(ref storage.CallRef) error {
			if !withDay {
				ref.Day = storage.Date(0)
			}
			c, err := d.s.ReadCall(ctx, ref, access.Everything())
			if err == nil && c.State != storage.StateFound {
				err = fmt.Errorf("it is %v", c.State)
			}
			return err
		})
		if err != nil {
			return 0, err
		}
		return percentile(took, 95), nil
	}
	with, err := p95(true)
	if err != nil {
		return nil, err
	}
	without, err := p95(false)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "bench: storage-open: %s; p95 %.1f ms when the day is known, %.1f ms when it is not\n", d.about, with, without)
	return []Measurement{{BudgetID: "call.open_p95", Values: []float64{with, without}}}, nil
}

// runStorageRetention drops one full day, detail and rows, and counts the
// rows that were deleted one by one, which must be none (SC-003).
func runStorageRetention(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	calls, err := callsPerDay(env.Profile.Dataset.CallsTargetDay)
	if err != nil || calls < 1 {
		return nil, cmp.Or(err, errors.New("the profile has no dataset"))
	}
	templates, err := typicalCalls()
	if err != nil {
		return nil, err
	}
	db, err := startBenchDB()
	if err != nil {
		return nil, err
	}
	defer db.stop()
	day := storage.DateOf(time.Now()).Add(-40)
	s, err := db.open(ctx, day)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if _, err := fill(ctx, s, templates, day, calls, calls); err != nil {
		return nil, err
	}
	m, err := postgres.OpenMaintenance(ctx, db.options())
	if err != nil {
		return nil, err
	}
	defer m.Close()
	policy := maintain.PolicyOf(config.Defaults())
	policy.PrepareDays = 0
	r := maintain.Runner{
		Policy: func() storage.Policy { return policy }, Clock: clock.Real(), Metrics: metrics.New(), Log: slog.New(slog.DiscardHandler),
		Events: func(e observe.Event) { fmt.Fprintf(os.Stderr, "bench: event %+v\n", e) },
	}
	before, err := db.written(ctx)
	if err != nil {
		return nil, err
	}
	res, err := r.Run(ctx, m)
	if err != nil {
		return nil, err
	}
	after, err := db.written(ctx)
	if err != nil {
		return nil, err
	}
	var took time.Duration
	var bytes int64
	dropped := 0
	for _, j := range res.Jobs {
		if j.Kind == storage.JobDrop && j.Result == storage.JobOK {
			dropped++
			took += j.EndedAt.Sub(j.StartedAt)
			bytes += *j.Bytes
		}
	}
	if res.Failed > 0 || dropped != 4 { // everything but the counts per minute
		return nil, fmt.Errorf("%d types dropped, %d steps failed", dropped, res.Failed)
	}
	// Sessions report what they did when they end.
	s.Close()
	m.Close()
	var deleted int64
	if err := db.admin(ctx, func(c *pgx.Conn) error {
		return c.QueryRow(ctx, "SELECT coalesce(sum(n_tup_del), 0)::bigint FROM pg_stat_user_tables WHERE schemaname = 'calls'").Scan(&deleted)
	}); err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "bench: storage-retention: a day of %d calls, %d MiB, dropped in %d ms with %d KiB written; %d rows deleted one by one\n",
		calls, bytes>>20, took.Milliseconds(), (after-before)>>10, deleted)
	return []Measurement{{BudgetID: "storage.drop_day", Values: []float64{float64(took.Microseconds()) / 1000}}, {BudgetID: "storage.deleted_rows", Values: []float64{float64(deleted)}}}, nil
}
