// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"slices"
	"strconv"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// Where a value comes from, in the order in which they win: each one over
// those before it, for each value and not for the whole rule.
const (
	FromProduct      = "default" // also a profile of the product
	FromProfile      = "profile" // one that was cloned
	FromInstallation = "installation"
	FromTenant       = "tenant" // that of the incoming trunk, then the other one
	FromNode         = "node"
	FromTrunk        = "trunk" // the incoming one, then the outgoing one
)

// Origin says where a value comes from.
type Origin struct {
	Kind string `json:"kind"`           // `default`, `profile` (one that was cloned), `installation`, `tenant`, `node` or `trunk`; a value of `default` was not set or confirmed
	Name string `json:"name,omitempty"` // of the profile, tenant, node or trunk
}

// Set tells whether an administrator set or confirmed the value. Only then
// it gives color.
func (o Origin) Set() bool { return o.Kind != FromProduct }

// Severity with its origin.
type Severity struct {
	Value  writeq.Severity
	Origin Origin
}

// Value of a parameter, as a number (Param).
type Value struct {
	Value  float64
	Origin Origin
}

// Settings are the values of a rule for one call.
type Settings struct {
	Enabled       bool
	EnabledOrigin Origin
	Severity      Severity
	Params        [MaxParams]Value // in the order of Rule.Params
}

// Set is a document that is in use. It never changes.
type Set struct {
	doc     *Document
	profile string
	base    []Settings // of each rule, without a tenant, node or trunk
	nodes   map[string][]change
	trunks  map[string][]change
	owners  map[string][]change // by tenant
	tenants tenants
}

// change is a RuleChange that needs no look at names.
type change struct {
	from     Origin
	rule     int
	enabled  *bool
	severity writeq.Severity
	params   []Value // in the order of Rule.Params
	has      [MaxParams]bool
}

// Compile prepares a valid document. The Set keeps it: nobody may change it
// afterwards.
func Compile(d *Document) *Set {
	s := &Set{doc: d, nodes: map[string][]change{}, trunks: map[string][]change{}, owners: map[string][]change{}, tenants: compileTenants(d.Tenants)}
	for i := range d.Overrides {
		o := &d.Overrides[i]
		switch {
		case o.Scope.Tenant != "":
			s.owners[o.Scope.Tenant] = compile(o.Rules, Origin{FromTenant, o.Scope.Tenant})
		case o.Scope.Node != "":
			s.nodes[o.Scope.Node] = compile(o.Rules, Origin{FromNode, o.Scope.Node})
		default:
			s.trunks[o.Scope.Trunk] = compile(o.Rules, Origin{FromTrunk, o.Scope.Trunk})
		}
	}
	s.use(d.Profile)
	return s
}

// WithProfile is the same Set with another profile, and false without one of
// that name.
func (s *Set) WithProfile(name string) (*Set, bool) {
	if !slices.Contains(s.Profiles(), name) {
		return nil, false
	}
	out := *s
	out.use(name)
	return &out, true
}

// Profiles are the names of all: those of the product, then those that were
// cloned.
func (s *Set) Profiles() []string {
	out := slices.Clone(ProductProfiles)
	for i := range s.doc.Profiles {
		out = append(out, s.doc.Profiles[i].Name)
	}
	return out
}

func (s *Set) use(name string) {
	if name == "" {
		name = Conservative
	}
	s.profile = name
	base, own := name, map[string]RuleChange(nil)
	if i := slices.IndexFunc(s.doc.Profiles, func(p Profile) bool { return p.Name == name }); i >= 0 {
		base, own = s.doc.Profiles[i].Base, s.doc.Profiles[i].Rules
	}
	n := max(slices.Index(ProductProfiles, base), 0)
	from := Origin{FromProduct, ProductProfiles[n]}
	s.base = make([]Settings, len(Rules))
	for i := range Rules {
		x := &s.base[i]
		x.Enabled, x.EnabledOrigin, x.Severity = true, from, Severity{Rules[i].Severity[n], from}
		for j := range Rules[i].Params {
			x.Params[j] = Value{Rules[i].Params[j].Default[n], from}
		}
	}
	for _, list := range [][]change{compile(own, Origin{FromProfile, name}), compile(s.doc.Rules, Origin{Kind: FromInstallation})} {
		for i := range list {
			list[i].apply(&s.base[list[i].rule])
		}
	}
}

func compile(rules map[string]RuleChange, from Origin) (out []change) {
	for i := range Rules {
		c, ok := rules[Rules[i].ID]
		if !ok {
			continue
		}
		x := change{rule: i, enabled: c.Enabled, params: make([]Value, len(Rules[i].Params))}
		x.severity, _ = writeq.ParseSeverity(c.Severity)
		x.origin(from)
		for name, v := range c.Parameters {
			if j := Rules[i].ParamIndex(name); j >= 0 {
				x.params[j].Value, x.has[j] = Rules[i].Params[j].Read(v)
			}
		}
		out = append(out, x)
	}
	return out
}

func (c *change) origin(from Origin) {
	c.from = from
	for i := range c.params {
		c.params[i].Origin = from
	}
}

