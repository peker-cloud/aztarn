// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
)

// Aggregates is the answer of GET /aggregates/….
type Aggregates struct {
	AggregatesHead
	Points []Point `json:"points"` // by time and group; what has no count is absent
}

// AggregatesHead is Aggregates without its points.
type AggregatesHead struct {
	Range Range    `json:"range"`
	Step  string   `json:"step"` // `1m`, `5m`, `15m`, `1h` or `1d`
	By    []string `json:"by"`   // as in the request
	// Groups are the largest ones, by the names in by. Without by there is
	// one, which is everything.
	Groups []map[string]string `json:"groups"`
	Other  bool                `json:"other"` // points with the group null add the groups that are not listed
	// CountedBy: `first_node` counts a call once, under the node that observed
	// it first; `every_node` counts a message under each node that did.
	CountedBy string `json:"counted_by"`
	// Incomplete: the caller is limited, and there were so many different
	// sources, trunks or tenants that some calls were counted without them.
	// They are not in these counts.
	Incomplete   bool       `json:"incomplete"`
	Partial      bool       `json:"partial"`
	Reason       *string    `json:"reason"`        // of a partial answer: `timeout` or `day_dropped`
	CompleteFrom time.Time  `json:"complete_from"` // before it, a missing point is unknown and not zero
	OldestStored *time.Time `json:"oldest_stored"` // start of the oldest stored day, when the range starts before it
	TookMS       int64      `json:"took_ms"`
}

// Point is a count of a group in a time step.
type Point struct {
	At    time.Time `json:"at"`    // start of the time step
	Group *int      `json:"group"` // position in groups, from 0; null for the groups that are not listed
	Count uint64    `json:"count"`
}

func aggregateEndpoints() []endpoint {
	one := func(path, doc, name, names string, typ storage.DayType, counted string) endpoint {
		return endpoint{
			method: http.MethodGet, path: path, doc: doc, rule: access.Rule{Permission: access.ViewCalls}, answer: Aggregates{},
			params: append(slices.Clone(rangeParams), []param{
				{name: "step", doc: "Length of a time step: 1m, 5m, 15m, 1h or 1d. The shortest with at most 1,500 steps by default."},
				{name: "by", doc: "Up to two of node, source and " + name + ".", many: true},
				{name: "node", doc: "Only these nodes.", many: true},
				{name: "source", doc: "Only these source addresses.", many: true},
				{name: name, doc: names, many: true},
			}...),
			serve: func(c *call) error { return aggregates(c, name, typ, counted) },
		}
	}
	return []endpoint{
		one("/aggregates/calls", "Counts calls by time step.", "outcome", "Only these outcomes: answered, or the final status.", storage.TypeMinute, "first_node"),
		one("/aggregates/outside-calls", "Counts the messages outside calls by time step.", "method", "Only these methods, or classes of answers such as 2xx.", storage.TypeNonInvite, "every_node"),
	}
}

const maxFilter = 100

func aggregates(c *call, name string, typ storage.DayType, counted string) error {
	r := search.CountRequest{Type: typ, Range: c.rangeText(), Nodes: c.params["node"], Sources: c.params["source"], Names: c.params[name]}
	if max(len(r.Nodes), len(r.Sources), len(r.Names)) > maxFilter {
		return invalid(fmt.Sprintf("a filter has more than %d values", maxFilter))
	}
	if s := c.params.Get("step"); s != "" {
		i := slices.IndexFunc(search.CountSteps, func(d time.Duration) bool { return search.StepText(d) == s })
		if i < 0 {
			return invalid("step is not 1m, 5m, 15m, 1h or 1d")
		}
		r.Step = search.CountSteps[i]
	}
	dimensions := map[string]storage.Dimension{"node": storage.ByNode, "source": storage.BySource, name: storage.ByName}
	by := c.params["by"]
	for i, b := range by {
		d, ok := dimensions[b]
		if !ok || slices.Contains(by[:i], b) || i >= storage.MaxDimensions {
			return invalid("by is not one or two different ones of node, source and " + name)
		}
		r.By = append(r.By, d)
	}
	n, err := c.Counts(r)
	if err != nil {
		return err
	}
	head := AggregatesHead{
		Range: Range{n.Range.From, n.Range.To, n.DefaultRange}, Step: search.StepText(n.Step), By: array(by), Groups: []map[string]string{}, CountedBy: counted,
		Incomplete: n.Incomplete, Partial: n.Partial, Reason: text(n.Reason), CompleteFrom: n.CompleteFrom, OldestStored: n.OldestStored, TookMS: n.Took.Milliseconds(),
		Other: slices.ContainsFunc(n.Points, func(p search.Count) bool { return p.Group == storage.OtherGroups }),
	}
	if len(by) == 0 {
		head.Groups = append(head.Groups, map[string]string{})
	}
	for _, key := range n.Groups {
		g := map[string]string{}
		for i, b := range by {
			g[b] = key[i]
		}
		head.Groups = append(head.Groups, g)
	}
	return stream(c, &head, "points", func(yield func(Point) bool) {
		for _, p := range n.Points {
			x := Point{At: p.At, Count: p.Count}
			if p.Group != storage.OtherGroups {
				x.Group = &p.Group
			}
			if !yield(x) {
				return
			}
		}
	})
}
