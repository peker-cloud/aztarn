// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/definitions"
)

// Format is that of Document.
const Format = 1

// Document is what a webhook gets (contracts/notifications.md).
type Document struct {
	Format       int     `json:"format"`
	ID           string  `json:"id"`
	Kind         string  `json:"kind"`
	Installation *string `json:"installation"`
	Alerts       []Item  `json:"alerts"`
}

// Item is one alert in a Document, and in the API.
type Item struct {
	ID       string     `json:"id"`
	Change   int        `json:"change"`
	Event    string     `json:"event,omitempty"`
	Severity string     `json:"severity"`
	Rule     ItemRule   `json:"rule"`
	Object   ItemObject `json:"object"`
	Metric   *string    `json:"metric"`
	Value    *float64   `json:"value"`
	Unit     *string    `json:"unit"`
	Limit    *float64   `json:"threshold"`
	Way      *string    `json:"direction"`
	Calls    *int64     `json:"calls,omitempty"`
	Matching *int64     `json:"matching,omitempty"`
	Basis    string     `json:"basis"`
	Window   *int       `json:"window_s"`
	Started  time.Time  `json:"started_at"`
	Ended    *time.Time `json:"ended_at"`
	Reason   *string    `json:"end_reason"`
	Summary  string     `json:"summary"`
	URL      *string    `json:"url"`
}

// ItemRule names the rule.
type ItemRule struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	Type string  `json:"type"`
	Note *string `json:"note"`
}

// ItemObject is what the alert is about.
type ItemObject struct {
	Kind   string  `json:"kind"`
	Name   *string `json:"name"`
	Tenant *string `json:"tenant"`
}

func text(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ItemOf writes an alert. public is the address of the installation; without
// it there is no link.
func ItemOf(a *alerts.Alert, change int, event string, t *Texts, public string) Item {
	out := Item{
		ID: a.ID, Change: change, Event: event, Severity: a.Severity, Rule: ItemRule{a.Rule, a.RuleName, a.Type, text(a.Note)}, Object: ItemObject{a.Object.Kind, text(a.Object.Name), text(a.Object.Tenant)},
		Metric: text(a.Metric), Unit: text(a.Unit), Limit: a.Threshold, Way: text(a.Direction), Basis: string(a.Basis), Started: a.StartedAt.UTC(), Ended: a.EndedAt, Reason: text(a.EndReason), Summary: t.Summary(a),
	}
	if a.Window > 0 {
		out.Window = &a.Window
	}
	if v := a.Last; v != nil {
		value := v.Value
		out.Value = &value
		if a.Basis != definitions.BasisState && !a.More() {
			calls, matching := v.Calls, v.Matching
			out.Calls, out.Matching = &calls, &matching
		}
	}
	out.URL = text(URLOf(a, public))
	return out
}

// URLOf is the link of an alert, or empty.
func URLOf(a *alerts.Alert, public string) string {
	if p := a.Link.Path(); public != "" && p != "" {
		return public + p
	}
	return ""
}
