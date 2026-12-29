// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
)

// history is a storage of quarters: what each one has comes from a function.
type history struct {
	reads  int
	during bool // in an evaluation
	t      *testing.T
	fail   error
	of     func(at time.Time, name string) *quality.Values // nil: nothing
	runs   func(at time.Time) bool
	names  []string
	asked  []quality.PastRequest
}

func (h *history) Past(_ context.Context, q quality.PastRequest, each func(time.Time, string, *quality.Values), running func(time.Time)) error {
	if h.reads++; h.during {
		h.t.Error("the storage is read in an evaluation")
	}
	h.asked = append(h.asked, q)
	if h.fail != nil {
		return h.fail
	}
	for at := q.From; at.Before(q.To); at = at.Add(quality.Quarter) {
		if h.runs != nil && !h.runs(at) {
			continue
		}
		running(at)
		for _, n := range h.names {
			if v := h.of(at, n); v != nil {
				each(at, n, v)
			}
		}
	}
	return nil
}

func attemptsOf(n int64) *quality.Values {
	v := &quality.Values{}
	v.Counts[quality.Attempts], v.Counts[quality.Answered], v.Counts[quality.Calls] = n, n/2, n
	return v
}

func (l *lab) begins(n int, trunk, destination string) {
	for range n {
		p := &quality.Presence{Node: "edge-a", TrunkIn: trunk, Destination: destination}
		l.calls.Moved(nil, p)
		l.calls.Moved(p, nil)
	}
}

func (l *lab) reads() bool { return l.e.ReadPast(l.t.Context()) }

// Requirements: 009/FR-001, 009/FR-002
func TestNoCalls(t *testing.T) {
	h := &history{t: t, names: []string{"carrier-a", "carrier-b", "none"}, of: func(_ time.Time, name string) *quality.Values {
		return attemptsOf(map[string]int64{"carrier-a": 30, "carrier-b": 5, "none": 100}[name])
	}}
	l := newLab(t)
	l.past = h
	l.rules(definitions.AlertRule{Type: definitions.AlertNoCalls, Window: 900, For: new(60), RecoverAfter: new(0), Severity: "critical"})
	l.start()
	if s := l.e.Rules()[0]; s.State != StateCollecting {
		t.Errorf("%+v", s)
	}
	h.during = true
	l.during(16*time.Minute, func() { l.begins(1, "carrier-a", "") })
	h.during = false
	if !l.reads() || h.reads != 4 {
		t.Fatalf("%d reads", h.reads)
	}
	h.during = true
	l.during(time.Minute, func() { l.begins(1, "carrier-a", "") })
	l.is("carrier-a", StateWithin)
	l.is("carrier-b", StateWithin) // it has few usually
	l.is("carrier-c", StateWithin) // and this one, none
	if s, _ := l.state("none"); s != StateWithin || strings.Contains(l.told(), "none") {
		t.Error("calls without a trunk have a rule")
	}
	h.during = false
	l.during(14*time.Minute, nil)
	l.reads()
	l.tells("")
	l.during(2*time.Minute+15*time.Second, nil)
	l.tells("noc started carrier-a/critical 1")
	a := l.e.Alerts()[0]
	if a.Threshold != nil || a.Last.Value != 0 || a.Last.Matching != 0 || *a.Last.Usual != 30 || a.Link.To.Sub(a.Link.From) < 2*time.Hour {
		t.Errorf("%+v, %+v", a, a.Last)
	}
	l.during(15*time.Second, func() { l.begins(1, "carrier-a", "") })
	l.tells("noc ended carrier-a/critical 2")
}

