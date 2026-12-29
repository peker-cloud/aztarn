// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// SystemRulesRequest is the body of POST /alerts/system-rules.
type SystemRulesRequest struct {
	Version      int64    `json:"definitions_version"` // that was read
	Rules        []string `json:"rules"`               // names of templates about Aztarn itself
	Destinations []string `json:"destinations"`        // of all of them; can be empty
}

// SystemRules is its answer.
type SystemRules struct {
	Version int64                   `json:"definitions_version"` // after the change
	Rules   []definitions.AlertRule `json:"rules"`               // those that were enabled
}

func setupEndpoints() []endpoint {
	return []endpoint{{
		method: http.MethodPost, path: "/alerts/system-rules", doc: "Enables rules about Aztarn itself together, all or none, with the values of their templates. One that exists already is enabled with its own values. It leaves one audit record.",
		rule: access.Rule{Permission: access.ManageAlerts, Whole: true}, body: SystemRulesRequest{}, answer: SystemRules{},
		serve: func(c *call) error {
			var in SystemRulesRequest
			if err := c.body(&in); err != nil {
				return err
			}
			return reply(c, http.StatusOK)(c.EnableSystemRules(in, i18n.For(i18n.Fallback)))
		},
	}}
}

// EnableSystemRules enables rules about Aztarn itself, all or none. l is the
// language of the names that the new ones get.
func (c *Caller) EnableSystemRules(r SystemRulesRequest, l i18n.Localizer) (*SystemRules, error) {
	if len(r.Rules) == 0 {
		return nil, invalid("rules has no name")
	}
	next := c.InUse().Document().Clone()
	var bad definitions.Errors
	no := func(path string, i int, name string) {
		bad = append(bad, definitions.Error{Path: fmt.Sprintf("%s[%d]", path, i), Key: i18n.Key("definitions.error.no_name"), Args: []any{clip(name)}})
	}
	for i, d := range r.Destinations {
		if !c.hasDestination(d) {
			no("destinations", i, d)
		}
	}
	var names []string
	for i, name := range r.Rules {
		t := definitions.AlertTemplateOf(name)
		if t == nil || !t.System {
			no("rules", i, name)
			continue
		}
		at := slices.IndexFunc(next.Alerts.Rules, func(x definitions.AlertRule) bool { return x.Template == name })
		if at < 0 {
			x := t.Rule
			x.Name = freeName(next, l.T(t.Title()))
			next.Alerts.Rules = append(next.Alerts.Rules, x)
			at = len(next.Alerts.Rules) - 1
		}
		x := &next.Alerts.Rules[at]
		x.Enabled = true
		for _, d := range r.Destinations {
			if !slices.Contains(x.Destinations, d) {
				x.Destinations = append(slices.Clone(x.Destinations), d)
			}
		}
		names = append(names, x.Name)
	}
	if len(bad) > 0 {
		return nil, invalidRule(bad)
	}
	d, err := c.changeDefinitions(r.Version, next, false, admin.ActionDefinitionsChange)
	if err != nil {
		return nil, ruleError(err, -1)
	}
	out := &SystemRules{Version: d.Version}
	for _, x := range d.Alerts.Rules {
		if slices.Contains(names, x.Name) {
			out.Rules = append(out.Rules, x)
		}
	}
	return out, nil
}

// freeName is a name that no rule has.
func freeName(d *definitions.Document, name string) string {
	out := name
	for i := 2; slices.ContainsFunc(d.Alerts.Rules, func(r definitions.AlertRule) bool { return strings.EqualFold(r.Name, out) }); i++ {
		out = fmt.Sprintf("%s (%d)", name, i)
	}
	return out
}

// AlertSetupOffered tells whether the rules about Aztarn itself are offered:
// to whoever can enable them, while none is and nobody closed the offer.
func (c *Caller) AlertSetupOffered() bool {
	a := &c.InUse().Document().Alerts
	return c.ManagesAlerts() && !a.SetupDismissed && !slices.ContainsFunc(a.Rules, func(r definitions.AlertRule) bool {
		return r.Enabled && r.Basis() == definitions.BasisState
	})
}

// DismissAlertSetup closes the offer.
func (c *Caller) DismissAlertSetup(version int64) error {
	next := c.InUse().Document().Clone()
	next.Alerts.SetupDismissed = true
	_, err := c.changeDefinitions(version, next, false, admin.ActionDefinitionsChange)
	return err
}
