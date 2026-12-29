// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
)

func answers(b bool) []PartFact {
	return []PartFact{{Name: "one", Answers: &b}, {Name: "two", Answers: new(true)}}
}

// systemRule is the template of a condition, without waiting.
func systemRule(name string) definitions.AlertRule {
	r := definitions.AlertTemplateOf(name).Rule
	r.For, r.RecoverAfter = new(0), new(0)
	return r
}

// Every row of the state of Aztarn: it does not hold, it holds, and it ends.
//
// Requirements: 009/FR-002
func TestConditions(t *testing.T) {
	now := func(l *lab) time.Time { return l.clk.Now() }
	yes, no := new(true), new(false)
	for name, x := range map[string]struct {
		object string
		off    func(*Facts) // what makes it not apply
		well   func(*lab, *Facts)
		holds  func(*lab, *Facts)
		value  float64 // -1: none
	}{
		definitions.AlertNodeSilent: {"edge-a", func(f *Facts) { f.Nodes = nil }, func(l *lab, f *Facts) {
			f.Nodes = []NodeFact{{ID: "edge-a", LastData: now(l)}, {ID: "edge-b", LastData: now(l)}}
		}, func(l *lab, f *Facts) {
			f.Nodes = []NodeFact{{ID: "edge-a", LastData: now(l).Add(-301 * time.Second)}, {ID: "edge-b", LastData: now(l)}, {ID: "old", Revoked: true, LastData: now(l).Add(-time.Hour)}}
		}, 301},
		definitions.AlertClockOffset: {"edge-a", func(f *Facts) { f.Nodes = nil }, func(_ *lab, f *Facts) { f.Nodes = []NodeFact{{ID: "edge-a", Offset: new(-99.0)}, {ID: "edge-b"}} }, func(_ *lab, f *Facts) {
			f.Nodes = []NodeFact{{ID: "edge-a", Offset: new(-150.0)}, {ID: "edge-b"}}
		}, 150},
		definitions.AlertAgentDrops: {"edge-a", func(f *Facts) { f.Nodes = nil }, func(_ *lab, f *Facts) { f.Nodes = []NodeFact{{ID: "edge-a", Drops: new(uint64(5))}, {ID: "hep"}} }, func(_ *lab, f *Facts) {
			f.Nodes = []NodeFact{{ID: "edge-a", Drops: new(uint64(12))}, {ID: "hep"}}
		}, 7},
		definitions.AlertCollectorDrops:     {"", nil, func(_ *lab, f *Facts) { f.Drops = 100 }, func(_ *lab, f *Facts) { f.Drops = 103 }, 3},
		definitions.AlertWriteQueue:         {"", func(f *Facts) { f.Queue = nil }, func(_ *lab, f *Facts) { f.Queue = new(80.0) }, func(_ *lab, f *Facts) { f.Queue = new(81.0) }, 81},
		definitions.AlertStorageUnavailable: {"", func(f *Facts) { f.Unavailable = nil }, func(_ *lab, f *Facts) { f.Unavailable = no }, func(_ *lab, f *Facts) { f.Unavailable = yes }, -1},
		definitions.AlertStoragePaused:      {"", func(f *Facts) { f.Paused = nil }, func(_ *lab, f *Facts) { f.Paused = no }, func(_ *lab, f *Facts) { f.Paused = yes }, -1},
		definitions.AlertDiskSpace:          {"", func(f *Facts) { f.Free = nil }, func(_ *lab, f *Facts) { f.Free = new(15.0) }, func(_ *lab, f *Facts) { f.Free = new(14.0) }, 14},
		definitions.AlertMaintenance:        {"", func(f *Facts) { f.Maintenance = nil }, func(_ *lab, f *Facts) { f.Maintenance = no }, func(_ *lab, f *Facts) { f.Maintenance = yes }, -1},
		definitions.AlertArchive:            {"", func(f *Facts) { f.Archive = nil }, func(_ *lab, f *Facts) { f.Archive = new(0) }, func(_ *lab, f *Facts) { f.Archive = new(2) }, 2},
		definitions.AlertCertificate: {"", func(f *Facts) { f.Certificate = nil }, func(l *lab, f *Facts) { f.Certificate = &CertificateFact{now(l).Add(15 * 24 * time.Hour), true} }, func(l *lab, f *Facts) {
			f.Certificate = &CertificateFact{now(l).Add(15 * 24 * time.Hour), false}
		}, 0},
		definitions.AlertPlatform:          {"one", func(f *Facts) { f.Platforms = nil }, func(_ *lab, f *Facts) { f.Platforms = answers(true) }, func(_ *lab, f *Facts) { f.Platforms = answers(false) }, -1},
		definitions.AlertProvider:          {"one", func(f *Facts) { f.Providers = nil }, func(_ *lab, f *Facts) { f.Providers = answers(true) }, func(_ *lab, f *Facts) { f.Providers = answers(false) }, -1},
		definitions.AlertDestinationSilent: {"one", func(f *Facts) { f.Destinations = nil }, func(_ *lab, f *Facts) { f.Destinations = answers(true) }, func(_ *lab, f *Facts) { f.Destinations = answers(false) }, -1},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, systemRule(name))
			l.facts = &Facts{}
			var set func(*lab, *Facts)
			pass := func(d time.Duration) {
				t.Helper()
				l.during(d, func() {
					f := &Facts{}
					if set != nil {
						set(l, f)
					}
					l.facts = f
				})
			}
			if x.off != nil {
				pass(time.Minute)
				if s := l.e.Rules()[0].State; s != StateNotApplicable {
					t.Fatalf("without that feature it is %s", s)
				}
			}
			set = x.well
			pass(10 * time.Minute)
			if l.tells(""); len(l.e.Alerts()) != 0 {
				t.Fatal("it does not hold")
			}
			set = x.holds
			pass(30 * time.Second)
			list := l.e.Alerts()
			if len(list) != 1 || list[0].Object.Name != x.object || list[0].Basis != definitions.BasisState {
				t.Fatalf("%+v", list)
			}
			switch v := list[0].Last; {
			case x.value < 0 && v != nil, x.value >= 0 && (v == nil || v.Value < x.value || v.Value > x.value+16):
				t.Errorf("value %+v, want %v", v, x.value)
			}
			if k := list[0].Link.Kind; (k == LinkNode) != (x.object == "edge-a") {
				t.Errorf("link %s", k)
			}
			if x.off != nil && !strings.HasPrefix(l.told(), "noc started "+x.object+"/") {
				t.Error("it was not told")
			}
			l.told()
			// A counter that does not grow any more ends with its window, and
			// everything else when it does not hold.
			set = x.well
			if name == definitions.AlertAgentDrops || name == definitions.AlertCollectorDrops {
				set = x.holds
			}
			pass(6 * time.Minute)
			if got := l.told(); len(l.e.Alerts()) != 0 || !strings.HasPrefix(got, "noc ended "+x.object+"/") {
				t.Errorf("it goes on: %q", got)
			}
		})
	}
}

