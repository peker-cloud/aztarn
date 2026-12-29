// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package query

import (
	"cmp"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Type is the type of a field's values.
type Type string

// Field types.
const (
	TypeNumber   Type = "number"
	TypeText     Type = "text"
	TypeAddress  Type = "address"
	TypeInteger  Type = "integer"
	TypeDecimal  Type = "decimal"
	TypeDuration Type = "duration"
	TypeEnum     Type = "enum"
	TypeTime     Type = "time"
)

// Operator compares a field with a value.
type Operator string

// Operators.
const (
	OpNone         Operator = "none"   // the value is absent
	OpExists       Operator = "exists" // the header is present
	OpEqual        Operator = "equal"
	OpPrefix       Operator = "prefix"
	OpSuffix       Operator = "suffix"
	OpContains     Operator = "contains"
	OpBlock        Operator = "block" // of addresses
	OpGreater      Operator = "greater"
	OpGreaterEqual Operator = "greater_equal"
	OpLess         Operator = "less"
	OpLessEqual    Operator = "less_equal"
	OpRange        Operator = "range"
)

// Place is what a query runs on.
type Place string

// Places.
const (
	Calls        Place = "calls" // stored calls
	Live         Place = "live"
	Transactions Place = "transactions" // traffic outside calls
	DeepSearch   Place = "deep_search"
)

// Field is an entry of the catalog (data-model.md Field). Fields are never
// removed or given another meaning within one version of the API.
type Field struct {
	Name        string     `json:"name"`
	Aliases     []string   `json:"aliases"`
	Type        Type       `json:"type"`
	Operators   []Operator `json:"operators"`
	Values      []string   `json:"values"`   // of an enum; empty for the others
	Where       []Place    `json:"where"`    // the places in which it works
	Indexed     bool       `json:"indexed"`  // an index of the stored calls answers it alone
	Measured    bool       `json:"measured"` // this version measures it
	Unit        string     `json:"unit"`
	Description string     `json:"-"` // catalog key

	exact bool // letter case counts
	name  bool // a name of the definitions, which are in lower case and compared exactly
}

// In tells whether the field works in a place.
func (f *Field) In(p Place) bool { return slices.Contains(f.Where, p) }

// Severities are the values of severity, in rising order. Their stored
// numbers count from 1.
var Severities = []string{"info", "notice", "warning", "critical"}

var (
	textOps   = []Operator{OpEqual, OpPrefix, OpSuffix, OpContains, OpNone}
	numberOps = []Operator{OpEqual, OpGreater, OpGreaterEqual, OpLess, OpLessEqual, OpRange, OpNone}
	blockOps  = []Operator{OpEqual, OpBlock, OpNone}
	equalOps  = []Operator{OpEqual, OpNone}

	everywhere = []Place{Calls, Live, Transactions, DeepSearch}
	ofCalls    = []Place{Calls, Live, DeepSearch}
	stored     = []Place{Calls, DeepSearch}
)

// fields is the catalog of contracts/query-language.md. Those of 008 are
// defined and not measured yet.
var fields = []Field{
	{Name: "from", Type: TypeNumber, Operators: textOps, Where: everywhere, Indexed: true, Measured: true, Description: i18n.Key("query.field.from")},
	{Name: "to", Type: TypeNumber, Operators: textOps, Where: everywhere, Indexed: true, Measured: true, Description: i18n.Key("query.field.to")},
	{Name: "number", Type: TypeNumber, Operators: textOps, Where: everywhere, Indexed: true, Measured: true, Description: i18n.Key("query.field.number")},
	{Name: "from.raw", Type: TypeText, Operators: textOps, Where: everywhere, Measured: true, Description: i18n.Key("query.field.from_raw"), exact: true},
	{Name: "to.raw", Type: TypeText, Operators: textOps, Where: everywhere, Measured: true, Description: i18n.Key("query.field.to_raw"), exact: true},
	{Name: "callid", Type: TypeText, Operators: textOps, Where: ofCalls, Indexed: true, Measured: true, Description: i18n.Key("query.field.callid"), exact: true},
	{Name: "src", Type: TypeAddress, Operators: blockOps, Where: everywhere, Indexed: true, Measured: true, Description: i18n.Key("query.field.src")},
	{Name: "dst", Type: TypeAddress, Operators: blockOps, Where: everywhere, Indexed: true, Measured: true, Description: i18n.Key("query.field.dst")},
	{Name: "ip", Type: TypeAddress, Operators: blockOps, Where: everywhere, Indexed: true, Measured: true, Description: i18n.Key("query.field.ip")},
	{Name: "port", Type: TypeInteger, Operators: numberOps, Where: everywhere, Measured: true, Description: i18n.Key("query.field.port")},
	{Name: "node", Type: TypeText, Operators: textOps, Where: everywhere, Measured: true, Description: i18n.Key("query.field.node")},
	{Name: "node.first", Type: TypeText, Operators: textOps, Where: stored, Measured: true, Description: i18n.Key("query.field.node_first")},
	{Name: "code", Type: TypeInteger, Operators: numberOps, Where: []Place{Calls, Transactions, DeepSearch}, Indexed: true, Measured: true, Description: i18n.Key("query.field.code")},
	{
		Name: "method", Type: TypeEnum, Operators: equalOps, Where: []Place{Transactions}, Measured: true, Description: i18n.Key("query.field.method"),
		Values: []string{"ACK", "BYE", "CANCEL", "INFO", "INVITE", "MESSAGE", "NOTIFY", "OPTIONS", "PRACK", "PUBLISH", "REFER", "REGISTER", "SUBSCRIBE", "UPDATE"},
	},
	{Name: "ua", Type: TypeText, Operators: []Operator{OpContains, OpPrefix, OpSuffix, OpNone}, Where: stored, Measured: true, Description: i18n.Key("query.field.ua")},
	{Name: "codec", Type: TypeText, Operators: textOps, Where: stored, Measured: true, Description: i18n.Key("query.field.codec")},
	{Name: "duration", Type: TypeDuration, Operators: numberOps, Where: stored, Measured: true, Unit: "s", Description: i18n.Key("query.field.duration")},
	{Name: "ended", Type: TypeTime, Operators: numberOps, Where: stored, Measured: true, Description: i18n.Key("query.field.ended")},
	{Name: "srd", Aliases: []string{"pdd"}, Type: TypeDuration, Operators: numberOps, Where: stored, Measured: true, Unit: "s", Description: i18n.Key("query.field.srd")},
	{Name: "release", Type: TypeEnum, Operators: equalOps, Where: stored, Measured: true, Description: i18n.Key("query.field.release"), Values: []string{"caller", "callee", "network"}},
	{Name: "loss", Type: TypeDecimal, Operators: numberOps, Where: stored, Measured: true, Unit: "%", Description: i18n.Key("query.field.loss")},
	{Name: "jitter", Type: TypeDuration, Operators: numberOps, Where: stored, Measured: true, Unit: "s", Description: i18n.Key("query.field.jitter")},
	{Name: "partial", Type: TypeEnum, Operators: equalOps, Where: ofCalls, Measured: true, Description: i18n.Key("query.field.partial"), Values: []string{"yes", "no"}},
	{Name: "state", Type: TypeEnum, Operators: equalOps, Where: []Place{Live}, Measured: true, Description: i18n.Key("query.field.state"), Values: []string{"trying", "early", "confirmed", "terminating", "failed"}},
	{Name: "trunk", Type: TypeText, Operators: textOps, Where: ofCalls, Indexed: true, Measured: true, Description: i18n.Key("query.field.trunk"), exact: true, name: true},
	{Name: "trunk.in", Type: TypeText, Operators: textOps, Where: ofCalls, Indexed: true, Measured: true, Description: i18n.Key("query.field.trunk_in"), exact: true, name: true},
	{Name: "trunk.out", Type: TypeText, Operators: textOps, Where: ofCalls, Indexed: true, Measured: true, Description: i18n.Key("query.field.trunk_out"), exact: true, name: true},
	{Name: "destination", Type: TypeText, Operators: textOps, Where: stored, Measured: true, Description: i18n.Key("query.field.destination"), exact: true, name: true},
	{Name: "media", Type: TypeEnum, Operators: equalOps, Where: stored, Measured: true, Description: i18n.Key("query.field.media"), Values: []string{"both", "one_way", "no_media"}},
	{Name: "mos", Type: TypeDecimal, Operators: numberOps, Where: stored, Measured: true, Description: i18n.Key("query.field.mos")},
	{Name: "finding", Type: TypeText, Operators: textOps, Where: ofCalls, Measured: true, Description: i18n.Key("query.field.finding")},
	{Name: "severity", Type: TypeEnum, Operators: equalOps, Where: ofCalls, Measured: true, Description: i18n.Key("query.field.severity"), Values: Severities},
	{Name: "group", Type: TypeText, Operators: []Operator{OpEqual}, Where: ofCalls, Indexed: true, Measured: true, Description: i18n.Key("query.field.group")},
	{Name: "tenant", Type: TypeText, Operators: textOps, Where: ofCalls, Indexed: true, Measured: true, Description: i18n.Key("query.field.tenant"), exact: true, name: true},
	{Name: "header", Type: TypeText, Operators: []Operator{OpExists, OpContains}, Where: []Place{DeepSearch}, Measured: true, Description: i18n.Key("query.field.header")},
}

var byName = func() map[string]*Field {
	m := map[string]*Field{}
	for i := range fields {
		f := &fields[i]
		// An answer has empty lists, not null.
		f.Aliases, f.Values = append([]string{}, f.Aliases...), append([]string{}, f.Values...)
		m[f.Name] = f
		for _, a := range f.Aliases {
			m[a] = f
		}
	}
	return m
}()

// Fields returns the catalog. The caller must not change it.
func Fields() []Field { return fields }

// Lookup finds a field by its name or an alias, in any letter case.
func Lookup(name string) *Field { return byName[lower(name)] }

// names lists the fields that work in p.
func names(p Place) []string {
	var out []string
	for i := range fields {
		if fields[i].In(p) {
			out = append(out, fields[i].Name)
		}
	}
	return out
}

// nearest returns up to three names of p like the one that was written, or
// every name when none is.
func nearest(name string, p Place) []string {
	type match struct {
		name string
		d    int
	}
	var near []match
	name = lower(name)
	for _, n := range names(p) {
		d := distance(name, n)
		if strings.HasPrefix(n, name) || strings.HasPrefix(name, n) {
			d = min(d, 1)
		}
		if d <= 2 && d < len(n) {
			near = append(near, match{n, d})
		}
	}
	if len(near) == 0 {
		return names(p)
	}
	slices.SortStableFunc(near, func(a, b match) int { return cmp.Compare(a.d, b.d) })
	var out []string
	for _, m := range near[:min(3, len(near))] {
		out = append(out, m.name)
	}
	return out
}

// distance counts the letters to add, remove or replace between two names.
func distance(a, b string) int {
	if len(a) > 32 {
		return len(a)
	}
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diagonal := row[0]
		row[0] = i + 1
		for j := range len(b) {
			d := diagonal
			if a[i] != b[j] {
				d++
			}
			diagonal = row[j+1]
			row[j+1] = min(d, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(b)]
}
