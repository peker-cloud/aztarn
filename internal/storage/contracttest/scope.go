// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package contracttest

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/clock"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/metrics"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/query/querytest"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Everything that a reader of one node of three can ask is asked twice:
// before and after the calls of the other two are stored. Nothing of the
// answers may change.
func searchHidden(t *testing.T, s *suite) {
	scope, err := access.Nodes("edge-a")
	s.ok(err)
	who := &access.Identity{Kind: access.KindToken, ID: "1", Scope: scope}
	noon := day1.Time().Add(12 * time.Hour)
	var hidden []*writeq.CallRecord
	for i := range 60 {
		seen := s.full(i, day1, noon.Add(time.Duration(i%20)*time.Minute))
		if seen.Nodes = []string{"edge-a"}; i%2 == 0 {
			seen.Nodes = []string{"edge-b", "edge-a"}
		}
		s.write(seen)
		// At the same time, in hours without calls, in a day without them, and
		// long before every stored day.
		at := []time.Time{seen.FirstAt, day1.Time().Add(time.Hour), day2.Time().Add(23 * time.Hour), day1.Add(-20).Time()}[i%4]
		h := s.full(1000+i, day1, at)
		if h.Nodes = []string{"edge-b"}; i%3 == 0 {
			h.Nodes = []string{"core", "edge-b"}
		}
		if i%4 == 2 {
			h.Day = day2
		}
		hidden = append(hidden, h)
	}
	cfg := config.Defaults().Search
	sr := search.New(search.Options{Storage: s.Reader, Config: func() config.Search { return cfg }, Clock: clock.Real(), Metrics: metrics.New()})

	answers := func() map[string]any {
		out := map[string]any{}
		texts := append([]string{"", "node:edge-b", "node:core", "-node:edge-a", "node:none", "callid:call-1001@example.com"}, querytest.Queries...)
		for _, text := range texts {
			for _, limit := range []int{7, storage.MaxList} {
				q := s.step(text)
				q.Scope, q.Limit, q.From = scope, limit, day1.Add(-30).Time()
				out[fmt.Sprintf("step %d %s", limit, text)] = s.search(q)
			}
		}
		for _, r := range []query.RangeText{{From: day1.String(), To: day2.Add(1).String()}, {From: day1.Add(-5).String(), To: day1.Add(1).String()}, {From: day1.Add(-90).String(), To: day2.Add(30).String()}} {
			for _, text := range []string{"", "code:200", "number:15550001", "node:core"} {
				for _, limit := range []int{10, 60} {
					req := search.Request{Identity: who, Endpoint: "calls", Query: text, Range: r, Limit: limit}
					for page := 0; ; page++ {
						name := fmt.Sprintf("page %d of %d, %q, %+v", page, limit, text, r)
						p, err := sr.Calls(t.Context(), req)
						if err != nil {
							out[name] = err.Error()
							break
						}
						req.Cursor = p.Next
						more := p.Next != ""
						p.Took, p.Next = 0, "" // times differ, and the cursor holds the next step
						if out[name] = []any{p, more}; !more {
							break
						}
					}
				}
			}
		}
		for _, h := range hidden[:10] {
			for _, ref := range []storage.CallRef{{UUID: h.UUID}, {UUID: h.UUID, Day: h.Day}} {
				c, err := s.Reader.ReadCall(t.Context(), ref, scope)
				out[fmt.Sprintf("call %+v", ref)] = []any{c, err}
			}
		}
		return out
	}
	before := answers()
	for _, h := range hidden {
		s.write(h)
	}
	if n := len(s.search(s.step("node:core OR node:edge-b")).Rows); n < 60 {
		t.Fatalf("only %d calls of the other nodes are stored", n)
	}
	after := answers()
	if len(after) != len(before) {
		t.Errorf("%d answers, %d before", len(after), len(before))
	}
	for name, b := range before {
		if a := after[name]; !reflect.DeepEqual(a, b) {
			t.Fatalf("%s: %+v, before %+v", name, a, b)
		}
	}
}
