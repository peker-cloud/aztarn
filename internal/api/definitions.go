// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/collector/admin"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Definitions is the answer of GET /definitions: what an administrator
// defined. A value that nobody set or confirmed is absent.
type Definitions struct {
	definitions.Document
	Effective []admin.EffectiveRule `json:"effective,omitempty"` // with `effective=true`: the values in use of every rule, and of those that a node or trunk changes, with their origin
	// AlertRulesLosing are the names of the alert rules that are limited to
	// something that this change deletes.
	AlertRulesLosing []string `json:"alert_rules_losing,omitempty"` // of PUT, also with `dry_run`: the alert rules limited to a trunk, tenant or destination group that this change deletes
}

// ConfirmRequest is the body of POST /definitions/confirm. It has a rule, a
// metric, or all.
type ConfirmRequest struct {
	Version int64  `json:"version"` // that was read
	Rule    string `json:"rule"`
	Metric  string `json:"metric"`
	All     bool   `json:"all"`
}

// Rules is the answer of GET /rules: the rules and thresholds in use.
type Rules struct {
	Version    int64            `json:"version"` // of the definitions
	Profile    string           `json:"profile"` // in use
	Profiles   []string         `json:"profiles"`
	Assistance AssistanceLevels `json:"assistance"`
	Rules      []Rule           `json:"rules"`
	Metrics    []MetricRule     `json:"metrics"` // thresholds of the quality views
}

// AssistanceLevels are how much the screens say beside the measurements:
// `off`, `metrics`, `findings` or `suggestions`.
type AssistanceLevels struct {
	Default     string `json:"default"`
	Maximum     string `json:"maximum"`
	Suggestions bool   `json:"suggestions"` // whether they are offered
}

// Rule is a rule with the values in use.
type Rule struct {
	ID             string             `json:"id"`
	Version        int                `json:"version"`
	Name           string             `json:"name"`        // in English
	Description    string             `json:"description"` // the condition
	Needs          string             `json:"needs"`       // what must have been observed to evaluate it
	Enabled        bool               `json:"enabled"`
	EnabledOrigin  definitions.Origin `json:"enabled_origin"`
	Severity       string             `json:"severity"` // `info`, `notice`, `warning` or `critical`
	SeverityOrigin definitions.Origin `json:"severity_origin"`
	Parameters     []RuleParameter    `json:"parameters"` // the first one is the threshold
	Overrides      []RuleOverride     `json:"overrides"`  // for a node or trunk
}

// RuleParameter is a parameter of a rule.
type RuleParameter struct {
	Name    string             `json:"name"`
	Unit    *string            `json:"unit"`
	Min     float64            `json:"min"`
	Max     float64            `json:"max"`
	Options []string           `json:"options"` // when it is one of these; empty for a number, or true or false
	Value   any                `json:"value"`
	Origin  definitions.Origin `json:"origin"`
}

// RuleOverride is what a rule has of its own for a node or a trunk.
type RuleOverride struct {
	Tenant     *string        `json:"tenant"`
	Node       *string        `json:"node"`
	Trunk      *string        `json:"trunk"`
	Enabled    *bool          `json:"enabled"`
	Severity   *string        `json:"severity"`
	Parameters map[string]any `json:"parameters"`
}

// MetricRule has the thresholds of a metric of the quality views.
type MetricRule struct {
	Metric         string             `json:"metric"`
	Unit           *string            `json:"unit"`
	Under          bool               `json:"under"` // a value under the threshold crosses it; otherwise one over it
	Warning        *float64           `json:"warning"`
	WarningOrigin  definitions.Origin `json:"warning_origin"`
	Critical       *float64           `json:"critical"`
	CriticalOrigin definitions.Origin `json:"critical_origin"`
	MinimumCalls   int                `json:"minimum_calls"` // with fewer it is not compared
}

