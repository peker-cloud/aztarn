// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/format"
)

// Texts writes alerts in a language: the same words in every notification and
// in the pages.
type Texts struct {
	l i18n.Localizer
	f *format.Format
}

// NewTexts returns those of a language.
func NewTexts(lang string) *Texts {
	return &Texts{l: i18n.For(lang), f: format.New(lang, time.UTC)}
}

// Lang is the language.
func (t *Texts) Lang() string { return t.l.Lang() }

// none is how the statistics name calls without a trunk or group.
const none = "none"

// Name is that of what is measured.
func (t *Texts) Name(metric string) string {
	if s, ok := i18n.Lookup(t.l.Lang(), "alert.value."+metric); ok {
		return s
	}
	return metric
}

// Type is the name of a type of rule.
func (t *Texts) Type(name string) string {
	if s, ok := i18n.Lookup(t.l.Lang(), "alert.type."+name); ok {
		return s
	}
	return name
}

// Quantity writes a value with its unit. MOS has two decimals.
func (t *Texts) Quantity(v float64, unit, metric string) string {
	number := func(digits int) string {
		if v == float64(int64(v)) {
			digits = 0
		}
		return t.f.Decimal(v, digits)
	}
	switch unit {
	case definitions.UnitPercent:
		return t.f.Percent(v)
	case definitions.UnitSeconds:
		if v >= 120 && v == float64(int64(v)) {
			return t.Period(time.Duration(v) * time.Second)
		}
		return number(1) + " s"
	case definitions.UnitMilliseconds:
		return number(1) + " ms"
	case "x":
		return number(1) + "×"
	}
	if metric == "mos_p50" {
		return t.f.Decimal(v, 2)
	}
	return number(1)
}

// Period writes how long something is, in the largest unit that says it well.
func (t *Texts) Period(d time.Duration) string {
	n := func(unit time.Duration) string {
		if d%unit == 0 || d >= 10*unit {
			return t.f.Number(int64(d / unit))
		}
		return t.f.Decimal(float64(d)/float64(unit), 1)
	}
	switch {
	case d >= 48*time.Hour:
		return t.l.T("alert.period.days", n(24*time.Hour))
	case d >= time.Hour:
		return t.l.T("alert.period.hours", n(time.Hour))
	case d >= time.Minute:
		return t.l.T("alert.period.minutes", n(time.Minute))
	}
	return t.l.T("alert.period.seconds", n(time.Second))
}

// Object names what an alert is about.
func (t *Texts) Object(o alerts.Object) string {
	switch {
	case o.Kind == definitions.ByTrunk && o.Name == none:
		return t.l.T("alert.object.no_trunk")
	case o.Kind == definitions.ByTrunk:
		return t.l.T("alert.object.trunk", o.Name)
	case o.Kind == definitions.ByNode:
		return t.l.T("alert.object.node", o.Name)
	case o.Kind == definitions.ByTenant:
		return t.l.T("alert.object.tenant", o.Name)
	case o.Kind == definitions.ByDestination && o.Name == none:
		return t.l.T("alert.object.no_destination")
	case o.Kind == definitions.ByDestination:
		return t.l.T("alert.object.destination", o.Name)
	case o.Kind == definitions.ByAll:
		return t.l.T("alert.object.all")
	case o.Name == alerts.ObjectMore:
		return t.l.T("alert.object.more")
	case o.Name != "":
		return o.Name
	}
	return t.l.T("alert.object.system")
}

func (t *Texts) on(o alerts.Object) string {
	switch {
	case o.Kind == definitions.ByTrunk && o.Name == none:
		return t.l.T("alert.on.no_trunk")
	case o.Kind == definitions.ByTrunk:
		return t.l.T("alert.on.trunk", o.Name)
	case o.Kind == definitions.ByNode:
		return t.l.T("alert.on.node", o.Name)
	case o.Kind == definitions.ByTenant:
		return t.l.T("alert.on.tenant", o.Name)
	case o.Kind == definitions.ByDestination && o.Name == none:
		return t.l.T("alert.on.no_destination")
	case o.Kind == definitions.ByDestination:
		return t.l.T("alert.on.destination", o.Name)
	}
	return ""
}

// Threshold writes that of an alert; empty without one.
func (t *Texts) Threshold(a *alerts.Alert) string {
	if a.Threshold == nil {
		return ""
	}
	return t.Quantity(*a.Threshold, a.Unit, t.thresholdOf(a))
}

