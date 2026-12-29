// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// reading is what a rule finds for one object in an evaluation.
type reading struct {
	name  string
	value *Value
	// known: the value was measured in enough calls. Otherwise it says
	// nothing about the thresholds.
	known   bool
	crosses [2]bool // each level of the rule
	// expires: a condition without a state, which starts at once and ends by
	// itself.
	expires bool
}

// level is a threshold of a rule with its severity, or only a severity.
type level struct {
	severity  string
	threshold *float64
	which     int // in measured.matching
}

func levelsOf(r *definitions.AlertRule) (out []level) {
	if t := definitions.TypeOf(r.Type); t != nil && !t.Value {
		return []level{{severity: r.AlertSeverity()}}
	}
	if r.Warning != nil {
		out = append(out, level{"warning", r.Warning, 0})
	}
	if r.Critical != nil {
		out = append(out, level{"critical", r.Critical, 1})
	}
	return out
}

// names lists the objects that a rule about calls looks at: those with calls
// and, where having none says something, those that could have.
func (r *rule) names(set *definitions.Set, nodes map[string]NodeFact, past map[string]bool) map[string]bool {
	s, by := r.series, r.def.Division()
	out := make(map[string]bool, len(r.order)+1)
	for n := range s.rings {
		out[n] = true
	}
	for n := range s.now {
		out[n] = true
	}
	for n := range past {
		out[n] = true
	}
	for n, st := range r.objects {
		if st.alert != nil { // the others are forgotten with their calls
			out[n] = true
		}
	}
	l := &r.def.Limits
	listed := map[string][]string{definitions.ByTrunk: l.Trunks, definitions.ByNode: l.Nodes, definitions.ByTenant: l.Tenants, definitions.ByDestination: l.Destinations}[by]
	switch {
	case by == definitions.ByAll:
		out[""] = true
	case len(listed) > 0:
		for _, n := range listed {
			if r.exists(set, nodes, n) {
				out[n] = true
			}
		}
	case r.shown.Under && r.shown.Counted || r.def.Type == definitions.AlertNoCalls:
		// Without calls there is nothing that would name them.
		switch by {
		case definitions.ByTrunk:
			for i := range set.Document().Trunks {
				if t := &set.Document().Trunks[i]; t.Enabled == nil || *t.Enabled {
					out[t.Name] = true
				}
			}
		case definitions.ByTenant:
			for i := range set.Document().Tenants {
				out[set.Document().Tenants[i].Name] = true
			}
		case definitions.ByDestination:
			for i := range set.Document().Destinations {
				out[set.Document().Destinations[i].Name] = true
			}
		case definitions.ByNode:
			for n := range nodes {
				out[n] = true
			}
		}
	}
	if by == definitions.ByNode {
		for n := range out {
			if nodes[n].Revoked {
				delete(out, n)
			}
		}
	}
	return out
}

// exists tells whether an object of the rule is still there. A node is known
// when it was seen, and is only gone when it was revoked.
func (r *rule) exists(set *definitions.Set, nodes map[string]NodeFact, name string) bool {
	return exists(set, nodes, r.def.Division(), name)
}

func exists(set *definitions.Set, nodes map[string]NodeFact, kind, name string) bool {
	if name == quality.None || name == quality.Other {
		return true
	}
	d := set.Document()
	switch kind {
	case definitions.ByTrunk:
		return slices.ContainsFunc(d.Trunks, func(t definitions.Trunk) bool { return t.Name == name })
	case definitions.ByTenant:
		return set.Tenant(name) != nil
	case definitions.ByDestination:
		return slices.ContainsFunc(d.Destinations, func(t definitions.Destination) bool { return t.Name == name })
	case definitions.ByNode:
		return !nodes[name].Revoked
	}
	return true
}

// missing lists the names of the limits that do not exist, and tells whether
// a list has no other ones.
func (r *rule) missing(set *definitions.Set, nodes map[string]NodeFact) (names []string, all bool) {
	l := &r.def.Limits
	for _, x := range []struct {
		kind string
		list []string
	}{{definitions.ByTenant, l.Tenants}, {definitions.ByTrunk, l.Trunks}, {definitions.ByNode, l.Nodes}, {definitions.ByDestination, l.Destinations}} {
		n := 0
		for _, name := range x.list {
			if !exists(set, nodes, x.kind, name) {
				names = append(names, name)
				n++
			}
		}
		all = all || n > 0 && n == len(x.list)
	}
	return names, all
}

// read measures an object of a rule about calls.
func (r *rule) read(name string, usual func(name string) (value float64, of int64), now time.Time) reading {
	out := reading{name: name, value: &Value{Unit: r.shown.Unit, At: now.UTC()}}
	s, def, v := r.series, r.def, out.value
	var m measured
	if s.basis == definitions.BasisNow {
		n := s.now[name]
		m = measured{float64(n), n, [2]int64{n, n}}
	} else {
		m = s.of(&s.sums(name)[0], def.Parameters.PercentileInUse(), def.Parameters.Share)
		if s.basis == definitions.BasisStarted {
			m.matching = [2]int64{m.calls, m.calls}
		}
	}
	v.Value, v.Calls = m.value, m.calls
	least := int64(def.Calls())
	out.known = v.Calls >= least
	compare := func(before float64, of int64) {
		// A number of attempts is its own number of calls: that there are none
		// any more is a change too.
		if out.known = out.known && of >= least; s.name == definitions.AlertAttempts {
			out.known = max(v.Calls, of) >= least
		}
		at := v.Value
		if v.Measured, v.Usual = &at, &before; before <= 0 {
			v.Value, out.known = 0, false // nothing to compare with
			return
		}
		v.Value = 100 * (at - before) / before
	}
	switch def.Type {
	case definitions.AlertChangeBefore:
		b := s.of(&s.sums(name)[1], def.Parameters.PercentileInUse(), def.Parameters.Share)
		compare(b.value, b.calls)
	case definitions.AlertChangeWeeks:
		compare(usual(name))
	case definitions.AlertDestinationSpike:
		at := v.Value
		before, _ := usual(name)
		// Less than one attempt counts as one: a destination that nobody calls
		// has no other multiple.
		v.Measured, v.Usual, v.Value = &at, &before, at/max(before, 1)
		if v.Calls < int64(def.Parameters.AttemptsInUse()) {
			return r.matched(out, m)
		}
	case definitions.AlertNoCalls:
		before, _ := usual(name)
		v.Usual, m.matching = &before, [2]int64{}
		out.crosses[0] = v.Calls == 0 && before >= float64(def.Parameters.UsualInUse())
		return r.matched(out, m)
	}
	for i, l := range r.levels {
		out.crosses[i] = out.known && (r.shown.Under && v.Value < *l.threshold || !r.shown.Under && v.Value > *l.threshold)
	}
	return r.matched(out, m)
}

// matched gives the number of calls of the link: those behind the highest
// threshold that is crossed.
func (r *rule) matched(out reading, m measured) reading {
	at := 0
	for i := range r.levels {
		if out.crosses[i] {
			at = i
		}
	}
	out.value.Matching = m.matching[r.levels[at].which]
	return out
}