func definitionEndpoints() []endpoint {
	either := access.Rule{Permission: access.ManageRules, Or: []access.Permission{access.ManageSettings, access.ManageCorrelation, access.ManageUsers, access.ManageAlerts}, Whole: true}
	return []endpoint{
		{
			method: http.MethodGet, path: "/rules", doc: "The analysis rules and the thresholds of the quality views, with the values in use and their origin.",
			rule: access.Rule{Permission: access.ViewCalls}, answer: Rules{},
			serve: func(c *call) error { return c.answer(http.StatusOK, c.Rules()) },
		},
		{
			method: http.MethodGet, path: "/definitions", doc: "What an administrator defined: trunks, numbers, rules, thresholds, the correlation of legs, tenants and alert rules. The ETag of the answer is its version.",
			rule: either, answer: Definitions{},
			params: []param{{name: "effective", doc: "true to add the values in use with their origin.", kind: "boolean"}},
			serve: func(c *call) error {
				effective, err := c.flag("effective", false)
				if err != nil {
					return err
				}
				out, err := c.Definitions()
				if err != nil {
					return err
				}
				if effective {
					out.Effective = admin.Effective(c.s.o.Definitions.Current())
				}
				return c.defined(out)
			},
		},
		{
			method: http.MethodPut, path: "/definitions", doc: "Replaces the definitions. If-Match has the version that was read, as its ETag. Trunks, destinations and numbers need settings.manage, the correlation of legs correlation.manage, tenants users.manage, alert rules alerts.manage, and the rest rules.manage. It leaves an audit record with the values before and after.",
			rule: either, body: definitions.Document{}, most: 2 * definitions.MaxBytes, answer: Definitions{},
			params: []param{{name: "dry_run", doc: "true to look whether they are valid and change nothing.", kind: "boolean"}},
			serve: func(c *call) error {
				dry, err := c.flag("dry_run", false)
				if err != nil {
					return err
				}
				text, ok := strings.CutPrefix(c.r.Header.Get("If-Match"), `"`)
				version, perr := strconv.ParseInt(strings.TrimSuffix(text, `"`), 10, 64)
				switch {
				case c.r.Header.Get("If-Match") == "":
					return statusError{invalid("If-Match must have the version that was read"), http.StatusPreconditionRequired}
				case !ok || perr != nil:
					return invalid("If-Match is not a version in quotation marks")
				}
				b, err := c.bytes()
				if err != nil {
					return err
				}
				next, err := definitions.Parse(b)
				if err != nil {
					return err
				}
				out, err := c.ChangeDefinitions(version, next, dry)
				if err != nil {
					return err
				}
				return c.defined(out)
			},
		},
		{
			method: http.MethodPost, path: "/definitions/confirm", doc: "Confirms the thresholds in use of a rule, of a metric or of all, so that what crosses them has the color of its severity. It leaves an audit record.",
			rule: access.Rule{Permission: access.ManageRules, Whole: true}, body: ConfirmRequest{}, answer: Definitions{},
			serve: func(c *call) error {
				var r ConfirmRequest
				if err := c.body(&r); err != nil {
					return err
				}
				out, err := c.ConfirmDefinitions(r)
				if err != nil {
					return err
				}
				return c.defined(out)
			},
		},
	}
}

func (c *call) defined(d *Definitions) error {
	c.w.Header().Set("ETag", `"`+strconv.FormatInt(d.Version, 10)+`"`)
	return c.answer(http.StatusOK, d)
}

// Definitions returns what an administrator defined.
func (c *Caller) Definitions() (*Definitions, error) {
	if c.s.o.Definitions.Unreadable() != nil {
		return nil, errcode.New(errcode.DefinitionsUnreadable)
	}
	return &Definitions{Document: *c.s.o.Definitions.Current().Document()}, nil
}

// InUse returns the definitions that calls are analyzed with. Nobody may
// change them.
func (c *Caller) InUse() *definitions.Set { return c.s.o.Definitions.Current() }

// ChangeDefinitions replaces the definitions whose version is given. Each
// section that changes needs its permission. With dry it only validates.
func (c *Caller) ChangeDefinitions(version int64, next *definitions.Document, dry bool) (*Definitions, error) {
	return c.changeDefinitions(version, next, dry, admin.ActionDefinitionsChange)
}

func (c *Caller) changeDefinitions(version int64, next *definitions.Document, dry bool, action string) (*Definitions, error) {
	store := c.s.o.Definitions
	if err := store.Check(version, next); err != nil {
		return nil, err
	}
	losing := store.Current().Document().RulesLosing(next)
	// If they change after this, Change refuses the version.
	for _, s := range definitions.Changed(store.Current().Document(), next) {
		need := access.ManageRules
		switch {
		case slices.Contains(definitions.SettingsSections, s):
			need = access.ManageSettings
		case slices.Contains(definitions.CorrelationSections, s):
			need = access.ManageCorrelation
		case slices.Contains(definitions.TenantSections, s):
			need = access.ManageUsers
		case slices.Contains(definitions.AlertSections, s):
			need = access.ManageAlerts
		}
		if m := access.Missing(c.who.Permissions, need); len(m) > 0 {
			return nil, errcode.New(errcode.APIPermissionMissing, string(m[0]))
		}
	}
	if dry {
		out := next.Clone()
		out.Format, out.Version = definitions.Format, version
		return &Definitions{Document: *out, AlertRulesLosing: losing}, nil
	}
	set, err := store.Change(version, c.who.Name, next, func(before, after *definitions.Document) error {
		return c.s.o.Admin.RecordDefinitions(c.actor(), action, before, after)
	})
	if err != nil {
		return nil, err
	}
	return &Definitions{Document: *set.Document(), AlertRulesLosing: losing}, nil
}

