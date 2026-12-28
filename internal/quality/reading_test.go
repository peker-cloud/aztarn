// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package quality

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// slow is a storage behind a queue.
type slow struct {
	*memory
	queue  []*writeq.QualityRows
	before func() // the next read
	after  func() // the next read
}

func (s *slow) commit() {
	for _, r := range s.queue {
		s.push(r)
	}
	s.queue = nil
}

func (s *slow) ReadQuality(ctx context.Context, q storage.QualityRange, fn func(*writeq.QualityRow) error) error {
	before, after := s.before, s.after
	s.before, s.after = nil, nil
	if before != nil {
		before()
	}
	err := s.memory.ReadQuality(ctx, q, fn)
	if after != nil {
		after()
	}
	return err
}

// A view has every value once, whenever the rows are pushed and stored: also
// while it reads, and while the storage is not available.
//
// Requirements: 006/FR-019, 006/FR-034
func TestReading(t *testing.T) {
	v := newViewer(t, noon)
	s := &slow{memory: v.memory}
	v.Collector = NewCollector(Options{
		Push:  func(r writeq.Record) { s.queue = append(s.queue, r.(*writeq.QualityRows)) },
		Waits: func(r *writeq.QualityRows) bool { return slices.Contains(s.queue, r) },
		Clock: v.clk,
	})
	v.o.Storage, v.o.Read = s, func() *Reading { return v.Read() }
	calls := func(at time.Time, n int) {
		for range n {
			v.Call(call(answered(1000, 1000), through("a", "", ""), from("edge-a", at)))
		}
	}
	check := func(when string, want int64) {
		t.Helper()
		for _, step := range []time.Duration{time.Minute, Quarter} {
			out := v.view(t, Request{By: ByTrunk, Range: query.RangeText{From: "2026-03-04T12:00", To: "2026-03-04T14:00"}, Step: step})
			var n int64
			var observed []string
			for _, c := range out.row("a") {
				n += c.Calls
				if len(observed) == 0 || observed[len(observed)-1] != c.Observed {
					observed = append(observed, c.Observed)
				}
			}
			if n != want {
				t.Errorf("%s, by %s: %d calls, want %d", when, step, n, want)
			}
			if got := fmt.Sprint(observed); got != "[full part none]" && got != "[full none]" {
				t.Errorf("%s, by %s: observed %s", when, step, got)
			}
		}
	}
	calls(noon.Add(5*time.Minute), 3)
	v.pass(50 * time.Minute)
	if len(s.queue) == 0 || len(s.rows) != 0 {
		t.Fatalf("%d queued, %d stored", len(s.queue), len(s.rows))
	}
	check("before it is stored", 3)
	s.before = s.commit
	check("stored before it is read", 3)
	if len(s.rows) == 0 {
		t.Fatal("nothing was stored")
	}
	check("stored", 3)
	calls(noon.Add(6*time.Minute), 2) // late, so a difference
	check("a difference", 5)
	s.before = func() { v.FlushAll(v.clk.Now()); s.commit() }
	check("written and stored before it is read", 5)
	calls(noon.Add(7*time.Minute), 4)
	s.after = func() { v.FlushAll(v.clk.Now()); s.commit() }
	check("written and stored after it is read", 9)
	check("at the end", 9)
	v.pass(FlushEvery)
	if len(v.pushed) != 0 || len(v.waiting) != 0 || v.readers != 0 {
		t.Errorf("%d pushed, %d rows and %d readers are left", len(v.pushed), len(v.waiting), v.readers)
	}
	// The calls in progress of two nodes, with a storage away for hours.
	for i, node := range []string{"edge-a", "edge-b"} {
		v.pass(time.Duration(i+1) * time.Minute)
		v.Moved(nil, &Presence{Node: node, TrunkIn: "a"})
	}
	v.pass(3 * time.Hour)
	most := func() string {
		return fmt.Sprintf("%+v", v.history(t, Request{By: ByTrunk, Range: query.RangeText{Last: "4h"}, Step: Quarter}).Points)
	}
	away := most()
	s.commit()
	if got := most(); got != away || len(s.queue) != 0 {
		t.Errorf("after it was stored:\n%s\nbefore:\n%s", got, away)
	}
}
