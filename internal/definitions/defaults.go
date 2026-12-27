// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package definitions

import (
	"slices"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
)

// Profiles of the product, from the fewest findings to the most. They cannot
// be edited, so that a later version can improve them.
const (
	Conservative = "conservative"
	Standard     = "standard"
	Strict       = "strict"
)

// ProductProfiles in the order of the values in Rule and Param.
var ProductProfiles = []string{Conservative, Standard, Strict}

// Kind is what a parameter takes.
type Kind int

// Kinds. Inside the program every value is a number: the position of the
// option of a Choice, and 0 or 1 of a Flag.
const (
	Number Kind = iota
	Count
	Choice
	Flag
)

// Param is a parameter of a rule.
type Param struct {
	Name     string
	Kind     Kind
	Unit     string
	Min, Max float64
	Options  []string
	// Default has the value of each profile of the product.
	Default [3]float64
}

// Rule is an entry of the catalog (contracts/rules.md). The first parameter
// is the threshold.
type Rule struct {
	ID       string
	Version  int
	Severity [3]writeq.Severity
	Params   []Param
}

// MaxParams is the most parameters that a rule has.
const MaxParams = 3

// Units of parameters and measured values.
const (
	UnitSeconds      = "s"
	UnitMilliseconds = "ms"
	UnitPercent      = "%"
)

// Sources of a measurement, in the order of the parameter "source".
var Sources = []string{"network", "endpoint", "either"}

const either = 2

const (
	info     = writeq.SeverityInfo
	notice   = writeq.SeverityNotice
	warning  = writeq.SeverityWarning
	critical = writeq.SeverityCritical
)

func seconds(name string, low, high, a, b, c float64) Param {
	return Param{Name: name, Unit: UnitSeconds, Min: low, Max: high, Default: [3]float64{a, b, c}}
}

func number(name, unit string, low, high, a, b, c float64) Param {
	return Param{Name: name, Unit: unit, Min: low, Max: high, Default: [3]float64{a, b, c}}
}

func count(name string, high, a, b, c float64) Param {
	return Param{Name: name, Kind: Count, Min: 1, Max: high, Default: [3]float64{a, b, c}}
}

func source() Param {
	return Param{Name: "source", Kind: Choice, Options: Sources, Max: float64(len(Sources) - 1), Default: [3]float64{either, either, either}}
}

func silence() Param { return seconds("min_duration_vad", 1, 600, 30, 30, 30) }

func packets() Param { return count("min_packets", 100_000, 250, 250, 250) }

// Rules is the catalog, in the order in which findings are shown.
var Rules = []Rule{
	{"media.one-way", 1, [3]writeq.Severity{warning, warning, warning}, []Param{seconds("min_duration", 1, 600, 10, 10, 5), silence()}},
	{"media.none", 1, [3]writeq.Severity{warning, warning, warning}, []Param{seconds("min_duration", 1, 600, 10, 10, 5), silence()}},
	{"media.loss", 1, [3]writeq.Severity{info, warning, warning}, []Param{number("max_loss_pct", UnitPercent, 0.01, 100, 3, 3, 1), source(), packets()}},
	{"media.jitter", 1, [3]writeq.Severity{info, notice, warning}, []Param{number("max_jitter_ms", UnitMilliseconds, 1, 1000, 30, 30, 20), source(), packets()}},
	{"media.mos", 1, [3]writeq.Severity{info, warning, warning}, []Param{number("min_mos", "", 1, 5, 3.6, 3.6, 4), source()}},
	{"media.early-missing", 1, [3]writeq.Severity{info, notice, notice}, []Param{seconds("min_duration", 0.5, 60, 2, 2, 2)}},
	{"sdp.address-mismatch", 1, [3]writeq.Severity{info, notice, notice}, []Param{{Name: "contact", Kind: Flag, Max: 1}}},
	{"sdp.negotiation-failure", 1, [3]writeq.Severity{notice, notice, warning}, nil},
	{"sip.ack-timeout", 1, [3]writeq.Severity{warning, warning, warning}, []Param{count("min_count", 100, 3, 3, 2)}},
	{"sip.retransmissions", 1, [3]writeq.Severity{info, notice, notice}, []Param{count("min_count", 100, 4, 3, 2)}},
	{"sip.auth-loop", 1, [3]writeq.Severity{info, notice, warning}, []Param{count("min_count", 100, 4, 3, 3)}},
	{"session.srd", 1, [3]writeq.Severity{info, notice, warning}, []Param{seconds("max_srd", 0.1, 120, 8, 8, 5)}},
	{"clock.offset-applied", 1, [3]writeq.Severity{info, info, info}, []Param{number("max_offset_ms", UnitMilliseconds, 1, 60_000, 50, 50, 50)}},
}

// RuleIndex is the position of a rule in Rules, or -1.
func RuleIndex(id string) int {
	return slices.IndexFunc(Rules, func(r Rule) bool { return r.ID == id })
}

// ParamIndex is the position of a parameter, or -1.
func (r *Rule) ParamIndex(name string) int {
	return slices.IndexFunc(r.Params, func(p Param) bool { return p.Name == name })
}

// Metric is a measurement of the quality views.
type Metric struct {
	Name     string
	Unit     string
	Min, Max float64
	// Under: a value under a threshold crosses it. Otherwise one over it.
	Under bool
	// First and Second are the default thresholds; nil for those whose usual
	// value depends on the business.
	First, Second *float64
}

// MinimumCalls of a cell, below which it is not compared with a threshold.
const MinimumCalls = 20

func at(v float64) *float64 { return &v }

// ViewMetrics is the list of the metrics of the views.
var ViewMetrics = []Metric{
	{"ner", UnitPercent, 0, 100, true, at(90), at(80)},
	{"asr", UnitPercent, 0, 100, true, nil, nil},
	{"ser", UnitPercent, 0, 100, true, nil, nil},
	{"seer", UnitPercent, 0, 100, true, nil, nil},
	{"ineffective", UnitPercent, 0, 100, false, nil, nil},
	{"attempts", "", 0, 1e9, false, nil, nil},
	{"acd", UnitSeconds, 0, 86_400, true, nil, nil},
	{"srd_p95", UnitSeconds, 0, 600, false, at(8), at(11)},
	{"one_way", UnitPercent, 0, 100, false, at(1), at(3)},
	{"no_media", UnitPercent, 0, 100, false, at(1), at(3)},
	{"loss", UnitPercent, 0, 100, false, at(3), at(5)},
	{"jitter_p95", UnitMilliseconds, 0, 10_000, false, at(30), at(50)},
	{"mos_p50", "", 1, 5, true, at(3.6), at(3.1)},
}

// MetricIndex is the position of a metric in ViewMetrics, or -1.
func MetricIndex(name string) int {
	return slices.IndexFunc(ViewMetrics, func(m Metric) bool { return m.Name == name })
}
