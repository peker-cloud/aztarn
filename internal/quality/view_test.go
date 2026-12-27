// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

type viewer struct {
	*rig
	*Views
	doc *definitions.Document
}

func newViewer(t *testing.T, at time.Time) *viewer {
	v := &viewer{rig: newRig(t, at, 0), doc: &definitions.Document{Trunks: []definitions.Trunk{{Name: "a", Label: "Carrier A"}, {Name: "b"}}}}
	v.Views = NewViews(ViewOptions{
		Storage: v.memory, Clock: v.clk,
		Pending: func(q bool, from, to time.Time, fn func(time.Time, Key, *Values)) {
			v.rig.Pending(q, from, to, fn)
		},
		Definitions: func() *definitions.Set { return definitions.Compile(v.doc) },
		Limited: func(ctx context.Context, _ *access.Identity, fn func(context.Context) (bool, error)) error {
			_, err := fn(ctx)
			return err
		},
		DefaultRange: func() time.Duration { return time.Hour }, Minutes: func() time.Duration { return 30 * 24 * time.Hour },
	})
	return v
}

var everybody = &access.Identity{Scope: access.Everything()}

func positions(names ...string) (out []int) {
	for _, n := range names {
		out = append(out, definitions.MetricIndex(n))
	}
	return out
}

