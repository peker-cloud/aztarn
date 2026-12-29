// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package closer

import (
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis"
	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// inProgress are the rules that are evaluated before the close (006 FR-026).
var inProgress = []int{definitions.RuleIndex("media.one-way"), definitions.RuleIndex("media.none")}

// Paused implements assembly.Looker.
func (a *Analysis) Paused() bool { return a.AnalysisDeps.Paused != nil && a.AnalysisDeps.Paused() }

// Wait implements assembly.Looker.
func (a *Analysis) Wait(c *assembly.Call) (shortest, longest time.Duration, ok bool) {
	set, n := a.Set(), c.Named()
	for _, rule := range inProgress {
		for _, node := range c.Nodes {
			s := set.Rule(rule, definitions.Of{Tenant: n.Tenant, TenantOut: n.TenantOut, Node: node, Trunk: n.TrunkIn, TrunkOut: n.TrunkOut})
			if !s.Enabled {
				continue
			}
			least, suppressed := analysis.Seconds(s.Params[0].Value), analysis.Seconds(s.Params[1].Value)
			if !ok || least < shortest {
				shortest = least
			}
			longest, ok = max(longest, least, suppressed), true
		}
	}
	return shortest, longest, ok
}

// Look implements assembly.Looker, with the evaluation of the close.
func (a *Analysis) Look(c *assembly.Call, end int64, kept any) (found []live.Provisional, keep any) {
	start, set, corr := time.Now(), a.Set(), corrections(c)
	why := analysis.Protect(func() {
		look, _ := kept.(*analysis.Look)
		if look == nil {
			rec := &writeq.CallRecord{Partial: c.Partial, FromURI: text(c.FromURI, maxURI), LastAt: nsTime(c.LastNS), Nodes: nodeIDs(c.Nodes)}
			rec.Trunk, rec.TrunkOut = opt(c.Named().TrunkIn), opt(c.Named().TrunkOut)
			times(rec, c, c.InitialInvites())
			look = analysis.NewLook(rec, &callv1.CallDetail{Hops: hops(c)}, set)
		}
		now := &callv1.CallDetail{}
		for _, f := range c.Flows {
			now.Flows = append(now.Flows, &callv1.Flow{NodeId: f.Node, Snapshot: f.Snapshot, AtAnswer: f.AtAnswer, Series: f.Series.Steps()})
		}
		seen(now, c, corr)
		if len(c.Overflow) == 0 {
			for _, x := range look.At(now, end, set, &analysis.Options{Rules: a.Rules, Only: inProgress, Failed: a.Failed, Suppressing: a.suppressing(), At: time.Unix(0, end)}) {
				found = append(found, provisional(&x))
			}
		}
		keep = look
	})
	if why != "" {
		if a.Failed != nil {
			a.Failed("", why)
		}
		return nil, nil
	}
	a.looked.Observe(time.Since(start).Seconds())
	// The order of the rules, so that the same findings compare equal.
	slices.SortStableFunc(found, func(x, y live.Provisional) int {
		return definitions.RuleIndex(x.Rule) - definitions.RuleIndex(y.Rule)
	})
	return found, keep
}

func provisional(x *analysis.SoFar) live.Provisional {
	p := live.Provisional{
		Rule: x.Rule, Severity: x.Severity.String(), Direction: x.Direction, Since: *x.From,
		Threshold: live.Threshold{Value: x.Threshold.Value, Unit: x.Threshold.Unit, Set: x.Threshold.Origin == writeq.OriginSet}, SuppressedBy: x.SuppressedBy,
	}
	if !x.Open {
		p.Until = x.To
	}
	return p
}
