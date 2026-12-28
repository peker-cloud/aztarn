// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package goldenstage

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/assembly"
	assemblystage "github.com/peker-cloud/aztarn/internal/collector/assembly/goldenstage"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/golden"
)

func init() { golden.Register(golden.Stage{Name: "correlation", Run: run}) }

// Tag of the cases whose legs are looked at. The others have no expected
// file; the test of this package checks that nothing links their calls.
const Tag = "legs"

func run(in golden.Input) (golden.Node, error) {
	if !slices.Contains(in.Case.Tags, Tag) {
		return nil, nil
	}
	r, err := assemblystage.Load(in.Case)
	if err != nil {
		return nil, err
	}
	return Render(Correlate(r)), nil
}

// Call is a leg as it was stored.
type Call struct {
	ID       correlation.ID
	FirstNS  int64
	CallID   string
	Outcomes []correlation.Outcome // when it closed
}

// Correlate replays a case through an engine, as time goes by. It returns the
// calls in order and the links that were stored.
func Correlate(r *assemblystage.Replay) ([]Call, []correlation.Link) {
	w := &watch{engine: correlation.NewEngine(correlation.Options{Settings: r.Definitions.Correlation(), Window: window, MaxBytes: 64 << 20})}
	assemblystage.AssembleLive(r, assemblystage.Watch{Correlator: w, Tick: w.tick, Closed: w.closed})
	slices.SortFunc(w.calls, func(a, b Call) int {
		return cmp.Or(cmp.Compare(a.FirstNS, b.FirstNS), cmp.Compare(a.CallID, b.CallID))
	})
	return w.calls, w.links
}

// window is the default of correlation.window.
const window = 5 * time.Minute

type watch struct {
	engine *correlation.Engine
	calls  []Call
	links  []correlation.Link // the last row of each pair
}

func (w *watch) Summary(s assembly.Summary) {
	w.engine.Handle(&s.Leg, s.At)
	w.take()
}

func (w *watch) tick(now time.Time) {
	w.engine.Tick(now)
	w.take()
}

func (w *watch) closed(c *assembly.Call) {
	id := correlation.ID(c.UUID)
	w.calls = append(w.calls, Call{ID: id, FirstNS: c.FirstNS, CallID: c.CallID, Outcomes: w.engine.Outcomes(id)})
}

func (w *watch) take() {
	for _, c := range w.engine.Take() {
		if c.Kind != correlation.Row {
			continue
		}
		if i := slices.IndexFunc(w.links, func(l correlation.Link) bool { return l.A.ID == c.Link.A.ID && l.B.ID == c.Link.B.ID }); i >= 0 {
			w.links[i] = c.Link
		} else {
			w.links = append(w.links, c.Link)
		}
	}
}

// Render writes expected/correlation.yaml (012 contracts/golden-case.md).
func Render(calls []Call, links []correlation.Link) golden.Node {
	key := map[correlation.ID]int{}
	for i, c := range calls {
		key[c.ID] = i + 1
	}
	name := func(id correlation.ID) golden.Node { return golden.Str("c" + strconv.Itoa(key[id])) }
	links = slices.Clone(links)
	slices.SortFunc(links, func(a, b correlation.Link) int {
		return cmp.Or(cmp.Compare(key[a.A.ID], key[b.A.ID]), cmp.Compare(key[a.B.ID], key[b.B.ID]))
	})
	list := golden.List{}
	var edges []correlation.Edge
	for i := range links {
		l := &links[i]
		if !l.State.Joins() {
			continue
		}
		edges = append(edges, l.Edge())
		first := &l.Evidence[0]
		m := golden.NewMap().Set("legs", golden.List{name(l.A.ID), name(l.B.ID)}).
			Set("method", golden.Str(string(first.Method))).Set("kind", golden.Str(first.Method.Kind()))
		if l.Confidence != 0 {
			m.Set("confidence", golden.Int(int64(l.Confidence)))
		} else {
			m.Set("confidence", golden.Null())
		}
		if l.Transfer {
			m.Set("transfer", golden.Bool(true))
		}
		if first.InProgress {
			m.Set("in_progress", golden.Bool(true))
		}
		if len(l.Evidence) > 1 {
			also := golden.List{}
			for _, e := range l.Evidence[1:] {
				also = append(also, golden.Str(string(e.Method)))
			}
			m.Set("also", also)
		}
		list = append(list, m)
	}
	groups := golden.List{}
	done := map[correlation.ID]bool{}
	for _, c := range calls {
		g, ok := correlation.Build(c.ID, edges, func(id correlation.ID) correlation.Place { return correlation.Place{Start: int64(key[id])} })
		if !ok || done[c.ID] {
			continue
		}
		legs := golden.List{}
		for _, l := range g.Legs {
			done[l.ID] = true
			legs = append(legs, name(l.ID))
		}
		groups = append(groups, legs)
	}
	not := golden.List{}
	for _, c := range calls {
		for _, o := range c.Outcomes {
			if o.Result == correlation.NotEvaluated && o.Reason != correlation.Disabled {
				not = append(not, golden.NewMap().Set("leg", name(c.ID)).Set("method", golden.Str(string(o.Method))).Set("reason", golden.Str(string(o.Reason))))
			}
		}
	}
	return golden.NewMap().Set("links", list).Set("groups", groups).Set("not_evaluated", not)
}
