// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"cmp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/collector/closer"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
)

// repeatAnalysisEvent is how often the same condition of the analysis is
// told. The metrics count each one.
const repeatAnalysisEvent = 10 * time.Minute

// analysisAtClose is the analysis of the calls that close, with the
// definitions in use.
func (rt *Runtime) analysisAtClose() *closer.Analysis {
	var last atomic.Int64
	last.Store(-int64(repeatAnalysisEvent))
	started := rt.Clock.Now()
	busy := func() bool {
		limit := float64(rt.Config().DeepSearch.PauseQueuePct)
		fill := 100 * rt.Queue.Fill()
		if fill <= limit {
			return false
		}
		if at, before := int64(rt.Clock.Now().Sub(started)), last.Load(); at-before >= int64(repeatAnalysisEvent) && last.CompareAndSwap(before, at) {
			rt.Events.Add(observe.Event{Type: observe.EventRulesSkipped, Subject: "write_queue", Value: fill, Threshold: limit, Unit: "percent"})
		}
		return true
	}
	var mu sync.Mutex
	told := map[string]time.Time{}
	failed := func(rule, why string) {
		now := rt.Clock.Now()
		mu.Lock()
		at, ok := told[rule]
		again := !ok || now.Sub(at) >= repeatAnalysisEvent
		if again {
			told[rule] = now
		}
		mu.Unlock()
		if again {
			rt.Events.Add(observe.Event{Type: observe.EventRuleFailed, Subject: cmp.Or(rule, "analysis"), Value: 1, Unit: "items", Detail: why})
		}
	}
	return closer.NewAnalysis(closer.AnalysisDeps{Set: rt.Definitions.Current, Rules: rules.All, Metrics: rt.Metrics, Busy: busy, Failed: failed})
}
