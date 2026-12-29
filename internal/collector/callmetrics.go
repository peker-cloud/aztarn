// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package collector

import (
	"cmp"
	"slices"
	"time"

	agentmetrics "github.com/peker-cloud/aztarn/internal/agent/metrics"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// agentSilent is how long after its last values an agent has no series.
const agentSilent = 5 * time.Minute

// callMetrics counts calls for /metrics. It is told of the same calls as the
// statistics of quality.
type callMetrics struct{ to *metrics.Calls }

func placeOf(p *quality.Presence) *metrics.CallPlace {
	return &metrics.CallPlace{Node: p.Node, TrunkIn: p.TrunkIn, TrunkOut: p.TrunkOut, Tenant: p.Tenant, TenantOut: p.TenantOut}
}

// Moved implements quality.Observer.
func (c callMetrics) Moved(before, after *quality.Presence) {
	if after == nil || after.Partial {
		return
	}
	var was *metrics.CallPlace
	if before != nil {
		if was = placeOf(before); *was == *placeOf(after) {
			return
		}
	}
	c.to.Started(was, placeOf(after))
}

// Ended implements quality.Observer.
func (c callMetrics) Ended(r *writeq.CallRecord, v *quality.Values) {
	text := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	p := metrics.CallPlace{Node: text(r.CountNode), TrunkIn: text(r.Trunk), TrunkOut: text(r.TrunkOut), Tenant: text(r.Tenant), TenantOut: text(r.TenantOut)}
	if p.Node == "" && len(r.Nodes) > 0 {
		p.Node = r.Nodes[0]
	}
	n := &v.Counts
	e := metrics.CallEnd{
		Attempt: n[quality.Attempts] > 0, Effective: n[quality.Effective] > 0, MediaKnown: n[quality.MediaKnown] > 0, OneWay: n[quality.MediaOneWay] > 0, NoMedia: n[quality.MediaNone] > 0,
		PacketsExpected: uint64(n[quality.PacketsExpected]), PacketsLost: uint64(n[quality.PacketsLost]), SRD: -1, Duration: -1, Jitter: quality.Jitter(r).Seconds(), MOS: -1,
	}
	if n[quality.Answered] == 0 {
		e.Result = len(metrics.CallResults) - 1
		if len(v.Codes) > 0 && v.Codes[0].Status >= 300 && v.Codes[0].Status < 700 {
			e.Result = v.Codes[0].Status/100 - 2
		}
	} else {
		if r.SetupMS != nil {
			e.SRD = float64(*r.SetupMS) / 1000
		}
		if r.DurationMS != nil {
			e.Duration = float64(*r.DurationMS) / 1000
		}
	}
	if r.MOSx100 != nil {
		e.MOS = float64(*r.MOSx100) / 100
	}
	c.to.Ended(&p, &e)
}

// countCalls joins the metrics of calls and of agents to /metrics.
func (rt *Runtime) countCalls() *metrics.Page {
	calls := metrics.NewCalls(rt.Metrics, rt.Config().Observe.MaxSeries, func(limit int) {
		rt.Events.Add(observe.Event{Type: observe.EventMetricsFolded, Subject: "metrics", Value: float64(limit), Threshold: float64(limit), Unit: "items"})
	})
	rt.Quality.Subscribe(callMetrics{calls}, nil)
	rt.Definitions.Watch(func(s *definitions.Set) {
		trunks := map[string]bool{}
		for _, t := range s.Document().Trunks {
			trunks[t.Name] = true
		}
		calls.Keep(func(n string) bool { return trunks[n] }, func(n string) bool { return s.Tenant(n) != nil })
	})
	return &metrics.Page{
		Registry: rt.Metrics, Calls: calls, Agents: rt.agentValues, AgentFamilies: agentFamilies(),
		Progress: func() {
			rt.Quality.Present(func(now map[quality.Presence]int) {
				calls.Progress(func(yield func(metrics.CallPlace, int)) {
					for p, n := range now {
						yield(*placeOf(&p), n)
					}
				})
			})
		},
		Tenant: func(trunk string) string {
			t, _ := rt.Definitions.Current().TenantsOf(trunk, "", "")
			return t
		},
	}
}

// setNames applies who sees names in /metrics. A token that cannot be read any
// more is none, which its check of the configuration said before.
func (rt *Runtime) setNames(cfg *config.Config) {
	token, err := cfg.MetricsToken(config.HostEnv())
	if err != nil {
		rt.Log.Error("the token of the metrics cannot be read", "error", err)
	}
	rt.Observe.SetNames(observe.Names{Who: cfg.Observe.Names, Token: token})
}

func agentFamilies() (out []metrics.AgentFamily) {
	for _, f := range agentmetrics.Families {
		out = append(out, metrics.AgentFamily{Name: f.Name, Exposed: agentmetrics.Prefix + f.Name, Counter: f.Kind == agentmetrics.KindCounter})
	}
	return out
}

// agentValues are the last ones of the agents that are not silent.
func (rt *Runtime) agentValues() (out []metrics.Agent) {
	now := rt.Clock.Now()
	for _, n := range rt.Nodes.List() {
		if m := n.AgentMetrics; m != nil && n.Connection != nodes.Revoked && now.Sub(n.LastDataAt) < agentSilent {
			out = append(out, metrics.Agent{Node: n.ID, Counters: m.Counters, Gauges: m.Gauges})
		}
	}
	slices.SortFunc(out, func(a, b metrics.Agent) int { return cmp.Compare(a.Node, b.Node) })
	return out[:min(len(out), metrics.MaxNodes)]
}
