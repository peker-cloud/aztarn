// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// After a restart an alert goes on: it does not start again, and does not end
// before a value was seen.
//
// Requirements: 009/FR-012, 009/FR-015
func TestRestart(t *testing.T) {
	l := newLab(t, oneWayRule())
	on := func() { l.ends(5, "carrier-a", oneWay) }
	l.during(3*time.Minute, on)
	l.tells("noc started carrier-a/critical 1")
	id := l.e.Alerts()[0].ID
	l.during(15*time.Second, on) // the result is on the disk

	l.clk.Advance(20 * time.Minute)
	l.start()
	l.is("carrier-a", StateFiring)
	if a := l.e.Alerts()[0]; a.ID != id || !a.NotEvaluated || a.Last == nil {
		t.Errorf("%+v", a)
	}
	if s := l.e.Rules()[0]; s.State != StateCollecting {
		t.Errorf("%+v", s)
	}
	l.during(5*time.Minute, on)
	l.tells("")
	if a := l.e.Alerts()[0]; a.ID != id || a.NotEvaluated {
		t.Errorf("%+v", a)
	}

	// It recovers only with calls.
	l.start()
	l.during(29*time.Minute, nil)
	l.tells("")
	l.during(4*time.Minute, func() { l.ends(5, "carrier-a") })
	l.tells("noc ended carrier-a/critical 2")
}

// A change that was on the disk without a result goes again as the same
// change; one that was delivered does not.
//
// Requirements: 009/FR-008, 009/FR-015
func TestRestartBetween(t *testing.T) {
	l := newLab(t, oneWayRule())
	l.auto = false
	on := func() { l.ends(5, "carrier-a", oneWay) }
	l.during(3*time.Minute, on)
	l.tells("noc started carrier-a/critical 1")
	first := *l.last["noc"+l.e.Alerts()[0].ID]
	l.start()
	l.tells("noc started carrier-a/critical 1")
	if again := *l.last["noc"+l.e.Alerts()[0].ID]; again.Alert.ID != first.Alert.ID || again.Change != first.Change || !again.Alert.StartedAt.Equal(first.Alert.StartedAt) {
		t.Errorf("%+v, and before %+v", again, first)
	}

	// The rule changed while the collector was stopped.
	l.auto = true
	l.start()
	l.told()
	l.during(15*time.Second, nil)
	r := oneWayRule()
	r.Critical = nil
	l.rules(r)
	l.start()
	l.tells("noc ended carrier-a/critical 2")
	l.during(15*time.Second, nil)
	l.start()
	l.tells("")
	if len(l.kept) != 1 {
		t.Errorf("%d in the history", len(l.kept))
	}
}

// The state is on the disk before anybody is told.
//
// Requirements: 009/FR-015
func TestStateBeforeNotice(t *testing.T) {
	l := newLab(t, oneWayRule())
	seen := false
	l.o.Notify = before{l, func() {
		b, err := os.ReadFile(filepath.Join(l.o.Dir, FileState))
		if seen = true; err != nil || !strings.Contains(string(b), `"state":"firing"`) {
			t.Errorf("the disk has %s %v", b, err)
		}
	}}
	l.start()
	l.during(3*time.Minute, func() { l.ends(5, "carrier-a", oneWay) })
	if !seen {
		t.Error("nobody was told")
	}
}

type before struct {
	*lab
	fn func()
}

func (b before) Notify(to, alert string, n *Notice) {
	b.fn()
	b.lab.Notify(to, alert, n)
}

// What a destination hears depends on what it knows, and not on what happened
// meanwhile.
//
// Requirements: 009/FR-004, 009/FR-008
func TestNoticeOfPresentState(t *testing.T) {
	l := newLab(t, oneWayRule())
	l.auto = false
	n := 5
	calls := func() {
		l.ends(100-n, "carrier-a")
		l.ends(n, "carrier-a", oneWay)
	}
	l.during(3*time.Minute, calls)
	l.tells("noc started carrier-a/warning 1")
	id := l.e.Alerts()[0].ID
	result := func(what, severity string, change int) {
		l.e.Result([]Delivery{{Alert: id, Severity: severity, Destination: "noc", Change: change, Event: EventStarted, At: l.clk.Now(), Result: what, Attempts: 3}})
	}
	// It did not answer, and meanwhile the severity changed.
	result(Failed, "warning", 1)
	n = 20
	l.during(3*time.Minute, calls)
	l.tells("noc started carrier-a/critical 2")
	if p := l.e.Present("noc"); len(p) != 1 || p[0].Event != EventStarted || p[0].Alert.Severity != "critical" || p[0].Change != 2 {
		t.Errorf("%+v", p)
	}
	result(Delivered, "critical", 2)
	if p, k := l.e.Present("noc"), l.e.Known("noc"); len(p) != 0 || len(k) != 1 || len(l.e.Known("chat")) != 0 {
		t.Errorf("%+v, knows %+v", p, k)
	}
	// It ended while the notice of the start was on its way.
	l.auto = true
	n = 0
	l.during(4*time.Minute, calls)
	l.tells("noc severity_changed carrier-a/warning 3, noc ended carrier-a/warning 4")

	// One that never heard of it hears nothing of its end.
	l.auto = false
	n = 5
	l.during(4*time.Minute, calls)
	l.tells("noc started carrier-a/warning 1")
	n = 0
	l.during(4*time.Minute, calls)
	l.tells("")
	if len(l.last) != 1 { // the one of before, which was delivered
		t.Errorf("%+v waits", l.last)
	}
	if len(l.kept) != 2 {
		t.Errorf("%d in the history", len(l.kept))
	}

	// One to which the start is on its way hears the end too.
	n, l.trying = 5, true
	l.during(4*time.Minute, calls)
	n = 0
	l.during(4*time.Minute, calls)
	l.tells("noc started carrier-a/warning 1, noc ended carrier-a/warning 2")
}

// Requirements: 009/FR-004
func TestSilenced(t *testing.T) {
	l := newLab(t, oneWayRule())
	n := 5
	on := func() { l.ends(n, "carrier-a", oneWay); l.ends(5-n, "carrier-a") }
	silence := Silence{ID: "s1", Trunks: []string{"carrier-a"}, StartsAt: noon.Add(time.Minute), EndsAt: noon.Add(10 * time.Minute), Reason: "works"}
	l.e.silences = []Silence{silence}
	l.during(5*time.Minute, on)
	l.tells("")
	l.is("carrier-a", StateSilenced)
	if a := l.e.Alerts()[0]; a.Silence != "s1" || len(a.Silences) != 1 {
		t.Errorf("%+v", a)
	}
	started := l.e.Alerts()[0].StartedAt
	l.during(5*time.Minute, on)
	l.tells("noc started carrier-a/critical 1")
	if a := l.e.Alerts()[0]; !a.StartedAt.Equal(started) || a.Silence != "" {
		t.Errorf("%+v", a)
	}
	// It is silenced again, and ends: who knows hears it.
	silence.ID, silence.StartsAt, silence.EndsAt = "s2", noon, noon.Add(time.Hour)
	l.e.silences = append(l.e.silences, silence)
	l.during(time.Minute, on)
	l.is("carrier-a", StateSilenced)
	n = 0
	l.during(3*time.Minute, on)
	l.tells("noc ended carrier-a/critical 2")
	// Another one starts and ends under the silence: nobody hears of it.
	n = 5
	l.during(4*time.Minute, on)
	n = 0
	l.during(4*time.Minute, on)
	l.tells("")
	if len(l.kept) != 2 {
		t.Errorf("%d in the history", len(l.kept))
	}
}
