// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/storage/sqlite"
	"github.com/peker-cloud/aztarn/internal/synth"
)

// quality measures the views over time (spec 006 SC-007) and the space of
// their statistics (SC-009). Each quarter of an hour has the same calls, which
// are counted once by the collector's code and then stored with other times.
// The space is that of a whole day of minutes and one of quarters, against
// that of dataset.calls_target_day typical calls, of which some are stored to
// know their size.
func init() {
	RegisterSystem(SystemBench{Name: "quality", Named: true, Budgets: []string{"quality.view_p95", "quality.size"}, Run: runQuality})
}

const (
	qualityTrunks       = 50
	qualityNodes        = 10
	qualityDestinations = 20
	qualityRuns         = 60
)

// benchTrunks are the trunks of the callees of synth.
func benchTrunks(n int) []definitions.Trunk {
	out := make([]definitions.Trunk, n)
	for i := range out {
		out[i].Name = fmt.Sprintf("trunk-%02d", i)
		for _, network := range synth.CalleeNetworks(i, n) {
			out[i].Matches = append(out[i].Matches, definitions.Match{Network: network})
		}
	}
	return out
}

// quarterRow is a row of the quarter of an hour that is repeated.
type quarterRow struct {
	row    writeq.QualityRow
	offset time.Duration
}

// qualityQuarter counts the calls of a quarter of an hour, those in progress
// included.
func qualityQuarter(calls int) (minutes, quarter []quarterRow) {
	begin := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	clk := clock.NewFake(begin)
	c := quality.NewCollector(quality.Options{Limit: config.Defaults().Limits.QualityKeys, Clock: clk, Metrics: metrics.New(), Push: func(r writeq.Record) {
		for _, x := range r.(*writeq.QualityRows).Rows {
			if y := (quarterRow{x, x.At.Sub(begin)}); y.offset < 0 || y.offset >= quality.Quarter {
				continue
			} else if x.Quarter {
				quarter = append(quarter, y)
			} else {
				minutes = append(minutes, y)
			}
		}
	}})
	random := mrand.New(mrand.NewPCG(1, 2))
	type end struct {
		at time.Time
		p  *quality.Presence
		r  *writeq.CallRecord
	}
	var ends []end // by time: every call lasts the same
	next := begin.Add(quality.FlushEvery)
	step := quality.Quarter / time.Duration(calls)
	for i := range calls {
		at := begin.Add(time.Duration(i) * step)
		for !next.After(at) {
			clk.AdvanceTo(next)
			c.Flush(next)
			next = next.Add(quality.FlushEvery)
		}
		clk.AdvanceTo(at)
		for len(ends) > 0 && !ends[0].at.After(at) {
			c.Moved(ends[0].p, nil)
			c.Call(ends[0].r)
			ends = ends[1:]
		}
		in, out := random.IntN(qualityTrunks), random.IntN(qualityTrunks)
		node := fmt.Sprintf("edge-%d", random.IntN(qualityNodes))
		r := &writeq.CallRecord{
			FirstAt: at, LastAt: at.Add(100 * time.Second), Nodes: []string{node}, CountNode: &node, Trunk: new(fmt.Sprintf("trunk-%02d", in)), TrunkOut: new(fmt.Sprintf("trunk-%02d", out)),
			Destination: new(fmt.Sprintf("group-%02d", random.IntN(qualityDestinations))), SetupMS: new(int64(300 + random.ExpFloat64()*2500)),
		}
		status := []int{200, 200, 200, 200, 200, 200, 486, 487, 503, 404}[random.IntN(10)]
		if r.FinalStatus = &status; status == 200 {
			r.Outcome, r.AnswerAt, r.DurationMS = new("answered"), new(at.Add(3*time.Second)), new(int64(97_000))
			media := func() *writeq.RTPTotals {
				return &writeq.RTPTotals{Packets: 4850, Lost: uint64(random.ExpFloat64() * 20), JitterUS: new(int64(random.ExpFloat64() * 8000))}
			}
			r.RTPFwd, r.RTPRev, r.MediaClass, r.MOSx100 = media(), media(), new("both"), new(350+random.IntN(90))
		}
		if random.IntN(20) == 0 {
			rule := &definitions.Rules[random.IntN(len(definitions.Rules))]
			r.Findings = []writeq.Finding{{Rule: rule.ID, Severity: writeq.SeverityWarning}}
		}
		p := &quality.Presence{Node: node, TrunkIn: *r.Trunk, TrunkOut: *r.TrunkOut, Finding: len(r.Findings) > 0}
		c.Moved(nil, p)
		ends = append(ends, end{r.LastAt, p, r})
	}
	for _, e := range ends {
		c.Call(e.r)
	}
	clk.AdvanceTo(begin.Add(quality.Quarter))
	c.FlushAll(clk.Now())
	return minutes, quarter
}