func (v *viewer) view(t *testing.T, r Request) *View {
	t.Helper()
	if r.Identity == nil {
		r.Identity = everybody
	}
	out, err := v.View(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (x *View) row(name string) []Cell {
	i := slices.IndexFunc(x.Groups, func(g Group) bool { return g.Name == name })
	if i < 0 {
		return nil
	}
	return x.Cells[i]
}

// Requirements: 006/FR-019, 006/FR-034, 006/FR-037
func TestView(t *testing.T) {
	v := newViewer(t, noon)
	for i := range 40 {
		c := call(answered(1000, 1000), through("a", "b", ""), from("edge-a", noon.Add(5*time.Minute)))
		if i%4 == 0 {
			c = call(ended(503, false), through("a", "", ""), from("edge-b", noon.Add(5*time.Minute)))
		}
		v.Call(c)
	}
	v.Call(call(answered(1000, 1000), from("edge-b", noon.Add(40*time.Minute))))
	v.pass(70 * time.Minute)
	out := v.view(t, Request{By: ByTrunk, Metrics: positions("asr", "ner"), Range: query.RangeText{From: "2026-03-04T11:00", To: "2026-03-04T13:10"}})
	if out.Step != 30*time.Minute || len(out.Bounds) != 6 || !out.Exceeds || out.Next != "" {
		t.Fatalf("%+v", out)
	}
	if got := fmt.Sprint(out.Groups); got != "[{a Carrier A} {b } {none }]" {
		t.Errorf("groups %s", got)
	}
	var seen []string
	for _, c := range out.row("a") {
		seen = append(seen, fmt.Sprint(c.Observed, " ", c.Calls))
	}
	if want := []string{"none 0", "none 0", "full 40", "full 0", "full 0"}; !slices.Equal(seen, want) {
		t.Errorf("trunk a: %q, want %q", seen, want)
	}
	c := out.row("a")[2]
	if x := c.Values[1]; x.Value != 75 || x.Of != 40 || x.Few || x.Crossed == nil || !x.Crossed.Critical || x.Crossed.Value != 80 || x.Crossed.Origin.Set() {
		t.Errorf("NER is %+v", x)
	}
	if x := c.Values[0]; x.Value != 75 || x.Crossed != nil {
		t.Errorf("ASR is %+v", x)
	}
	if x := out.row("none")[3]; x.Calls != 1 || !x.Values[0].Few || x.Values[0].Crossed != nil {
		t.Errorf("a call without a trunk: %+v", x)
	}
	if out.row("a")[0].Values != nil {
		t.Error("a time without the collector has values")
	}
	// The thresholds of the trunk.
	v.doc.Metrics.Trunks = map[string]map[string]definitions.MetricChange{"a": {"ner": {Critical: new(70.0), Warning: new(78.0)}}}
	out = v.view(t, Request{By: ByTrunk, Metrics: positions("ner"), Trunks: []string{"a"}, Range: query.RangeText{Last: "2h"}})
	if x := out.row("a")[2].Values[0]; len(out.Groups) != 1 || x.Crossed == nil || x.Crossed.Critical || x.Crossed.Origin.Name != "a" {
		t.Errorf("%+v", out)
	}
	// One node.
	nodes, _ := access.Nodes("edge-b")
	limited := &access.Identity{Scope: nodes}
	out = v.view(t, Request{Identity: limited, By: ByTrunk, Range: query.RangeText{Last: "2h"}})
	if x := out.row("a")[2]; x.Calls != 10 || x.Observed != ObservedFull {
		t.Errorf("limited to a node: %+v", x)
	}
	out = v.view(t, Request{Identity: limited, By: ByNode, Range: query.RangeText{Last: "2h"}})
	if len(out.Groups) != 1 || out.row("edge-b")[2].Calls != 10 {
		t.Errorf("limited to a node, by node: %+v", out)
	}
	out = v.view(t, Request{Range: query.RangeText{Last: "2h"}, Step: time.Minute})
	if len(out.Cells[0]) < 120 || out.Range.To.Before(v.clk.Now()) || out.Cells[0][len(out.Cells[0])-1].Observed == ObservedNone {
		t.Errorf("by minute: %d cells until %s", len(out.Cells[0]), out.Range.To)
	}
	for name, r := range map[string]Request{
		"trunk and destination": {By: ByTrunk, Destinations: []string{"x"}}, "by": {By: "x"}, "weeks": {Weeks: 9},
		"minutes of a year ago": {Range: query.RangeText{From: "2025-03-04", To: "2025-03-05"}, Step: time.Minute}, "too many steps": {Range: query.RangeText{Last: "30d"}, Step: 15 * time.Minute},
	} {
		r.Identity = everybody
		if _, err := v.View(t.Context(), r); !errcode.Is(err, errcode.APIRequestInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Requirements: 006/FR-019
func TestViewPages(t *testing.T) {
	v := newViewer(t, noon)
	v.doc.Trunks = nil
	for i := range 230 {
		v.Call(call(through(fmt.Sprintf("t%03d", i), "", "")))
	}
	v.Call(call())
	v.pass(time.Minute)
	var all []Group
	r := Request{By: ByTrunk}
	for {
		out := v.view(t, r)
		if len(out.Groups) > MaxGroups {
			t.Fatalf("%d groups", len(out.Groups))
		}
		for g := range out.Groups {
			if n := out.Cells[g][len(out.Cells[g])-1].Calls; n != 1 {
				t.Errorf("%s has %d calls", out.Groups[g].Name, n)
			}
		}
		all = append(all, out.Groups...)
		if r.After = out.Next; r.After == "" {
			break
		}
	}
	// Many steps: fewer groups in a page.
	if out := v.view(t, Request{By: ByTrunk, Step: time.Minute, Range: query.RangeText{Last: "20h"}}); len(out.Groups)*(len(out.Bounds)-1) > MaxCells || len(out.Groups) < 10 || out.Next == "" {
		t.Errorf("%d groups with %d steps", len(out.Groups), len(out.Bounds)-1)
	}
	if len(all) != 231 || all[230].Name != None || !slices.IsSortedFunc(all, func(a, b Group) int { return compareNames(a.Name, b.Name) }) {
		t.Errorf("%d groups in all", len(all))
	}
}

// Requirements: 006/FR-021
func TestViewWithWeeks(t *testing.T) {
	v := newViewer(t, noon.AddDate(0, 0, -21))
	// Three weeks ago 10 calls answered, one of 30 failed two weeks ago, and
	// the collector did not run last week.
	for w, n := range map[int]int{3: 10, 2: 30} {
		for i := range n {
			c := call(answered(1000, 1000), from("n", noon.AddDate(0, 0, -7*w).Add(time.Minute)))
			if w == 2 && i < 15 {
				c = call(ended(503, false), from("n", noon.AddDate(0, 0, -7*w).Add(time.Minute)))
			}
			v.Call(c)
		}
	}
	v.pass(20 * time.Minute)
	v.FlushAll(v.clk.Now())
	v.clk.AdvanceTo(noon.AddDate(0, 0, -14))
	v.pass(20 * time.Minute)
	v.clk.AdvanceTo(noon)
	v.pass(20 * time.Minute)
	out := v.view(t, Request{Metrics: positions("asr", "attempts"), Weeks: 4, Range: query.RangeText{From: "2026-03-04T12:00", To: "2026-03-04T12:15"}})
	b := out.Cells[0][0].Values[0].Base
	if b == nil || b.Weeks != 2 || b.Value != 62.5 || b.Of != 40 {
		t.Errorf("base %+v", b)
	}
	if b := out.Cells[0][0].Values[1].Base; b.Value != 20 || b.Of != 40 {
		t.Errorf("attempts of a week: %+v", b)
	}
	if out = v.view(t, Request{Metrics: positions("asr"), Range: query.RangeText{Last: "1h"}}); out.Cells[0][0].Observed == ObservedNone && out.Cells[0][0].Values != nil || out.Partial {
		t.Errorf("%+v", out)
	}
}

// slowWeeks does not answer about earlier times.
type slowWeeks struct{ *memory }

func (s slowWeeks) ReadQuality(ctx context.Context, q storage.QualityRange, fn func(*writeq.QualityRow) error) error {
	if q.To.Before(noon) {
		return storage.ErrTimeout
	}
	return s.memory.ReadQuality(ctx, q, fn)
}

// Requirements: 006/FR-021
func TestViewWithoutTimeForTheWeeks(t *testing.T) {
	v := newViewer(t, noon)
	v.Call(call())
	v.o.Storage = slowWeeks{v.memory}
	out := v.view(t, Request{Metrics: positions("asr"), Weeks: 1, Range: query.RangeText{From: "2026-03-04T12:00", To: "2026-03-04T12:15"}})
	if !out.Partial || out.Cells[0][0].Calls != 1 || out.Cells[0][0].Values[0].Base != nil {
		t.Errorf("%+v", out)
	}
	v.o.Limited = func(context.Context, *access.Identity, func(context.Context) (bool, error)) error {
		return errcode.New(errcode.SearchBusy)
	}
	if _, err := v.View(t.Context(), Request{Identity: everybody}); !errcode.Is(err, errcode.SearchBusy) {
		t.Errorf("%v", err)
	}
}

// dropped is a storage whose oldest day goes away once.
type dropped struct {
	*memory
	n *int
}

func (s dropped) ReadQuality(ctx context.Context, q storage.QualityRange, fn func(*writeq.QualityRow) error) error {
	if *s.n > 0 {
		*s.n--
		return errors.Join(storage.ErrDayDropped)
	}
	return s.memory.ReadQuality(ctx, q, fn)
}

// Requirements: 006/FR-006
func TestBreakdown(t *testing.T) {
	v := newViewer(t, noon)
	n := 2
	v.o.Storage = dropped{v.memory, &n}
	for i := range 10 {
		v.Call(call(ended([]int{503, 486, 0}[i%3], i%2 == 0), through("a", "", "")))
	}
	v.Call(call(through("b", "", "")))
	v.pass(2 * time.Minute)
	out, all, err := v.Breakdown(t.Context(), Request{Identity: everybody, Trunks: []string{"a"}, Range: query.RangeText{From: "2026-03-04T12:00", To: "2026-03-04T12:01"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(all.Codes); got != "[{0 3} {486 3} {503 4}]" || all.Counts[Calls] != 10 || out.Step != time.Minute {
		t.Errorf("%s of %d calls in %s", got, all.Counts[Calls], out.Step)
	}
}
