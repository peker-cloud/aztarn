// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/analysis/goldenstage"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/golden"
)

// analysis measures what the measurements and the rules add to the close of a
// call (spec 006 SC-004): every call of the golden corpus, which has the
// unusual ones as often as the usual ones, and calls with 1,000 messages. It
// runs on every platform, on one core.
func init() {
	RegisterSystem(SystemBench{Name: "analysis", Named: true, Budgets: []string{"analysis.close_mean"}, Run: runAnalysis})
}

const (
	analysisTime     = 20 * time.Second // of each group, about
	analysisMessages = 1000
)

func runAnalysis(ctx context.Context, env *SystemEnv) ([]Measurement, error) {
	cases, errs := golden.LoadCorpus(filepath.Join(env.Root, "testdata", "golden"))
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	var calls, long []goldenstage.Closed
	for _, c := range cases {
		list, _, err := goldenstage.Calls(c)
		if err != nil {
			return nil, err
		}
		for _, x := range list {
			calls = append(calls, x)
			if y, ok := longCall(x); ok && len(long) < 10 {
				long = append(long, y)
			}
		}
	}
	if len(calls) == 0 || len(long) == 0 {
		return nil, errors.New("the golden corpus has no calls")
	}
	mean, err := analysisOf(ctx, "calls of the golden corpus", calls)
	if err != nil {
		return nil, err
	}
	// Informational: the budget is of the mean call.
	if _, err := analysisOf(ctx, fmt.Sprintf("calls with %d messages", analysisMessages), long); err != nil {
		return nil, err
	}
	return []Measurement{{BudgetID: "analysis.close_mean", Values: []float64{mean}, Reduce: "mean"}}, nil
}

// longCall repeats the messages of an answered call with both nodes and SDP as
// new requests of its dialog.
func longCall(x goldenstage.Closed) (goldenstage.Closed, bool) {
	hops := x.Detail.Hops
	if len(hops) < 5 || len(x.Record.Nodes) < 2 || x.Record.AnswerAt == nil {
		return x, false
	}
	d := proto.CloneOf(x.Detail)
	length := hops[len(hops)-1].Observations[0].CorrectedNs - hops[0].Observations[0].CorrectedNs + int64(time.Millisecond)
	for n := 1; len(d.Hops) < analysisMessages; n++ {
		for _, h := range hops {
			y := proto.CloneOf(h)
			y.Seq = uint32(len(d.Hops) + 1)
			for _, o := range y.Observations {
				o.CaptureNs += int64(n) * length
				o.CorrectedNs += int64(n) * length
				o.Raw = bytes.Replace(o.Raw, []byte("CSeq: "), fmt.Appendf(nil, "CSeq: %d", n), 1)
			}
			d.Hops = append(d.Hops, y)
		}
	}
	d.Hops = d.Hops[:analysisMessages]
	r := *x.Record
	r.LastAt = r.LastAt.Add(time.Duration(int64(analysisMessages/len(hops)) * length))
	return goldenstage.Closed{Record: &r, Detail: d}, true
}

// analysisOf returns the mean of a call, in milliseconds. What it writes on the
// call is measured too, on copies.
func analysisOf(ctx context.Context, name string, calls []goldenstage.Closed) (float64, error) {
	set := definitions.Compile(&definitions.Document{Trunks: benchTrunks(50)})
	var failed error
	took := make([]time.Duration, len(calls))
	rounds := 0
	for start := time.Now(); time.Since(start) < analysisTime && ctx.Err() == nil; rounds++ {
		for i, c := range calls {
			r, d := *c.Record, proto.CloneOf(c.Detail)
			at := time.Now()
			res := analysis.Analyze(&r, d, set, analysis.Options{Rules: rules.All, Failed: func(rule, why string) { failed = fmt.Errorf("rule %s: %s", rule, why) }})
			res.Fill(&r, d, set.Ref())
			took[i] += time.Since(at)
		}
	}
	if err := errors.Join(ctx.Err(), failed); err != nil {
		return 0, err
	}
	each := make([]float64, len(calls))
	var mean float64
	for i := range took {
		each[i] = took[i].Seconds() * 1000 / float64(rounds)
		mean += each[i] / float64(len(calls))
	}
	fmt.Fprintf(os.Stderr, "bench: analysis: %d %s, %d times each: %.3f ms on average, p95 %.3f ms, the slowest %.3f ms\n", len(calls), name, rounds, mean, percentile(each, 95), slices.Max(each))
	return mean, nil
}
