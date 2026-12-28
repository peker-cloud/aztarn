// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package analysis

import (
	"cmp"
	"fmt"
	"runtime"
	"slices"

	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/definitions"
	callv1 "github.com/peker-cloud/aztarn/internal/proto/call/v1"
)

// Evaluator evaluates one rule on a call. It tells what it found to e, and
// knows nothing of the other rules.
type Evaluator func(c *Call, e *Evaluation)

// Results of a rule.
const (
	ResultFinding      = "finding"
	ResultNotMet       = "not_met"
	ResultNotEvaluated = "not_evaluated"
)

var results = map[string]callv1.RuleResult{
	ResultFinding:      callv1.RuleResult_RULE_RESULT_FINDING,
	ResultNotMet:       callv1.RuleResult_RULE_RESULT_NOT_MET,
	ResultNotEvaluated: callv1.RuleResult_RULE_RESULT_NOT_EVALUATED,
}

// ResultName is the name of a stored result.
func ResultName(r callv1.RuleResult) string {
	for name, v := range results {
		if v == r {
			return name
		}
	}
	return ""
}

// Outcome is what one rule gave (data-model.md, Rule outcome).
type Outcome struct {
	Rule    string
	Version int
	Result  string
	Reasons []string // only when it was not evaluated
}

// Evaluation gathers what a rule tells.
type Evaluation struct {
	call     *Call
	rule     int
	findings []writeq.Finding
	met      bool // looked at, and the condition was not there
	reasons  []string
}

// NotMet says that the condition was looked for and was not there.
func (e *Evaluation) NotMet() { e.met = true }

// Skip says why something could not be evaluated.
func (e *Evaluation) Skip(reasons ...string) { e.reasons = append(e.reasons, reasons...) }

// Settings are the values of the rule for a measurement of a node.
func (e *Evaluation) Settings(node string) definitions.Settings {
	return e.call.Settings(e.rule, node)
}

// Find adds a finding of a node. The rule gives what it measured, where and
// when; the rest comes from the settings.
func (e *Evaluation) Find(s *definitions.Settings, f writeq.Finding) {
	r := &definitions.Rules[e.rule]
	f.Rule, f.Version, f.Severity = r.ID, r.Version, s.Severity.Value
	if len(r.Params) > 0 {
		if p := &r.Params[0]; f.Threshold == nil && (p.Kind == definitions.Number || p.Kind == definitions.Count) {
			f.Threshold = &writeq.Quantity{Value: s.Params[0].Value, Unit: p.Unit}
		}
		if f.Threshold != nil && f.Threshold.Origin == "" {
			f.Threshold.Origin = origin(s.Params[0].Origin)
		}
		f.Parameters = make(map[string]any, len(r.Params))
		for i := range r.Params {
			f.Parameters[r.Params[i].Name] = r.Params[i].Write(s.Params[i].Value)
		}
	}
	e.findings = append(e.findings, f)
}

func origin(o definitions.Origin) string {
	if o.Set() {
		return writeq.OriginSet
	}
	return writeq.OriginDefault
}

// evaluate runs the rules, each one apart from the others.
func (c *Call) evaluate(o *Options) ([]Outcome, []writeq.Finding) {
	outcomes, findings := make([]Outcome, 0, len(o.Rules)), []writeq.Finding{}
	for i, run := range o.Rules {
		x := Outcome{Rule: definitions.Rules[i].ID, Version: definitions.Rules[i].Version, Result: ResultNotEvaluated}
		e := &Evaluation{call: c, rule: i}
		switch {
		case o.Only != nil && !slices.Contains(o.Only, i):
			continue
		case o.Skip != "":
			e.Skip(o.Skip)
		case !c.enabled(i):
			e.Skip(ReasonDisabled)
		default:
			if why := Protect(func() { run(c, e) }); why != "" {
				*e = Evaluation{reasons: []string{ReasonFailed}}
				if o.Failed != nil {
					o.Failed(x.Rule, why)
				}
			}
		}
		switch {
		case len(e.findings) > 0:
			x.Result = ResultFinding
			findings = append(findings, e.findings...)
		case e.met:
			x.Result = ResultNotMet
		default:
			x.Reasons = unique(e.reasons)
		}
		outcomes = append(outcomes, x)
	}
	c.suppress(findings, o)
	slices.SortStableFunc(findings, func(a, b writeq.Finding) int { return int(b.Severity - a.Severity) })
	return outcomes, findings
}

// suppress marks the findings that are suppressed. One that names no node is
// of the first one that observed the call.
func (c *Call) suppress(list []writeq.Finding, o *Options) {
	if len(o.Suppressing) == 0 {
		return
	}
	at := o.At
	if at.IsZero() {
		at = c.Rec.LastAt
	}
	for i := range list {
		f := &list[i]
		f.SuppressedBy = o.Suppressing.By(f.Rule, cmp.Or(f.Node, c.FirstNode()), text(c.Rec.Trunk), text(c.Rec.TrunkOut), at)
	}
}

// Protect runs a function and returns what stopped it, if something did. Only
// the text of an error of the runtime is given, because another one could have
// data of the call.
func Protect(run func()) (why string) {
	defer func() {
		if x := recover(); x != nil {
			why = fmt.Sprintf("%T", x)
			if err, ok := x.(runtime.Error); ok {
				why = err.Error()
			}
		}
	}()
	run()
	return ""
}

// enabled tells whether some node of the call has the rule in use.
func (c *Call) enabled(rule int) bool {
	return slices.ContainsFunc(c.nodes(), func(n string) bool { return c.Settings(rule, n).Enabled }) || c.Settings(rule, "").Enabled
}
