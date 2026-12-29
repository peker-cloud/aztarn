// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/quality"
)

func (l *lab) preview(src Past, r definitions.AlertRule, from, to time.Time, minutes bool) (*Preview, error) {
	l.t.Helper()
	l.rules(r)
	return NewPreview(l.t.Context(), PreviewOptions{Rule: r, Set: l.set, Past: src, From: from, To: to, Minutes: minutes, Settings: Settings{MaxBytes: 64 << 20, MaxPerRule: 100}})
}

// table answers with quarters or minutes, as they are asked for.
type table struct {
	of    func(at time.Time, name string) *quality.Values
	names []string
	asked []quality.PastRequest
	fail  error
}

func (x *table) Past(_ context.Context, q quality.PastRequest, each func(time.Time, string, *quality.Values), running func(time.Time)) error {
	x.asked = append(x.asked, q)
	step := quality.Quarter
	if q.Minutes {
		step = time.Minute
	}
	for at := q.From; at.Before(q.To) && x.fail == nil; at = at.Add(step) {
		running(at)
		for _, n := range x.names {
			if v := x.of(at, n); v != nil {
				each(at, n, v)
			}
		}
	}
	return x.fail
}

func mediaOf(known, oneWay int64) *quality.Values {
	v := &quality.Values{}
	v.Counts[quality.Calls], v.Counts[quality.MediaKnown], v.Counts[quality.MediaOneWay] = known, known, oneWay
	return v
}

// A week with two hours of one-way media on one trunk, one of them outside
// the schedule of the rule.
//
// Requirements: 009/FR-014, 009/FR-030
func TestPreview(t *testing.T) {
	l := newLab(t)
	monday := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	src := &table{names: []string{"carrier-a", "carrier-b"}, of: func(at time.Time, name string) *quality.Values {
		if name == "carrier-a" && at.Day() == 4 && (at.Hour() == 3 || at.Hour() == 10) {
			return mediaOf(100, 20)
		}
		return mediaOf(100, 1)
	}}
	r := definitions.AlertRule{Name: "one way", Type: definitions.AlertMetric, Parameters: definitions.AlertParameters{Metric: "one_way"}, Warning: new(3.0), Critical: new(10.0)}
	p, err := l.preview(src, r, monday, monday.AddDate(0, 0, 7), false)
	if err != nil || len(p.Alerts) != 2 || p.Step != quality.Quarter {
		t.Fatalf("%v: %+v", err, p)
	}
	a := p.Alerts[0]
	if a.Object.Name != "carrier-a" || a.Severity != "critical" || a.Highest.Value != 20 || !a.StartedAt.Equal(monday.Add(2*24*time.Hour+3*time.Hour+15*time.Minute)) || a.EndedAt == nil || !a.EndedAt.Equal(a.StartedAt.Add(time.Hour)) {
		t.Errorf("%+v, highest %+v", a, a.Highest)
	}
	if first := src.asked[0]; first.By != definitions.ByTrunk || first.Minutes {
		t.Errorf("asked: %+v", first)
	}
	r.Schedule = []definitions.AlertSchedule{{Days: []string{"wed"}, From: "08:00", To: "18:00", Zone: "UTC"}}
	if p, err = l.preview(src, r, monday, monday.AddDate(0, 0, 7), false); err != nil || len(p.Alerts) != 1 || p.Alerts[0].StartedAt.Hour() != 10 {
		t.Errorf("with a schedule: %v %+v", err, p)
	}

	// By minute, with an alert that has not ended.
	r.Schedule = nil
	at := monday.Add(2*24*time.Hour + 9*time.Hour)
	if p, err = l.preview(src, r, at, at.Add(90*time.Minute), true); err != nil || len(p.Alerts) != 1 || p.Alerts[0].EndedAt != nil || p.Alerts[0].StartedAt.Sub(at) > 65*time.Minute || p.Step != time.Minute {
		t.Errorf("by minute: %v %+v", err, p)
	}

	src.fail = errors.New("no")
	if _, err = l.preview(src, r, monday, monday.AddDate(0, 0, 1), false); !errors.Is(err, src.fail) {
		t.Errorf("a storage that does not answer: %v", err)
	}
}

