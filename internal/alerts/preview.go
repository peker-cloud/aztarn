// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"context"
	"time"

	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// MaxPreview is how many alerts a preview shows.
const MaxPreview = 1000

// PreviewOptions are a rule and the past in which it is tried.
type PreviewOptions struct {
	Rule     definitions.AlertRule
	Set      *definitions.Set
	Past     Past
	Nodes    []NodeFact
	From, To time.Time
	Minutes  bool // with the statistics by minute
	Zone     *time.Location
	Settings Settings // of the engine
}

// Preview says which alerts a rule would have had. The statistics are by when
// the calls started, so it is approximate (R-16).
type Preview struct {
	Step   time.Duration
	Alerts []Alert // from the oldest one; those that still fired have no end
	More   int     // left out
}

// CanPreview tells whether the statistics have what a rule looks at. They do
// not have the calls that a search finds, those in progress at a moment, nor
// the state of Aztarn.
func CanPreview(r *definitions.AlertRule) bool {
	b := r.Basis()
	return r.Limits.Query == "" && (b == definitions.BasisEnded || b == definitions.BasisStarted)
}

// kept is a row of the statistics until its time comes.
type kept struct {
	name string
	v    *quality.Values
}

// NewPreview evaluates the rule as the engine does, with the stored
// statistics as the calls and with their steps as the intervals.
func NewPreview(ctx context.Context, o PreviewOptions) (*Preview, error) {
	out := &Preview{Step: quality.Quarter}
	chunk := 24 * time.Hour
	if o.Minutes {
		out.Step, chunk = time.Minute, 2*time.Hour
	}
	def := o.Rule
	def.ID, def.Enabled, def.Destinations, def.Reminder = "preview", true, nil, 0
	// A step has the condition during all of it.
	less := func(d time.Duration) *int { return new(int(max(d-out.Step, 0) / time.Second)) }
	def.For, def.RecoverAfter = less(def.ForTime()), less(def.RecoverTime())
	doc := *o.Set.Document()
	doc.Alerts.Rules = []definitions.AlertRule{def}

	s := newSeries(&def, out.Step)
	lead := time.Duration(s.shape.parts) * (def.WindowTime() + s.shape.width)
	begin := o.From.Truncate(out.Step).Add(-lead).Truncate(out.Step)
	clk := clock.NewFake(begin)
	set := definitions.Compile(&doc)
	o.Settings.Interval = out.Step
	add := func(list []Alert) error {
		for i := range list {
			switch {
			case list[i].More():
				out.More += int(list[i].Highest.Value)
			case len(out.Alerts) >= MaxPreview:
				out.More++
			default:
				out.Alerts = append(out.Alerts, list[i])
			}
		}
		return nil
	}
	e := New(Options{
		Clock: clk, Definitions: func() *definitions.Set { return set }, Past: o.Past, Zone: o.Zone, Settings: o.Settings, Keep: add,
		Facts: func() *Facts { return &Facts{Nodes: o.Nodes} },
	})
	e.Evaluate()
	s = e.feed.series[0]
	codes, q := statusesOf(def.Parameters.Codes), requestOf(&def)
	q.Minutes = o.Minutes
	for from := begin; from.Before(o.To); from = from.Add(chunk) {
		to := from.Add(chunk)
		if to.After(o.To) {
			to = o.To.Truncate(out.Step)
		}
		for _, p := range e.pasts {
			// With an hour on each side: the clocks may have changed meanwhile.
			got, err := p.read(ctx, o.Past, from.Add(-time.Hour), chunk+2*time.Hour+quality.Quarter)
			if err != nil {
				return nil, err
			}
			p.take(got)
		}
		rows := map[int64][]kept{}
		q.From, q.To = from, to
		if err := o.Past.Past(ctx, q, func(at time.Time, name string, v *quality.Values) {
			rows[at.Unix()] = append(rows[at.Unix()], kept{name, v})
		}, func(time.Time) {}); err != nil {
			return nil, err
		}
		for at := from; at.Before(to); at = at.Add(out.Step) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			e.feed.mu.Lock()
			for _, x := range rows[at.Unix()] {
				s.stored(x.name, s.slot(at.Sub(begin)), x.v, codes, &def.Parameters, &e.feed.budget)
			}
			e.feed.mu.Unlock()
			clk.AdvanceTo(at.Add(out.Step))
			e.Evaluate()
		}
	}
	add(e.Alerts())
	return out, nil
}
