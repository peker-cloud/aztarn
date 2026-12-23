// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/observe"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
)

// Collector shows the state of the collector.
type Collector interface {
	StatusView() statusview.Status
	StorageView() *statusview.StorageStatus
	RecentEvents(n int) []observe.Event
}

// Events is the answer of GET /collector/events.
type Events struct {
	Events []observe.Event `json:"events"`
}

func collectorEndpoints(o *Options) []endpoint {
	rule := access.Rule{Permission: access.ManageSettings, Whole: true}
	return []endpoint{
		{
			method: http.MethodGet, path: "/collector/status", doc: "The state of the collector, as aztarn collector status --json shows it.", rule: rule, answer: statusview.Status{},
			serve: func(c *call) error { return c.answer(http.StatusOK, o.Collector.StatusView()) },
		},
		{
			method: http.MethodGet, path: "/collector/events", doc: "The latest events of the collector, the newest first.", rule: rule, answer: Events{},
			params: []param{{name: "limit", doc: "How many, 1 to 1,000. 100 by default.", kind: "integer"}},
			serve: func(c *call) error {
				n, err := c.number("limit", 100, 1, observe.RingSize)
				if err != nil {
					return err
				}
				out := Events{Events: o.Collector.RecentEvents(n)}
				if out.Events == nil {
					out.Events = []observe.Event{}
				}
				return c.answer(http.StatusOK, &out)
			},
		},
		{
			method: http.MethodGet, path: "/collector/storage", doc: "The state of the storage: its size, days and last maintenance.", rule: rule, answer: statusview.StorageStatus{},
			serve: func(c *call) error { return c.answer(http.StatusOK, o.Collector.StorageView()) },
		},
	}
}