// After a start the last maintenance is not known until the first look: its
// alerts go on, and nobody is told anything.
//
// Requirements: 009/FR-002, 009/FR-015
func TestNotLookedYet(t *testing.T) {
	l := newLab(t, systemRule(definitions.AlertArchive), systemRule(definitions.AlertMaintenance))
	l.facts = &Facts{Archive: new(2), Maintenance: new(true)}
	l.during(time.Minute, nil)
	l.told()
	l.look()
	l.facts = &Facts{NotLooked: true}
	l.start()
	l.during(time.Minute, nil)
	l.tells("")
	if n := len(l.e.Alerts()); n != 2 {
		t.Errorf("%d alerts", n)
	}
	l.facts = &Facts{Maintenance: new(false)} // the archive was turned off
	l.during(time.Minute, nil)
	if n := len(l.e.Alerts()); n != 0 {
		t.Errorf("%d alerts", n)
	}
}

// A record that was altered has no end by itself: it is told for one hour.
//
// Requirements: 009/FR-002
func TestAlteredRecord(t *testing.T) {
	l := newLab(t, systemRule(definitions.AlertRecordAltered))
	l.facts = &Facts{}
	l.during(time.Minute, nil)
	l.facts = &Facts{Altered: []AlteredFact{{"audit-0001.jsonl", l.clk.Now()}}}
	l.during(30*time.Second, nil)
	l.tells("noc started audit-0001.jsonl/warning 1")
	l.start() // it is not in memory after a restart
	l.facts = &Facts{}
	l.during(58*time.Minute, nil)
	l.tells("")
	l.during(3*time.Minute, nil)
	l.tells("noc ended audit-0001.jsonl/warning 2")
	if a := l.kept[0]; a.EndReason != EndExpired {
		t.Errorf("%s", a.EndReason)
	}
	// The same finding does not start again.
	l.facts = &Facts{Altered: []AlteredFact{{"audit-0001.jsonl", l.clk.Now().Add(-61 * time.Minute)}}}
	l.during(5*time.Minute, nil)
	l.tells("")
}

// After a start the nodes get a time to come back.
//
// Requirements: 009/FR-002, 009/FR-015
func TestNodesAfterAStart(t *testing.T) {
	r := systemRule(definitions.AlertNodeSilent)
	r.Parameters.LeaveOut = []string{"rare"}
	l := newLab(t, r)
	quiet := l.clk.Now().Add(-time.Hour) // from the state of the last run
	l.facts = &Facts{Nodes: []NodeFact{{ID: "edge-a", LastData: quiet}, {ID: "edge-b"}, {ID: "rare"}, {ID: "gone", Revoked: true}}}
	l.start()
	l.during(4*time.Minute, nil)
	l.facts.Nodes[1].LastData = l.clk.Now()
	l.during(165*time.Second, nil)
	l.tells("")
	l.during(45*time.Second, nil)
	l.tells("noc started edge-a/critical 1")
	l.during(3*time.Minute, nil)
	l.tells("noc started edge-b/critical 1")
	l.facts.Nodes[0].LastData = l.clk.Now()
	l.during(15*time.Second, nil)
	l.tells("noc ended edge-a/critical 2")
	l.look() // what was delivered is in the state

	// A HEP source is only known when it sends: its alert goes on after a
	// restart, and is not told again.
	l.facts = &Facts{Nodes: []NodeFact{{ID: "edge-a", LastData: l.clk.Now()}}}
	l.start()
	for range 12 {
		l.facts.Nodes[0].LastData = l.clk.Now()
		l.during(time.Minute, nil)
	}
	l.tells("")
	if list := l.e.Alerts(); len(list) != 1 || list[0].Object.Name != "edge-b" {
		t.Errorf("%+v", list)
	}
}
