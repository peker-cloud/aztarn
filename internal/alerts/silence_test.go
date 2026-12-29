// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package alerts

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
)

func recorded(*Silence) error { return nil }

func (l *lab) silence(s Silence) Silence {
	l.t.Helper()
	if s.Reason == "" {
		s.Reason = "works"
	}
	out, err := l.e.AddSilence(s, recorded)
	if err != nil {
		l.t.Fatal(err)
	}
	return out
}

// Requirements: 009/FR-004
func TestSilenceIsChecked(t *testing.T) {
	l := newLab(t)
	hour := noon.Add(time.Hour)
	for name, x := range map[string]struct {
		s    Silence
		says string
	}{
		"nothing":         {Silence{EndsAt: hour, Reason: "x"}, "at least one"},
		"both":            {Silence{EndsAt: hour, Reason: "x", Everything: true, Nodes: []string{"a"}}, "not both"},
		"reason":          {Silence{EndsAt: hour, Everything: true, Reason: " \n "}, "reason"},
		"long reason":     {Silence{EndsAt: hour, Everything: true, Reason: strings.Repeat("ñ", 501)}, "500"},
		"control":         {Silence{EndsAt: hour, Everything: true, Reason: "a\x1b[31m"}, "reason"},
		"severity":        {Silence{EndsAt: hour, Everything: true, Reason: "x", MinimumSeverity: "high"}, "severity"},
		"end in the past": {Silence{EndsAt: noon.Add(-time.Hour), StartsAt: noon.Add(-2 * time.Hour), Everything: true, Reason: "x"}, "end"},
		"end first":       {Silence{EndsAt: hour, StartsAt: hour.Add(time.Hour), Everything: true, Reason: "x"}, "end"},
		"long":            {Silence{EndsAt: noon.Add(30*24*time.Hour + time.Second), Everything: true, Reason: "x"}, "30 days"},
		"ahead":           {Silence{StartsAt: noon.Add(91 * 24 * time.Hour), EndsAt: noon.Add(92 * 24 * time.Hour), Everything: true, Reason: "x"}, "90 days"},
		"names":           {Silence{EndsAt: hour, Reason: "x", Trunks: many(101)}, "100 names"},
	} {
		_, err := l.e.AddSilence(x.s, recorded)
		if !errcode.Is(err, errcode.SilenceInvalid) || !strings.Contains(err.Error(), x.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s := l.silence(Silence{EndsAt: hour, StartsAt: noon.Add(-time.Hour), Trunks: []string{"b", "a", "b"}, Reason: "  " + strings.Repeat("ñ", 500), CreatedBy: state.Actor{Kind: "user", ID: "1", User: "ann"}})
	if len(s.ID) != 36 || !s.StartsAt.Equal(noon) || !slices.Equal(s.Trunks, []string{"a", "b"}) || strings.HasPrefix(s.Reason, " ") {
		t.Errorf("%+v", s)
	}
	no := errors.New("no record")
	if _, err := l.e.AddSilence(Silence{EndsAt: hour, Everything: true, Reason: "x"}, func(*Silence) error { return no }); !errors.Is(err, no) || len(l.e.Silences()) != 1 {
		t.Errorf("without a record: %v", err)
	}
	l.o.Write = func(string, string, []byte) error { return errors.New("full") }
	l.start()
	if _, err := l.e.AddSilence(Silence{EndsAt: hour, Everything: true, Reason: "x"}, recorded); err == nil || len(l.e.Silences()) != 1 {
		t.Errorf("without a place on the disk: %v, %d", err, len(l.e.Silences()))
	}
}

func many(n int) (out []string) {
	for i := range n {
		out = append(out, strings.Repeat("a", i+1))
	}
	return out
}

// Requirements: 009/FR-004
func TestSilenceCovers(t *testing.T) {
	a := Alert{Rule: "r1", Severity: "warning", Object: Object{definitions.ByTrunk, "carrier-a", "acme"}}
	node, all := Alert{Rule: "r2", Severity: "critical", Object: Object{Kind: definitions.ByNode, Name: "edge-a"}}, Alert{Rule: "r1", Severity: "info", Object: Object{Kind: definitions.ByAll}}
	of := func(n ...string) []string { return n }
	for name, x := range map[string]struct {
		s    Silence
		want [3]bool
	}{
		"nothing":          {Silence{}, [3]bool{}},
		"everything":       {Silence{Everything: true}, [3]bool{true, true, true}},
		"severity":         {Silence{Everything: true, MinimumSeverity: "warning"}, [3]bool{true, true, false}},
		"rule":             {Silence{Rules: of("r1")}, [3]bool{true, false, true}},
		"trunk":            {Silence{Trunks: of("carrier-b", "carrier-a")}, [3]bool{true, false, false}},
		"node":             {Silence{Nodes: of("edge-a")}, [3]bool{false, true, false}},
		"tenant":           {Silence{Tenants: of("acme")}, [3]bool{true, false, false}},
		"all agree":        {Silence{Rules: of("r1"), Trunks: of("carrier-a"), Tenants: of("acme"), MinimumSeverity: "info"}, [3]bool{true, false, false}},
		"one does not":     {Silence{Rules: of("r2"), Trunks: of("carrier-a")}, [3]bool{}},
		"nor the severity": {Silence{Trunks: of("carrier-a"), MinimumSeverity: "critical"}, [3]bool{}},
	} {
		for i, v := range []*Alert{&a, &node, &all} {
			if got := x.s.Covers(v); got != x.want[i] {
				t.Errorf("%s, %s: %t", name, v.Object.Kind, got)
			}
		}
	}
}

// A silence works from the moment in which somebody writes it, ends when they
// say, and is there after a restart.
//
// Requirements: 009/FR-004, 009/FR-015
func TestSilenceWhileItFires(t *testing.T) {
	l := newLab(t, oneWayRule())
	n := 5
	on := func() { l.ends(n, "carrier-a", oneWay); l.ends(5-n, "carrier-a") }
	l.during(3*time.Minute, on)
	l.tells("noc started carrier-a/critical 1")
	s := l.silence(Silence{Trunks: []string{"carrier-a"}, EndsAt: l.clk.Now().Add(2 * time.Hour)})
	l.is("carrier-a", StateSilenced)
	l.during(10*time.Minute, on)
	l.tells("")
	l.start()
	l.is("carrier-a", StateSilenced)
	by := state.Actor{Kind: "user", ID: "2", User: "bob"}
	may := func(*Silence) error { return nil }
	if _, err := l.e.EndSilence("gone", by, may, recorded); !errcode.Is(err, errcode.AlertNotFound) {
		t.Error(err)
	}
	no := errors.New("no")
	if _, err := l.e.EndSilence(s.ID, by, func(*Silence) error { return no }, recorded); !errors.Is(err, no) {
		t.Error(err)
	}
	if _, err := l.e.EndSilence(s.ID, by, may, func(*Silence) error { return no }); !errors.Is(err, no) || l.e.Silences()[0].EndedAt != nil {
		t.Error(err)
	}
	ended, err := l.e.EndSilence(s.ID, by, may, recorded)
	if err != nil || ended.EndedBy.User != "bob" || !ended.EndedAt.Equal(l.clk.Now()) {
		t.Errorf("%+v %v", ended, err)
	}
	l.is("carrier-a", StateFiring)
	if _, err := l.e.EndSilence(s.ID, by, may, recorded); !errcode.Is(err, errcode.SilenceEnded) {
		t.Error(err)
	}
	// The destination knew of it already.
	l.during(time.Minute, on)
	l.tells("")
	// One for later does nothing until then, and one that is over is kept for
	// 90 days.
	l.silence(Silence{Everything: true, StartsAt: l.clk.Now().Add(10 * time.Minute), EndsAt: l.clk.Now().Add(20 * time.Minute)})
	l.during(9*time.Minute, on)
	l.is("carrier-a", StateFiring)
	l.during(2*time.Minute, on)
	l.is("carrier-a", StateSilenced)
	l.during(10*time.Minute, on)
	l.is("carrier-a", StateFiring)
	if list := l.e.Silences(); len(list) != 2 || list[1].ID != s.ID {
		t.Errorf("%+v", list)
	}
	l.clk.Advance(91 * 24 * time.Hour)
	l.look()
	if len(l.e.Silences()) != 0 {
		t.Error("they are kept for ever")
	}
}

// Requirements: 009/FR-023, 009/FR-024
func TestSilenceSeenBy(t *testing.T) {
	l := newLab(t) // carrier-a is of customer-a
	acme, err := access.Limit([]string{"customer-a"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	by := state.Actor{Kind: "user", ID: "1", User: "ann"}
	for name, x := range map[string]struct {
		s         Silence
		whole, ok bool
		trunks    []string
	}{
		"theirs":         {Silence{Trunks: []string{"carrier-a"}}, true, true, []string{"carrier-a"}},
		"the tenant":     {Silence{Tenants: []string{"customer-a"}}, true, true, nil},
		"of others":      {Silence{Trunks: []string{"carrier-b"}}, false, false, nil},
		"of both":        {Silence{Trunks: []string{"carrier-a", "carrier-b"}}, false, true, []string{"carrier-a"}},
		"everything":     {Silence{Everything: true}, false, true, nil},
		"a rule":         {Silence{Rules: []string{"r1"}}, false, true, nil},
		"trunk and node": {Silence{Trunks: []string{"carrier-a"}, Nodes: []string{"edge-z"}}, false, true, []string{"carrier-a"}},
	} {
		x.s.Reason, x.s.CreatedBy = "carrier-b is moved", by
		got, whole, ok := x.s.SeenBy(acme, l.set)
		if whole != x.whole || ok != x.ok || !slices.Equal(got.Trunks, x.trunks) || len(got.Nodes) != 0 {
			t.Errorf("%s: %+v %t %t", name, got, whole, ok)
		}
		if hidden := got.Reason == "" && got.CreatedBy.User == ""; hidden == whole {
			t.Errorf("%s: %+v", name, got)
		}
		if got, whole, ok := x.s.SeenBy(access.Everything(), l.set); !whole || !ok || got.Reason == "" {
			t.Errorf("%s, without limits: %+v", name, got)
		}
	}
}