func (c *change) apply(to *Settings) {
	if c.enabled != nil {
		to.Enabled, to.EnabledOrigin = *c.enabled, c.from
	}
	if c.severity != 0 {
		to.Severity = Severity{c.severity, c.from}
	}
	for i := range c.params {
		if c.has[i] {
			to.Params[i] = c.params[i]
		}
	}
}

// Of is what a rule is evaluated for: the tenants and trunks of the call, and
// the node of the measurement; empty where there is none.
type Of struct {
	Tenant, TenantOut string
	Node              string
	Trunk, TrunkOut   string
}

// Rule returns the values of a rule (its position in Rules).
func (s *Set) Rule(rule int, of Of) Settings {
	x := s.base[rule]
	for _, list := range [...][]change{s.owners[of.Tenant], s.owners[of.TenantOut], s.nodes[of.Node], s.trunks[of.Trunk], s.trunks[of.TrunkOut]} {
		for i := range list {
			if list[i].rule == rule {
				list[i].apply(&x)
			}
		}
	}
	return x
}

// Document returns the document. It must not be changed.
func (s *Set) Document() *Document { return s.doc }

// Profile is the name of the profile in use.
func (s *Set) Profile() string { return s.profile }

// Ref names the profile and the version, for the calls that were analyzed
// with them.
func (s *Set) Ref() string { return s.profile + "@" + strconv.FormatInt(s.doc.Version, 10) }

// Threshold of a view.
type Threshold struct {
	Value  *float64 // nil: none
	Origin Origin
}

// Thresholds of a metric.
type Thresholds struct {
	Warning, Critical Threshold
	MinimumCalls      int
}

// Metric returns the thresholds of a metric (its position in ViewMetrics)
// for a trunk, or for all with an empty name.
func (s *Set) Metric(metric int, trunk string) Thresholds {
	m, product := &ViewMetrics[metric], Origin{Kind: FromProduct}
	out := Thresholds{Threshold{m.First, product}, Threshold{m.Second, product}, MinimumCalls}
	put := func(c MetricChange, from Origin) {
		if c.Warning != nil {
			out.Warning = Threshold{c.Warning, from}
		}
		if c.Critical != nil {
			out.Critical = Threshold{c.Critical, from}
		}
		if c.MinimumCalls != nil {
			out.MinimumCalls = *c.MinimumCalls
		}
	}
	put(s.doc.Metrics.All[m.Name], Origin{Kind: FromInstallation})
	put(s.doc.Metrics.Trunks[trunk][m.Name], Origin{FromTrunk, trunk})
	return out
}

// AssistanceInUse has every value of Assistance.
type AssistanceInUse struct {
	Default, Maximum string
	Suggestions      bool
}

// Assistance returns the levels, with the defaults of the product where
// nobody chose.
func (s *Set) Assistance() AssistanceInUse {
	a := &s.doc.Assistance
	out := AssistanceInUse{Default: a.Default, Maximum: a.Maximum, Suggestions: a.Suggestions == nil || *a.Suggestions}
	if out.Maximum == "" {
		out.Maximum = LevelSuggestions
	}
	if out.Default == "" {
		out.Default = LevelFindings
		if slices.Index(Levels, out.Maximum) < slices.Index(Levels, out.Default) {
			out.Default = out.Maximum
		}
	}
	return out
}

// Allowed are the levels that a person can choose.
func (a AssistanceInUse) Allowed() []string {
	most := slices.Index(Levels, a.Maximum)
	if !a.Suggestions {
		most = min(most, slices.Index(Levels, LevelFindings))
	}
	return Levels[:most+1]
}

// Level is what a person who chose a level sees: that one, or the nearest
// that is allowed now. Without a choice it is the default.
func (a AssistanceInUse) Level(chosen string) string {
	i := slices.Index(Levels, chosen)
	if i < 0 {
		i = slices.Index(Levels, a.Default)
	}
	return Levels[min(i, len(a.Allowed())-1)]
}

// Confirm returns a copy of the document where the values in use of these
// rules and metrics are written, so that they count as set.
func (s *Set) Confirm(rules, metrics []int) *Document {
	d := s.doc.Clone()
	for _, i := range rules {
		c, x := d.Rules[Rules[i].ID], &s.base[i]
		if d.Rules == nil {
			d.Rules = map[string]RuleChange{}
		}
		c.Severity = x.Severity.Value.String()
		for j := range Rules[i].Params {
			if c.Parameters == nil {
				c.Parameters = map[string]any{}
			}
			p := &Rules[i].Params[j]
			c.Parameters[p.Name] = p.Write(x.Params[j].Value)
		}
		d.Rules[Rules[i].ID] = c
	}
	for _, i := range metrics {
		x := s.Metric(i, "")
		if x.Warning.Value == nil && x.Critical.Value == nil {
			continue // there is nothing to confirm
		}
		if d.Metrics.All == nil {
			d.Metrics.All = map[string]MetricChange{}
		}
		c := d.Metrics.All[ViewMetrics[i].Name]
		c.Warning, c.Critical = x.Warning.Value, x.Critical.Value
		d.Metrics.All[ViewMetrics[i].Name] = c
	}
	return d
}
