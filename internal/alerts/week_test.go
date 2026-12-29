// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// usual is the traffic of a quarter in a normal week.
func usual(at time.Time, trunks int64) *quality.Values {
	hour := float64(at.Hour()) + float64(at.Minute())/60
	n := trunks * int64(42-18*math.Cos(2*math.Pi*(hour-3)/24)) // from 24 at night to 60
	v := attemptsOf(n)
	v.Counts[quality.Answered] = n * 3 / 4
	return v
}

// normalWeeks are the previous ones.
type normalWeeks struct{ t *testing.T }

func (w normalWeeks) Past(ctx context.Context, q quality.PastRequest, each func(time.Time, string, *quality.Values), running func(time.Time)) error {
	h := &history{t: w.t, names: []string{"carrier-a", "carrier-b"}, of: func(at time.Time, _ string) *quality.Values { return usual(at, 1) }}
	if q.By == definitions.ByDestination {
		h.names, h.of = []string{"mobile"}, func(at time.Time, _ string) *quality.Values { return usual(at, 2) } // of both trunks
	}
	return h.Past(ctx, q, each, running)
}

// SC-008: in seven days of normal traffic no template says anything, and each
// one says its condition when it happens.
//
// Requirements: 009/FR-001a, 009/FR-002
func TestWeekOfTemplates(t *testing.T) {
	var rules []definitions.AlertRule
	for _, x := range definitions.AlertTemplates() {
		r := x.Rule
		r.Name = x.Name
		rules = append(rules, r)
	}
	l := newLab(t)
	l.o.Settings.Interval = time.Minute
	l.o.Write = func(string, string, []byte) error { return nil } // most of the time goes to the disk
	l.past = normalWeeks{t}
	l.rules(rules...)
	drops := uint64(3)
	facts := func() {
		at := l.clk.Now()
		l.facts = &Facts{
			Nodes: []NodeFact{{ID: "edge-a", LastData: at, Offset: new(12.0), Drops: &drops}, {ID: "hep", LastData: at.Add(-20 * time.Second)}}, Drops: 9, Queue: new(4.0), Unavailable: new(false), Paused: new(false), Free: new(55.0), Maintenance: new(false),
			Archive: new(0), Certificate: &CertificateFact{noon.Add(80 * 24 * time.Hour), true}, Platforms: answers(true), Providers: answers(true), Destinations: answers(true),
		}
	}
	facts()
	l.start()
	n, of := 0, map[string]int{} // calls, and those of each trunk
	// Each quarter has the attempts of the function, with the shares of a
	// network that works: 1 of 100 calls one-way, and some codes.
	hour := func(h int, change func(quarter int)) {
		for q := range 4 * h {
			want := int(usual(l.clk.Now(), 1).Counts[quality.Attempts])
			if q%2 == 0 {
				l.reads()
			}
			for step := range 15 {
				facts()
				if change != nil {
					change(q)
				}
				for _, trunk := range []string{"carrier-a", "carrier-b"} {
					for i := want * step / 15; i < want*(step+1)/15; i++ {
						n++
						of[trunk]++
						l.begins(1, trunk, "mobile")
						switch {
						case of[trunk]%100 == 0:
							l.ends(1, trunk, oneWay)
						case of[trunk]%50 == 1:
							l.ends(1, trunk, code(503))
						case of[trunk]%4 == 1:
							l.ends(1, trunk, code(486))
						default:
							l.ends(1, trunk)
						}
					}
				}
				l.clk.Advance(time.Minute)
				l.look()
			}
		}
	}
	hour(7*24, nil)
	for _, s := range l.e.Rules() {
		if s.State != StateWithin && s.State != StateFewCalls { // it is night
			t.Errorf("%s is %s: %s", s.Rule, s.State, s.Reason)
		}
	}
	if got := l.told(); got != "" || l.kept != nil {
		for _, a := range append(l.kept, l.e.Alerts()...) {
			t.Logf("%s %s %+v, usually %v, at %s", a.RuleName, a.Object.Name, a.First, *a.First.Usual, a.StartedAt)
		}
		t.Fatalf("%d calls of normal traffic told %s", n, got)
	}
	t.Logf("%d calls", n)

	// Now everything happens at once.
	hour(1, func(int) {
		at := l.clk.Now()
		drops += 5
		l.facts = &Facts{
			Nodes: []NodeFact{{ID: "edge-a", LastData: at.Add(-6 * time.Minute), Offset: new(-400.0), Drops: &drops}}, Drops: drops, Queue: new(95.0), Unavailable: new(true), Paused: new(true), Free: new(3.0), Maintenance: new(true),
			Archive: new(3), Certificate: &CertificateFact{at.Add(24 * time.Hour), true}, Platforms: answers(false), Providers: answers(false), Destinations: answers(false), Altered: []AlteredFact{{"audit-0001.jsonl", at}},
		}
		l.begins(20, "carrier-a", "mobile")
		l.ends(10, "carrier-a", oneWay)
		l.ends(10, "carrier-a", func(r *writeq.CallRecord) { r.MediaClass = new(writeq.MediaNone) })
		l.ends(60, "carrier-a", code(503))
		l.ends(10, "carrier-a", func(r *writeq.CallRecord) { r.RTPFwd = &writeq.RTPTotals{Packets: 90, Lost: 10} })
		l.calls.Moved(nil, &quality.Presence{Node: "edge-a", TrunkIn: "carrier-a", Finding: true})
	})
	// Nobody calls through the other trunk.
	for i := range 30 {
		if i%15 == 0 {
			l.reads()
		}
		l.clk.Advance(time.Minute)
		l.look()
	}
	said := map[string]bool{}
	for _, a := range append(l.e.Alerts(), l.kept...) {
		said[a.RuleName] = true
	}
	for _, r := range rules {
		if !said[r.Name] {
			t.Errorf("%s said nothing", r.Name)
		}
	}
}