// Requirements: 009/FR-002
func TestDestinationSpike(t *testing.T) {
	h := &history{t: t, names: []string{"mobile"}, of: func(time.Time, string) *quality.Values { return attemptsOf(25) }}
	l := newLab(t)
	l.past = h
	l.rules(definitions.AlertRule{Type: definitions.AlertDestinationSpike, Window: 900, For: new(0), Warning: new(3.0), Critical: new(10.0)})
	l.start()
	l.reads()
	n := 1 // 60, and usually there are 25
	l.during(16*time.Minute, func() { l.begins(n, "carrier-a", "mobile"); l.begins(1, "carrier-a", "") })
	l.reads()
	l.is("mobile", StateWithin)
	l.tells("noc started none/critical 1") // 60 to no group, where there were none
	n = 3
	l.during(5*time.Minute, func() { l.begins(n, "carrier-a", "mobile") })
	if got := l.told(); !strings.Contains(got, "noc started mobile/warning 1") {
		t.Errorf("%q", got)
	}
	for _, a := range l.e.Alerts() {
		if a.Object.Name == "mobile" && (*a.Last.Usual != 25 || *a.Last.Measured != a.Last.Value*25 || a.Last.Matching != a.Last.Calls) {
			t.Errorf("%+v", a.Last)
		}
	}
}

// Requirements: 009/FR-002
func TestChangeWeeks(t *testing.T) {
	h := &history{t: t, names: []string{"carrier-a"}, of: func(time.Time, string) *quality.Values { return attemptsOf(100) }} // ASR of 50 %
	l := newLab(t)
	l.past = h
	r := definitions.AlertRule{Type: definitions.AlertChangeWeeks, Parameters: definitions.AlertParameters{Metric: "asr", Direction: "below"}, Window: 900, For: new(60), Warning: new(-30.0), MinimumCalls: 10}
	l.rules(r)
	l.start()
	l.reads()
	l.during(16*time.Minute, func() { l.ends(5, "carrier-a"); l.ends(5, "carrier-a", code(486)) })
	l.reads()
	l.during(15*time.Second, nil)
	if s, v := l.state("carrier-a"); s != StateWithin || v.Value > 1 || v.Value < -1 || *v.Usual != 50 {
		t.Fatalf("%s %+v", s, v)
	}
	l.during(12*time.Minute, func() { l.ends(1, "carrier-a"); l.ends(9, "carrier-a", code(486)) })
	l.tells("noc started carrier-a/warning 1")

	// With too few weeks, and without the storage, it is not evaluated.
	last := noon.AddDate(0, 0, -7).Add(-6 * time.Hour)
	h.runs = func(at time.Time) bool { return at.After(last) }
	l.during(15*time.Minute, nil)
	l.reads()
	l.during(15*time.Second, nil)
	if s := l.e.Rules()[0]; s.State != StateNotEvaluated || s.Reason != ReasonWeeks || s.Weeks != 1 || !l.e.Alerts()[0].NotEvaluated {
		t.Errorf("%+v", s)
	}
}

// When the storage does not answer, what was read is enough for the next two
// quarters.
//
// Requirements: 009/FR-001, 009/FR-027
func TestStorageDoesNotAnswer(t *testing.T) {
	h := &history{t: t, names: []string{"carrier-a"}, of: func(time.Time, string) *quality.Values { return attemptsOf(100) }}
	l := newLab(t)
	l.past = h
	l.rules(definitions.AlertRule{Type: definitions.AlertNoCalls, Window: 900})
	l.start()
	h.fail = errors.New("no answer")
	l.during(16*time.Minute, nil)
	if l.reads() {
		t.Error("it was read")
	}
	l.during(15*time.Second, nil)
	if s := l.e.Rules()[0]; s.Reason != ReasonStorage {
		t.Errorf("%+v", s)
	}
	h.fail = nil
	l.reads() // for the quarter from 12:15
	h.fail = errors.New("no answer")
	on := func() { l.begins(1, "carrier-a", "") }
	l.during(43*time.Minute, on)
	l.reads()
	l.is("carrier-a", StateWithin)
	l.during(2*time.Minute, on) // 13:01
	if s := l.e.Rules()[0]; s.State != StateNotEvaluated || s.Reason != ReasonStorage {
		t.Errorf("%+v", s)
	}
}