// fillQuality stores the days before until, and the last one by minute.
func fillQuality(ctx context.Context, w storage.Writer, days int, until time.Time) (rows int, err error) {
	minutes, quarter := qualityQuarter(int(50 * quality.Quarter / time.Second))
	batch := &writeq.QualityRows{}
	flush := func() error {
		if len(batch.Rows) == 0 {
			return nil
		}
		rows += len(batch.Rows)
		err := w.Write(ctx, []writeq.Record{batch})
		batch = &writeq.QualityRows{}
		return err
	}
	for at := until.Add(-time.Duration(days) * query.Day); at.Before(until); at = at.Add(quality.Quarter) {
		list := quarter
		if !at.Before(until.Add(-query.Day)) {
			list = append(list[:len(list):len(list)], minutes...)
		}
		for _, x := range list {
			x.row.At = at.Add(x.offset)
			_, _ = rand.Read(x.row.ID[4:])
			binary.BigEndian.PutUint32(x.row.ID[:4], uint32(x.row.At.Unix())) // as the collector does
			if batch.Rows = append(batch.Rows, x.row); len(batch.Rows) == 20_000 {
				if err := flush(); err != nil {
					return rows, err
				}
			}
		}
	}
	return rows, flush()
}

// qualityStorage is what the benchmark needs of both engines.
type qualityStorage interface {
	search.Storage
	storage.QualityReader
	storage.Writer
	Measure(ctx context.Context) (map[storage.DayType]int64, error)
}

func runQuality(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	d := env.Profile.Dataset
	if d.Days < 1 || d.CallsTargetDay < 1 {
		return nil, errors.New("the profile has no dataset")
	}
	until := time.Now().UTC().Truncate(quality.Quarter)
	var prepared []storage.Date
	for i := range d.Days + 2 {
		prepared = append(prepared, storage.DateOf(time.Now()).Add(-i))
	}
	templates, err := typicalCalls()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "aztarn-bench-quality")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	db, err := startBenchDB()
	if err != nil {
		return nil, err
	}
	defer db.stop()
	pgStore, err := db.open(ctx, prepared...)
	if err != nil {
		return nil, err
	}
	defer pgStore.Close()
	lite, err := sqlite.Open(ctx, sqlite.Options{Dir: filepath.Join(dir, "data"), Metrics: metrics.New()}, sqlite.StartOptions{Days: prepared})
	if err != nil {
		return nil, err
	}
	defer lite.Close()

	type engine struct {
		name  string
		s     qualityStorage
		share float64
		about string
		err   error
	}
	engines := []*engine{{name: "PostgreSQL", s: pgStore}, {name: "SQLite", s: lite}}
	var wg sync.WaitGroup
	for _, e := range engines { // filled at the same time, measured one after the other
		wg.Go(func() {
			e.share, e.about, e.err = qualitySize(ctx, e.s, templates, d, until)
			fmt.Fprintf(os.Stderr, "bench: quality: %s: %s\n", e.name, e.about)
		})
	}
	wg.Wait()
	var p95s, shares []float64
	for _, e := range engines {
		if e.err != nil {
			return nil, fmt.Errorf("%s: %w", e.name, e.err)
		}
	}
	if err := db.admin(ctx, func(c *pgx.Conn) error { _, err := c.Exec(ctx, "VACUUM (FREEZE, ANALYZE)"); return err }); err != nil {
		return nil, err
	}
	for _, e := range engines {
		fmt.Fprintf(os.Stderr, "bench: quality: %s:\n", e.name)
		p95, err := measureViews(ctx, e.s, until)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.name, err)
		}
		p95s, shares = append(p95s, p95), append(shares, e.share)
	}
	return []Measurement{{BudgetID: "quality.view_p95", Values: p95s}, {BudgetID: "quality.size", Values: shares}}, nil
}

// qualitySize fills an engine and returns the statistics of a day as a
// percentage of the calls of a day.
func qualitySize(ctx context.Context, s qualityStorage, templates []*writeq.CallRecord, d Dataset, until time.Time) (share float64, about string, err error) {
	start := time.Now()
	size := func() (minutes, quarters, calls int64, err error) {
		m, err := s.Measure(ctx)
		return m[storage.TypeQualityMinute], m[storage.TypeMinute], m[storage.TypeCall] + m[storage.TypeDetail], err
	}
	m0, q0, c0, err := size()
	if err != nil {
		return 0, "", err
	}
	const sample = 10_000
	if _, err := fill(ctx, s, templates, storage.DateOf(until), sample, sample); err != nil {
		return 0, "", err
	}
	rows, err := fillQuality(ctx, s, d.Days, until)
	if err != nil {
		return 0, "", err
	}
	m1, q1, c1, err := size()
	if err != nil {
		return 0, "", err
	}
	day := float64(m1-m0) + float64(q1-q0)/float64(d.Days)
	perCall := float64(c1-c0) / sample
	calls := perCall * float64(d.CallsTargetDay)
	share = 100 * day / calls
	return share, fmt.Sprintf("%d rows written in %s; a day takes %.0f MiB by minute and %.1f MiB by quarter, %.1f %% of its %d calls of %.0f bytes", rows, time.Since(start).Round(time.Second),
		float64(m1-m0)/(1<<20), float64(q1-q0)/float64(d.Days)/(1<<20), share, d.CallsTargetDay, perCall), nil
}

