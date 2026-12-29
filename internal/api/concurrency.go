// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/quality"
)

// Concurrency is the answer of GET /concurrency.
type Concurrency struct {
	QualityHead
	Points []ConcurrencyPoint `json:"points"` // one for each step and group, by time
}

// ConcurrencyPoint has the calls in progress of a group during one step.
type ConcurrencyPoint struct {
	At    time.Time `json:"at"`    // start of the step
	Group int       `json:"group"` // position in groups, from 0
	ConcurrencyValues
	// MaxAt is the start of the minute with the maximum, or of the quarter of
	// an hour with a step of 15 minutes or more. Null without calls.
	MaxAt      *time.Time         `json:"max_at"`
	FindingMax *int64             `json:"finding_max"` // most calls at once with a finding so far
	Base       *ConcurrencyValues `json:"base"`        // the same local time a week before; null without weeks
}

// ConcurrencyValues are the calls in progress during a time. They are null
// when the collector was not running.
type ConcurrencyValues struct {
	Max *int64 `json:"max"` // most calls at once
	// MaxAtMost: the maxima of several nodes, trunks or tenants were added, so there could have
	// been fewer calls at once.
	MaxAtMost       bool     `json:"max_at_most"`
	Mean            *float64 `json:"mean"`
	ObservedSeconds float64  `json:"observed_seconds"` // how long the collector was running
}

func concurrencyEndpoints() []endpoint {
	return []endpoint{{
		method: http.MethodGet, path: "/concurrency", doc: "Calls in progress by time step.", rule: access.Rule{Permission: access.ViewCalls}, answer: Concurrency{},
		params: append(rangeParams[:len(rangeParams):len(rangeParams)],
			param{name: "by", doc: "trunk, node or tenant. Everything together by default."},
			param{name: "step", doc: "Length of a time step: 1m, 15m, 30m, 1h or 1d, with at most 1,500 steps. By the length of the range by default. 1m is kept for 30 days."},
			param{name: "trunk", doc: "Only this trunk; none for the calls without one."},
			param{name: "node", doc: "Only the calls that this node observed first."},
			param{name: "tenant", doc: "Only the calls of this tenant. Not with a node and a trunk."},
			param{name: "weeks", doc: "1 compares with the same local time of the week before. 0 by default.", kind: "integer"},
			param{name: "cursor", doc: "The groups after those of the page that gave it. The other parameters must be the same."},
		),
		serve: concurrencyView,
	}}
}

// Concurrency reads the calls in progress over time that the caller may see.
func (c *Caller) Concurrency(r quality.Request) (*quality.History, error) {
	x, err := c.views()
	if err != nil {
		return nil, err
	}
	r.Identity = c.who
	return x.Concurrency(c.ctx, r)
}

func concurrencyView(c *call) error {
	r, err := c.viewRequest(quality.MaxHistoryWeeks)
	if err != nil {
		return err
	}
	h, err := c.Concurrency(r)
	if err != nil {
		return err
	}
	head := qualityHead(c, h.View)
	return stream(c, &head, "points", func(yield func(ConcurrencyPoint) bool) {
		for i := range len(h.Bounds) - 1 {
			for g := range h.Groups {
				p := &h.Points[g][i]
				x := ConcurrencyPoint{At: h.Bounds[i], Group: g, ConcurrencyValues: concurrencyValues(p)}
				if p.Observed > 0 {
					x.FindingMax = &p.FindingMax
				}
				if !p.At.IsZero() {
					x.MaxAt = &p.At
				}
				if p.Base != nil {
					x.Base = new(concurrencyValues(p.Base))
				}
				if !yield(x) {
					return
				}
			}
		}
	})
}

func concurrencyValues(p *quality.Point) ConcurrencyValues {
	x := ConcurrencyValues{ObservedSeconds: p.Observed.Seconds()}
	if p.Observed > 0 {
		x.Max, x.MaxAtMost, x.Mean = &p.Max, p.AtMost, known(p.Mean, 1)
	}
	return x
}