// The values are those of the same time of the week by the clock of the zone,
// by the part of each quarter that the window has.
//
// Requirements: 009/FR-002
func TestSameTimeOfWeek(t *testing.T) {
	madrid, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	// Two days after the clock went forward on 28 March 2027. The week before,
	// 12:00 there was an hour later in UTC.
	now := time.Date(2027, 3, 30, 12, 7, 30, 0, madrid)
	value := map[string]int64{"11:45": 100, "12:00": 200}
	h := &history{t: t, names: []string{"carrier-a"}, of: func(at time.Time, _ string) *quality.Values {
		return attemptsOf(value[at.In(madrid).Format("15:04")])
	}}
	def := &definitions.AlertRule{Type: definitions.AlertChangeWeeks, Parameters: definitions.AlertParameters{Metric: "attempts", Direction: "above", Weeks: 3}, Window: 900, Warning: new(50.0)}
	p, err := newPast(def, madrid).read(t.Context(), h, now, ahead)
	if err != nil {
		t.Fatal(err)
	}
	usual, names, weeks, state, _ := p.usual(now, 1<<20)
	if state != "" || weeks != 3 || !names["carrier-a"] {
		t.Fatalf("%s, %d weeks, %v", state, weeks, names)
	}
	if v, of := usual("carrier-a"); v != 150 || of != 450 { // half of each quarter
		t.Errorf("%v of %d", v, of)
	}
	if v, _ := usual("other"); v != 0 {
		t.Error(v)
	}
}

// The mean of stored quarters is that of the formulas of the quality view.
//
// Requirements: 009/FR-001, 009/FR-002
func TestPastValues(t *testing.T) {
	l := newLab(t)
	sum := &quality.Values{}
	for _, r := range []*writeq.CallRecord{l.record("a"), l.record("a", oneWay), l.record("a", code(503)), l.record("a", func(r *writeq.CallRecord) {
		r.MOSx100, r.SetupMS, r.RTPFwd.JitterUS, r.RTPFwd.Lost = new(200), new(int64(9000)), new(int64(70_000)), 30
	})} {
		sum.Add(quality.Of(r))
	}
	h := &history{t: t, names: []string{"a"}, of: func(time.Time, string) *quality.Values { return sum }}
	for _, m := range definitions.AlertValues {
		def := &definitions.AlertRule{Type: definitions.AlertChangeWeeks, Parameters: definitions.AlertParameters{Metric: m.Name, Direction: "above"}, Window: 900, Warning: new(50.0)}
		p, err := newPast(def, time.UTC).read(t.Context(), h, noon, ahead)
		if err != nil {
			t.Fatal(err)
		}
		usual, _, _, _, _ := p.usual(noon, 1<<20)
		name := m.Name
		if m.Percentile {
			name += "_p95"
		}
		want, of := sum.Metric(name)
		if got, n := usual("a"); got != want || of > 0 && n != 4*of {
			t.Errorf("%s: %v of %d, want %v of 4 × %d", m.Name, got, n, want, of)
		}
		// And so is that of the rings, for the same calls.
		s := newSeries(def, 15*time.Second)
		l := newLab(t)
		b := &budget{1 << 20}
		for _, r := range []*writeq.CallRecord{l.record("a"), l.record("a", oneWay), l.record("a", code(503)), l.record("a", func(r *writeq.CallRecord) {
			r.MOSx100, r.SetupMS, r.RTPFwd.JitterUS, r.RTPFwd.Lost = new(200), new(int64(9000)), new(int64(70_000)), 30
		})} {
			at := placeOf(r)
			s.ended(r, &at, quality.Of(r), func() *query.Values { return l.o.Values(r) }, time.Minute, noon, b)
		}
		if got := s.of(&s.sums("a")[0], 95, false); got.value != want || got.calls != of {
			t.Errorf("%s: %+v, want %v of %d", m.Name, got, want, of)
		}
	}
}