// measureViews returns the p95 of the slowest view, in milliseconds.
func measureViews(ctx context.Context, s qualityStorage, until time.Time) (float64, error) {
	cfg := config.Defaults().Search
	sr := search.New(search.Options{Storage: s, Config: func() config.Search { return cfg }, Clock: clock.Real(), Metrics: metrics.New()})
	doc := &definitions.Document{Trunks: benchTrunks(qualityTrunks)}
	for i := range qualityDestinations {
		doc.Destinations = append(doc.Destinations, definitions.Destination{Name: fmt.Sprintf("group-%02d", i), Prefixes: []string{fmt.Sprintf("555%02d", i)}})
	}
	set := definitions.Compile(doc)
	views := quality.NewViews(quality.ViewOptions{
		Storage: s, Pending: func(bool, time.Time, time.Time, func(time.Time, quality.Key, *quality.Values)) {}, Definitions: func() *definitions.Set { return set }, Limited: sr.Limited,
		DefaultRange: func() time.Duration { return cfg.DefaultRange.D() }, Minutes: func() time.Duration { return config.Defaults().Storage.Retention.QualityMinute.D() }, Clock: clock.Real(),
	})
	one := []int{definitions.MetricIndex("ner")}
	all := make([]int, len(definitions.ViewMetrics))
	for i := range all {
		all[i] = i
	}
	last := func(d time.Duration) query.RangeText {
		return query.RangeText{From: until.Add(-d).Format(time.RFC3339), To: until.Format(time.RFC3339)}
	}
	trunk := []string{"trunk-07"}
	few, err := access.Nodes("edge-1", "edge-2", "edge-3")
	if err != nil {
		return 0, err
	}
	history := func(ctx context.Context, r quality.Request) error { _, err := views.Concurrency(ctx, r); return err }
	view := func(ctx context.Context, r quality.Request) error { _, err := views.View(ctx, r); return err }
	var slowest float64
	for _, x := range []struct {
		name     string
		budgeted bool
		r        quality.Request
		run      func(context.Context, quality.Request) error
	}{
		{"the map, 12 hours of 50 trunks", true, quality.Request{By: quality.ByTrunk, Metrics: one, Range: last(12 * time.Hour)}, view},
		{"the same with 4 weeks before", true, quality.Request{By: quality.ByTrunk, Metrics: one, Range: last(12 * time.Hour), Weeks: 4}, view},
		{"30 days of a trunk, every metric", true, quality.Request{Trunks: trunk, Metrics: all, Range: last(30 * query.Day)}, view},
		{"the same with 4 weeks before", true, quality.Request{Trunks: trunk, Metrics: all, Range: last(30 * query.Day), Weeks: 4}, view},
		{"12 hours of 50 trunks, limited to 3 nodes", true, quality.Request{By: quality.ByTrunk, Metrics: one, Range: last(12 * time.Hour), Identity: &access.Identity{ID: "few", Scope: few}}, view},
		{"concurrent calls, 6 hours of a trunk by minute", false, quality.Request{Trunks: trunk, Range: last(6 * time.Hour), Weeks: 1}, history},
		{"concurrent calls, 30 days of 50 trunks", false, quality.Request{By: quality.ByTrunk, Range: last(30 * query.Day)}, history},
	} {
		if x.r.Identity == nil {
			x.r.Identity = &access.Identity{ID: "all", Scope: access.Everything()}
		}
		var took []float64
		for range qualityRuns + 1 {
			start := time.Now()
			if err := x.run(ctx, x.r); err != nil {
				return 0, fmt.Errorf("%s: %w", x.name, err)
			}
			took = append(took, float64(time.Since(start).Microseconds())/1000)
		}
		first := took[0]
		took = took[1:] // the first one opens the connection and fills the caches
		p95 := percentile(took, 95)
		fmt.Fprintf(os.Stderr, "bench: quality:   %-50s p50 %7.1f ms  p95 %7.1f ms, the first %7.1f ms\n", x.name, median(took), p95, first)
		if x.budgeted {
			slowest = max(slowest, p95)
		}
	}
	return slowest, nil
}