// thresholdOf is the metric in whose terms the threshold is: none when it is
// a change.
func (t *Texts) thresholdOf(a *alerts.Alert) string {
	if a.Type == definitions.AlertMetric {
		return a.Metric
	}
	return ""
}

// Value writes the last one of an alert; empty without one.
func (t *Texts) Value(a *alerts.Alert, v *alerts.Value) string {
	if v == nil {
		return ""
	}
	return t.Quantity(v.Value, v.Unit, t.thresholdOf(a))
}

// Calls writes in how many of them a value was seen; empty when that says
// nothing.
func (t *Texts) Calls(a *alerts.Alert, v *alerts.Value) string {
	if v == nil || a.Basis != definitions.BasisEnded {
		return ""
	}
	return t.l.T("alert.text.of", t.f.Number(v.Matching), t.f.Number(v.Calls))
}

// unitOf is that of what a rule measures, before any comparison.
func unitOf(metric string, share bool) string {
	for _, v := range definitions.AlertValues {
		if v.Name == metric {
			return v.Unit
		}
	}
	if share {
		return definitions.UnitPercent
	}
	return ""
}

// Summary says an alert in one line, without numbers, Call-IDs or text of any
// message (FR-020).
func (t *Texts) Summary(a *alerts.Alert) string {
	v := a.Last
	if a.More() {
		var n float64
		if v != nil {
			n = v.Value
		}
		return t.l.T("alert.text.more", t.f.Number(int64(n)), a.RuleName)
	}
	if a.Basis == definitions.BasisState {
		out := t.state(a)
		if s := t.Threshold(a); s != "" {
			out += " (" + t.l.T("alert.text.threshold", s) + ")"
		}
		return out
	}
	var parts []string
	compared := v != nil && v.Usual != nil && v.Measured != nil
	of := func(p *float64) string { return t.Quantity(*p, unitOf(a.Metric, false), a.Metric) }
	switch {
	case a.Type == definitions.AlertNoCalls && v != nil && v.Usual != nil:
		parts = append(parts, t.l.T("alert.text.no_calls", t.f.Number(int64(*v.Usual+0.5))))
	case a.Type == definitions.AlertDestinationSpike && compared:
		parts = append(parts, t.l.T("alert.text.spike", t.f.Decimal(v.Value, 1), t.f.Number(int64(*v.Measured)), t.f.Number(int64(*v.Usual+0.5))))
	case a.Type == definitions.AlertChangeBefore && compared:
		parts = append(parts, t.l.T("alert.text.change_before", t.Name(a.Metric), t.f.Percent(v.Value), of(v.Usual), of(v.Measured)))
	case a.Type == definitions.AlertChangeWeeks && compared:
		parts = append(parts, t.l.T("alert.text.change_weeks", t.Name(a.Metric), t.f.Percent(v.Value), of(v.Usual), of(v.Measured)))
	case v != nil:
		parts = append(parts, t.Name(a.Metric)+" "+t.Value(a, v))
	default:
		parts = append(parts, t.Name(a.Metric))
	}
	if s := t.Threshold(a); s != "" {
		parts = append(parts, "("+t.l.T("alert.text.threshold", s)+")")
	}
	if s := t.on(a.Object); s != "" {
		parts = append(parts, s)
	}
	out := strings.Join(parts, " ")
	var in string
	if a.Window > 0 {
		in = t.l.T("alert.text.in", t.Period(time.Duration(a.Window)*time.Second))
	}
	if s := t.Calls(a, v); s != "" {
		out += ", " + s
		if in != "" {
			out += " " + in
		}
	} else if in != "" {
		out += " " + in
	}
	return out
}

func (t *Texts) state(a *alerts.Alert) string {
	value := "–"
	if a.Last != nil {
		value = t.Value(a, a.Last)
	}
	format, ok := i18n.Lookup(t.l.Lang(), "alert.state."+a.Type)
	if !ok {
		return a.RuleName
	}
	return strings.NewReplacer("%[1]s", a.Object.Name, "%[2]s", value).Replace(format)
}

// Test and Running are the texts of the messages without an alert.
func (t *Texts) Test() string    { return t.l.T("alert.text.test") }
func (t *Texts) Running() string { return t.l.T("alert.text.running") }

// Description is a longer text: the summary and the note of the rule.
func (t *Texts) Description(a *alerts.Alert) string {
	out := t.Summary(a)
	if a.Note != "" {
		out += "\n" + t.l.T("alert.text.note", a.Note)
	}
	return out
}
