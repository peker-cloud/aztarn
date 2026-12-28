// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package webrig

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// Observed writes that the collector was running in a time, which a rig that
// begins now was not.
func (r *Rig) Observed(from, to time.Time) {
	r.t.Helper()
	rows := &writeq.QualityRows{}
	for quarter, step := range map[bool]time.Duration{false: time.Minute, true: quality.Quarter} {
		for at := from.Truncate(step); at.Before(to); at = at.Add(step) {
			v := quality.Values{Concurrency: quality.Concurrency{Observed: min(step, to.Sub(at)).Milliseconds()}}
			rows.Rows = append(rows.Rows, writeq.QualityRow{QualityKey: writeq.QualityKey{Scope: writeq.ScopeTotal}, ID: writeq.UUID(assembly.NewUUID()), At: at, Quarter: quarter, Values: v.Encode()})
		}
	}
	r.Queue.Push(rows)
	r.Until("the statistics to be stored", func() bool { return r.Queue.Len() == 0 })
}

// progress stores the calls in progress of a time, as a collector that saw
// them would have.
func (r *Rig) progress(calls []*writeq.CallRecord, from, to time.Time) {
	r.t.Helper()
	type event struct {
		at            time.Time
		before, after *quality.Presence
	}
	var events []event
	for _, c := range calls {
		p := &quality.Presence{Node: *c.CountNode, TrunkIn: *c.Trunk, TrunkOut: *c.TrunkOut}
		events = append(events, event{c.FirstAt, nil, p})
		if len(c.Findings) > 0 {
			found := *p
			found.Finding = true
			events = append(events, event{*c.AnswerAt, p, &found})
			p = &found
		}
		events = append(events, event{c.LastAt, p, nil})
	}
	slices.SortStableFunc(events, func(a, b event) int { return a.at.Compare(b.at) })
	clk := clock.NewFake(from)
	col := quality.NewCollector(quality.Options{Push: r.Queue.Push, Limit: 100, Clock: clk, Metrics: metrics.New()})
	pass := func(until time.Time) {
		for clk.Now().Before(until) {
			clk.Advance(min(quality.FlushEvery, until.Sub(clk.Now())))
			col.Flush(clk.Now())
		}
	}
	for _, e := range events {
		if !e.at.Before(to) {
			break
		}
		pass(e.at)
		col.Moved(e.before, e.after)
	}
	pass(to)
	col.FlushAll(clk.Now())
	r.Until("the calls in progress to be stored", func() bool { return r.Queue.Len() == 0 })
}

// failures tells whether a moment is in the hours with failures.
func failures(now, at time.Time) bool {
	ago := now.Sub(at)
	return ago > 4*time.Hour && ago < 7*time.Hour
}

// Traffic defines three trunks and stores a day of synthetic calls through
// them until now, the same in every run. One of them has a time with
// failures.
func (r *Rig) Traffic() {
	r.t.Helper()
	d := r.Definitions.Current().Document().Clone()
	d.Trunks = []definitions.Trunk{
		{Name: "carrier-a", Label: "Carrier A", Matches: []definitions.Match{{Network: "198.51.100.0/25"}}},
		{Name: "carrier-b", Label: "Carrier B", Matches: []definitions.Match{{Network: "198.51.100.128/25"}}},
		{Name: "customer", Label: "Customer", Matches: []definitions.Match{{Network: "192.0.2.0/24"}}},
	}
	d.Destinations = []definitions.Destination{{Name: "mobile", Prefixes: []string{"5551"}}, {Name: "national", Prefixes: []string{"555"}}}
	if _, err := r.Definitions.Change(d.Version, "root", d, func(_, _ *definitions.Document) error { return nil }); err != nil {
		r.t.Fatal(err)
	}
	now := r.Clock.Now().UTC()
	from := now.Add(-26 * time.Hour).Truncate(time.Hour)
	random := rand.New(rand.NewPCG(1, 2))
	var calls []*writeq.CallRecord
	minutes := &writeq.AggregateRows{}
	for at, n := from, 0; at.Before(now.Add(-time.Minute)); n++ {
		hour := at.Hour()
		pause := 25 * time.Second
		if hour < 7 || hour > 20 {
			pause = 100 * time.Second
		}
		if failures(now, at) { // the most calls, at whatever hour this runs
			pause = 20 * time.Second
		}
		c := &writeq.CallRecord{
			CallID: fmt.Sprintf("traffic-%d@example.com", n), FirstAt: at, Nodes: []string{"edge-a", "edge-b"}, CountNode: new("edge-a"), Trunk: new("customer"), TrunkOut: new("carrier-a"), Destination: new("national"),
			Caller: new(fmt.Sprintf("555010%d", n%10)), Callee: new(fmt.Sprintf("555%d020%d", 1+n%2, n%10)), Hops: 5,
		}
		if n%3 == 0 {
			c.TrunkOut, c.CountNode, c.Nodes, c.Destination = new("carrier-b"), new("edge-b"), []string{"edge-b"}, new("mobile")
		}
		x := random.Float64()
		failing := 0.04
		if *c.TrunkOut == "carrier-b" && failures(now, at) {
			failing = 0.35
		}
		status := 200
		switch {
		case x < failing:
			status = 503
		case x < failing+0.10:
			status = 486
		case x < failing+0.25:
			status = 487
		}
		c.FinalStatus, c.SetupMS = &status, new(int64(900+random.IntN(2500)))
		c.LastAt = at.Add(20 * time.Second)
		if status == 200 {
			length := time.Duration(30+random.IntN(200)) * time.Second
			c.AnswerAt, c.DurationMS, c.Outcome, c.LastAt = new(at.Add(8*time.Second)), new(length.Milliseconds()), new("answered"), at.Add(8*time.Second+length)
			lost := uint64(random.IntN(60))
			media := func() *writeq.RTPTotals {
				return &writeq.RTPTotals{Packets: uint64(length / (20 * time.Millisecond)), Lost: lost, JitterUS: new(int64(2000 + random.IntN(15000)))}
			}
			c.RTPFwd, c.RTPRev, c.MediaClass, c.MOSx100, c.MOSEstimated = media(), media(), new("both"), new(410+random.IntN(30)), new(true)
			if n%50 == 7 {
				c.RTPRev, c.MediaClass = nil, new("one_way")
				c.Findings = []writeq.Finding{{Rule: "media.one-way", Severity: writeq.SeverityWarning, From: c.AnswerAt, Direction: "from_callee"}}
			}
		}
		result := assembly.OutcomeFailed
		switch status {
		case 200:
			result = assembly.OutcomeAnswered
		case 487:
			result = assembly.OutcomeCancelled
		}
		minutes.Rows = append(minutes.Rows, writeq.AggregateRow{RowID: c.CallID, Minute: at.Truncate(time.Minute), Node: c.Nodes[0], SourceAddr: "192.0.2.10", Kind: writeq.KindOutcome, Name: result, Count: 1})
		calls = append(calls, c)
		at = at.Add(pause/2 + time.Duration(random.Int64N(int64(pause))))
	}
	r.Queue.Push(minutes)
	r.Count(calls...)
	r.Quality.FlushAll(r.Clock.Now())
	r.progress(calls, from, now)
}