// ConfirmDefinitions writes the values in use as set by an administrator.
func (c *Caller) ConfirmDefinitions(r ConfirmRequest) (*Definitions, error) {
	var ruleList, metrics []int
	given := 0
	for _, x := range []bool{r.Rule != "", r.Metric != "", r.All} {
		if x {
			given++
		}
	}
	if given != 1 {
		return nil, invalid("one of rule, metric and all is needed")
	}
	switch {
	case r.All:
		for i := range definitions.Rules {
			ruleList = append(ruleList, i)
		}
		for i := range definitions.ViewMetrics {
			metrics = append(metrics, i)
		}
	case r.Rule != "":
		ruleList = []int{definitions.RuleIndex(r.Rule)}
	default:
		metrics = []int{definitions.MetricIndex(r.Metric)}
	}
	if slices.Contains(ruleList, -1) || slices.Contains(metrics, -1) {
		return nil, errcode.New(errcode.DefinitionNotFound, clip(r.Rule+r.Metric))
	}
	return c.changeDefinitions(r.Version, c.s.o.Definitions.Current().Confirm(ruleList, metrics), false, admin.ActionDefinitionsConfirm)
}

// Rules returns the rules and thresholds in use. The overrides are those of
// the trunks and of the nodes that the caller may see.
func (c *Caller) Rules() *Rules {
	set, l := c.s.o.Definitions.Current(), i18n.For(i18n.Fallback)
	a := set.Assistance()
	out := &Rules{
		Version: set.Document().Version, Profile: set.Profile(), Profiles: set.Profiles(), Assistance: AssistanceLevels{a.Default, a.Maximum, a.Suggestions},
		Rules: make([]Rule, len(definitions.Rules)), Metrics: make([]MetricRule, len(definitions.ViewMetrics)),
	}
	for i := range definitions.Rules {
		r, s, t := &definitions.Rules[i], set.Rule(i, definitions.Of{}), &rules.Texts[i]
		x := Rule{
			ID: r.ID, Version: r.Version, Name: l.T(t.Name), Description: l.T(t.What), Needs: l.T(t.Needs),
			Enabled: s.Enabled, EnabledOrigin: s.EnabledOrigin, Severity: s.Severity.Value.String(), SeverityOrigin: s.Severity.Origin,
			Parameters: make([]RuleParameter, len(r.Params)), Overrides: []RuleOverride{},
		}
		for j := range r.Params {
			p := &r.Params[j]
			x.Parameters[j] = RuleParameter{Name: p.Name, Unit: text(p.Unit), Min: p.Min, Max: p.Max, Options: append([]string{}, p.Options...), Value: p.Write(s.Params[j].Value), Origin: s.Params[j].Origin}
		}
		for _, o := range set.Document().Overrides {
			change, ok := o.Rules[r.ID]
			if !ok || o.Scope.Tenant != "" && !c.scope.SeesTenant(o.Scope.Tenant) || o.Scope.Node != "" && !c.scope.SeesNode(o.Scope.Node) || o.Scope.Trunk != "" && !c.scope.SeesTrunk(o.Scope.Trunk) {
				continue
			}
			y := RuleOverride{Tenant: text(o.Scope.Tenant), Node: text(o.Scope.Node), Trunk: text(o.Scope.Trunk), Enabled: change.Enabled, Severity: text(change.Severity), Parameters: change.Parameters}
			if y.Parameters == nil {
				y.Parameters = map[string]any{}
			}
			x.Overrides = append(x.Overrides, y)
		}
		out.Rules[i] = x
	}
	for i := range definitions.ViewMetrics {
		m, t := &definitions.ViewMetrics[i], set.Metric(i, "")
		out.Metrics[i] = MetricRule{
			Metric: m.Name, Unit: text(m.Unit), Under: m.Under, Warning: t.Warning.Value, WarningOrigin: t.Warning.Origin,
			Critical: t.Critical.Value, CriticalOrigin: t.Critical.Origin, MinimumCalls: t.MinimumCalls,
		}
	}
	return out
}
