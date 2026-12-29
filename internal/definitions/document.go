// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"time"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Format of the document that this program writes.
const Format = 1

// Document is what an administrator defined (data-model.md Definitions). A
// value that nobody set or confirmed is absent.
type Document struct {
	Format    int        `json:"format"`
	Version   int64      `json:"version"`
	ChangedAt *time.Time `json:"changed_at,omitempty"`
	ChangedBy string     `json:"changed_by,omitempty"`

	Trunks       []Trunk               `json:"trunks,omitempty"`
	Destinations []Destination         `json:"destinations,omitempty"`
	Numbers      []NumberRule          `json:"numbers,omitempty"`
	Profile      string                `json:"profile,omitempty"`
	Profiles     []Profile             `json:"profiles,omitempty"`
	Rules        map[string]RuleChange `json:"rules,omitempty"`
	Overrides    []Override            `json:"overrides,omitempty"`
	Metrics      Metrics               `json:"metrics,omitzero"`
	Assistance   Assistance            `json:"assistance,omitzero"`
	Correlation  Correlation           `json:"correlation,omitzero"`
	Tenants      []Tenant              `json:"tenants,omitempty"`
	Alerts       Alerts                `json:"alerts,omitzero"`
}

// Trunk is a carrier or customer connection, known by its addresses.
type Trunk struct {
	Name               string       `json:"name"`
	Label              string       `json:"label,omitempty"`
	Priority           *int         `json:"priority,omitempty"`
	Enabled            *bool        `json:"enabled,omitempty"`
	Matches            []Match      `json:"matches"`
	Numbers            []NumberRule `json:"numbers,omitempty"`
	EarlyMediaExpected bool         `json:"early_media_expected,omitempty"`
}

// Match is one way to know a trunk; every part that is present must agree.
type Match struct {
	Network string       `json:"network"`
	Ports   []string     `json:"ports,omitempty"`
	Nodes   []string     `json:"nodes,omitempty"`
	Header  *HeaderMatch `json:"header,omitempty"`
}

// HeaderMatch looks at a header of the INVITE, for the exact value or for
// how it begins.
type HeaderMatch struct {
	Name   string `json:"name"`
	Equals string `json:"equals,omitempty"`
	Prefix string `json:"prefix,omitempty"`
}

// NumberRule writes the digits of a number in another form.
type NumberRule struct {
	Side      string `json:"side"`
	Prefix    string `json:"prefix,omitempty"`
	MinLength int    `json:"min_length,omitempty"`
	MaxLength int    `json:"max_length,omitempty"`
	Remove    int    `json:"remove,omitempty"`
	Add       string `json:"add,omitempty"`
}

// Sides of a NumberRule.
const (
	SideCaller = "caller"
	SideCallee = "callee"
	SideBoth   = "both"
)

// Destination groups called numbers by how they begin.
type Destination struct {
	Name     string   `json:"name"`
	Prefixes []string `json:"prefixes"`
}

// RuleChange is what differs from the values below it, or was confirmed.
// A parameter is a number, a text or a bool, as its Param says.
type RuleChange struct {
	Enabled    *bool          `json:"enabled,omitempty"`
	Severity   string         `json:"severity,omitempty"`
	Parameters map[string]any `json:"parameters,omitempty"`
}

// Profile is one that an administrator cloned.
type Profile struct {
	Name  string                `json:"name"`
	Base  string                `json:"base"`
	Rules map[string]RuleChange `json:"rules,omitempty"`
}

// Scope is a tenant, a node or a trunk.
type Scope struct {
	Tenant string `json:"tenant,omitempty"` // only of an Override
	Node   string `json:"node,omitempty"`
	Trunk  string `json:"trunk,omitempty"`
}

// Override changes rules for a scope.
type Override struct {
	Scope Scope                 `json:"scope"`
	Rules map[string]RuleChange `json:"rules"`
}

// Metrics are the thresholds of the views, by metric.
type Metrics struct {
	All    map[string]MetricChange            `json:"all,omitempty"`
	Trunks map[string]map[string]MetricChange `json:"trunks,omitempty"`
}

// MetricChange has the thresholds that were set or confirmed.
type MetricChange struct {
	Warning      *float64 `json:"warning,omitempty"`
	Critical     *float64 `json:"critical,omitempty"`
	MinimumCalls *int     `json:"minimum_calls,omitempty"`
}

// Assistance is how much the screens say beside the measurements.
type Assistance struct {
	Default     string `json:"default,omitempty"`
	Maximum     string `json:"maximum,omitempty"`
	Suggestions *bool  `json:"suggestions,omitempty"`
}

// Levels of assistance, from least to most.
var Levels = []string{LevelOff, LevelMetrics, LevelFindings, LevelSuggestions}

// The levels.
const (
	LevelOff         = "off"
	LevelMetrics     = "metrics"
	LevelFindings    = "findings"
	LevelSuggestions = "suggestions"
)

// Section is a part of the document that is changed with one permission.
type Section string

// Sections that need settings.manage, those that need rules.manage, those that
// need correlation.manage, those that need users.manage, because they say who
// sees which calls, and those that need alerts.manage.
var (
	SettingsSections    = []Section{"trunks", "destinations", "numbers"}
	RulesSections       = []Section{"profile", "profiles", "rules", "overrides", "metrics", "assistance"}
	CorrelationSections = []Section{"correlation"}
	TenantSections      = []Section{"tenants"}
	AlertSections       = []Section{"alerts"}
)

func (d *Document) sections() map[Section]any {
	return map[Section]any{
		"trunks": d.Trunks, "destinations": d.Destinations, "numbers": d.Numbers, "profile": d.Profile, "profiles": d.Profiles,
		"rules": d.Rules, "overrides": d.Overrides, "metrics": d.Metrics, "assistance": d.Assistance, "correlation": d.Correlation, "tenants": withoutSince(d.Tenants),
		"alerts": d.Alerts,
	}
}

// Changed lists the sections in which two documents differ, in the order of
// the document.
func Changed(a, b *Document) (out []Section) {
	// As they are written: an empty list is the same as none.
	x, y := a.Clone().sections(), b.Clone().sections()
	for _, list := range [][]Section{SettingsSections, RulesSections, CorrelationSections, TenantSections, AlertSections} {
		for _, s := range list {
			if !reflect.DeepEqual(x[s], y[s]) {
				out = append(out, s)
			}
		}
	}
	return out
}

// Empty tells that an administrator defined nothing.
func (d *Document) Empty() bool { return len(Changed(d, &Document{})) == 0 }

// Clone returns a copy that shares nothing.
func (d *Document) Clone() *Document {
	b, err := json.Marshal(d)
	out := &Document{}
	if err == nil {
		err = json.Unmarshal(b, out)
	}
	if err != nil {
		panic(err) // the document only has values that JSON has
	}
	return out
}

// Parse reads a document and validates it. A field with another name is an
// error, so that a typing mistake is not taken for a value that was set.
func Parse(b []byte) (*Document, error) {
	if len(b) > MaxBytes {
		return nil, tooLarge().Err()
	}
	d := &Document{}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	err := dec.Decode(d)
	if err == nil {
		if _, more := dec.Token(); more != io.EOF {
			err = errors.New("more than one document")
		}
	}
	if err != nil {
		path := ""
		var typ *json.UnmarshalTypeError
		if errors.As(err, &typ) {
			path = typ.Field
		}
		return nil, Errors{{Path: path, Key: i18n.Key("definitions.error.json"), Args: []any{err.Error()}}}.Err()
	}
	if err := Validate(d); err != nil {
		return nil, err
	}
	return d, nil
}