// Each kind of value that the statistics have, in one hour that crosses the
// threshold.
//
// Requirements: 009/FR-014
func TestPreviewOfEachValue(t *testing.T) {
	l := newLab(t)
	noon := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	now := func(at time.Time) bool { return !at.Before(noon) && at.Before(noon.Add(time.Hour)) }
	of := func(usual, then func(v *quality.Values)) Past {
		return &table{names: []string{"carrier-a"}, of: func(at time.Time, _ string) *quality.Values {
			v := &quality.Values{}
			v.Counts[quality.Calls], v.Counts[quality.Attempts] = 100, 100
			if now(at) {
				then(v)
			} else if usual != nil {
				usual(v)
			}
			return v
		}}
	}
	count := func(which int, n int64) func(v *quality.Values) {
		return func(v *quality.Values) { v.Counts[which] = n }
	}
	for _, c := range []struct {
		name   string
		src    Past
		r      definitions.AlertRule
		value  float64
		alerts int
	}{
		{"attempts", of(nil, count(quality.Attempts, 900)), definitions.AlertRule{Type: definitions.AlertAttempts, Parameters: definitions.AlertParameters{Direction: "above"}, Warning: new(500.0)}, 900, 1},
		{"codes", of(nil, func(v *quality.Values) { v.Codes = []quality.Code{{Status: 404, N: 50}, {Status: 503, N: 40}} }), definitions.AlertRule{Type: definitions.AlertCodes, Parameters: definitions.AlertParameters{Codes: []string{"5xx"}, Share: true}, Warning: new(30.0)}, 40, 1},
		{"jitter", of(nil, func(v *quality.Values) {
			v.Jitter = quality.Distribution{{At: quality.JitterScale.Position(5), N: 10}, {At: quality.JitterScale.Position(200), N: 90}}
		}), definitions.AlertRule{Type: definitions.AlertMetric, Parameters: definitions.AlertParameters{Metric: "jitter"}, Warning: new(50.0)}, 200, 1},
		{"previous weeks", of(nil, count(quality.Attempts, 20)), definitions.AlertRule{Type: definitions.AlertChangeWeeks, Window: 900, Parameters: definitions.AlertParameters{Metric: "attempts", Direction: "below"}, Warning: new(-50.0)}, -80, 1},
		{"no calls", of(nil, count(quality.Attempts, 0)), definitions.AlertRule{Type: definitions.AlertNoCalls, Window: 900}, 0, 1},
		{"nothing", of(nil, func(*quality.Values) {}), definitions.AlertRule{Type: definitions.AlertAttempts, Parameters: definitions.AlertParameters{Direction: "above"}, Warning: new(500.0)}, 0, 0},
	} {
		c.r.Name = c.name
		if !CanPreview(&c.r) {
			t.Errorf("%s: it cannot be tried", c.name)
		}
		p, err := l.preview(c.src, c.r, noon.Add(-6*time.Hour), noon.Add(6*time.Hour), false)
		if err != nil || len(p.Alerts) != c.alerts {
			t.Errorf("%s: %v %+v", c.name, err, p)
			continue
		}
		if c.alerts == 0 {
			continue
		}
		a := p.Alerts[0]
		if a.EndedAt == nil || a.StartedAt.Before(noon) || a.EndedAt.After(noon.Add(2*time.Hour)) || a.Highest.Value < 0.85*c.value-1e-9 && c.value > 0 || c.value < 0 && a.Highest.Value != c.value {
			t.Errorf("%s: %+v, highest %+v", c.name, a, a.Highest)
		}
	}
	for _, r := range []definitions.AlertRule{{Type: definitions.AlertConcurrency}, {Type: definitions.AlertNodeSilent}, {Type: definitions.AlertCodes, Limits: definitions.AlertLimits{Query: "code:503"}}} {
		if CanPreview(&r) {
			t.Errorf("%s %+v can be tried", r.Type, r.Limits)
		}
	}
}
