// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// viewed answers every request with the same value for each group.
type viewed struct {
	mu    sync.Mutex
	asked []quality.Request
	err   error
}

func (v *viewed) view(_ context.Context, r quality.Request) (*quality.View, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.asked = append(v.asked, r)
	if v.err != nil {
		return nil, v.err
	}
	out := &quality.View{By: r.By, Metrics: r.Metrics, Groups: []quality.Group{{}}, Bounds: []time.Time{t0.Add(-time.Hour), t0}}
	if r.By != "" {
		out.Groups = []quality.Group{{Name: "a", Label: "Carrier A"}, {Name: quality.None}, {Name: quality.Other}}
	}
	if !r.Whole {
		out.Bounds = []time.Time{t0.Add(-2 * time.Hour), t0.Add(-time.Hour), t0}
	}
	for range out.Groups {
		var row []quality.Cell
		for range len(out.Bounds) - 1 {
			c := quality.Cell{Calls: 30, Observed: quality.ObservedFull, Values: make([]quality.Value, len(r.Metrics))}
			c.Values[0] = quality.Value{Value: 80, Of: 30, Crossed: &quality.Crossed{Value: 90, Origin: definitions.Origin{Kind: definitions.FromProduct}}}
			row = append(row, c)
		}
		out.Cells = append(out.Cells, row)
	}
	return out, nil
}

func (r *rig) strip(p *Panel) (s *Strip) {
	r.t.Helper()
	r.b.step(r.clk.Now())
	r.b.reads.Wait()
	if e := r.next(p)["quality"]; e != "" {
		if err := json.Unmarshal([]byte(e), &s); err != nil {
			r.t.Fatal(err)
		}
	}
	return s
}

func through(in, out string) func(*live.IndexRow) {
	return func(x *live.IndexRow) { x.TrunkIn, x.TrunkOut = in, out }
}

// Requirements: 006/FR-033
func TestStrip(t *testing.T) {
	r, v := newRig(t, 64), &viewed{}
	trunks := true
	r.b.o.Quality, r.b.o.Trunks = v.view, func() bool { return trunks }
	r.call("1", 1, on("node-a"), through("a", "b"))
	r.call("2", 2, on("node-b"), through("a", "a"))
	r.call("3", 3, on("node-b"))
	all, same, one := r.join("", access.Everything(), 25), r.join("from:1", access.Everything(), 50), r.join("", only(t, "node-a", "node-b"), 25)
	s := r.strip(all)
	if s == nil || s.By != quality.ByTrunk || len(s.All) != 3 || s.All[0].Crossed != "default" || len(s.Rows) != 3 || len(s.Bounds) != 3 || s.Reason != nil {
		t.Fatalf("%+v", s)
	}
	if x := s.Rows[0]; x.Label != "Carrier A" || len(x.Cells) != 2 || x.Cells[0].Value != 80 || x.Calls == nil || *x.Calls != "trunk:a" || *s.Rows[1].Calls != "trunk:none" || s.Rows[2].Calls != nil {
		t.Errorf("%+v", s.Rows)
	}
	if s := r.strip(one); s == nil || *s.Rows[0].Calls != "trunk:a (node.first:node-a OR node.first:node-b)" {
		t.Errorf("limited: %+v", s)
	}
	if s := r.strip(same); s == nil {
		t.Error("another panel of the scope got nothing")
	}
	// Three for each scope, whatever the panels, and again in the next minute.
	if len(v.asked) != 6 {
		t.Errorf("%d reads", len(v.asked))
	}
	r.clk.Advance(time.Minute)
	trunks = false
	if s := r.strip(all); s == nil || s.By != quality.ByNode || len(v.asked) != 12 {
		t.Errorf("without trunks: %+v, %d reads", s, len(v.asked))
	}
	r.clk.Advance(time.Minute)
	v.err = errcode.New(errcode.SearchNoProgress)
	if s := r.strip(all); s == nil || s.Reason == nil || *s.Reason != errcode.SearchNoProgress.ID() || s.Rows == nil {
		t.Errorf("without an answer: %+v", s)
	}
}

// Requirements: 006/FR-033
func TestCallsByTrunk(t *testing.T) {
	r := newRig(t, 64)
	r.call("1", 1, on("node-a"), through("a", "b"))
	r.call("2", 2, on("node-b"), through("a", "a"))
	r.call("3", 3, on("node-b"))
	p := r.join("", access.Everything(), 25)
	if e := r.next(p)["trunks"]; e != `{"a":2,"b":1,"none":1}` {
		t.Errorf("trunks: %s", e)
	}
	r.end("1")
	r.clk.Advance(nodesEvery)
	r.step()
	if e := r.next(p)["trunks"]; e != `{"a":1,"none":1}` {
		t.Errorf("after one ended: %s", e)
	}
	if x := r.b.Look(t.Context(), nil, only(t, "node-b"), 25, time.UTC); len(x.Along) != 2 || x.Along["a"] != 1 {
		t.Errorf("%+v", x.Along)
	}
}
