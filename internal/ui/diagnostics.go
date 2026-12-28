// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The diagnostics panel of a call: what the rules found, with what it is
// based on, what they evaluated without finding it, and what they could not
// evaluate (006 FR-011 to FR-014, FR-025).

var severityNames = map[string]string{
	"critical": i18n.Key("ui.severity.critical"), "warning": i18n.Key("ui.severity.warning"), "notice": i18n.Key("ui.severity.notice"), "info": i18n.Key("ui.severity.info"),
}

// severityName writes a severity; one of a newer version as it is.
func severityName(s string) html.Text {
	if key, ok := severityNames[s]; ok {
		return html.T(key)
	}
	return html.Data(s)
}

// ruleName is the name of a rule; of one that this version does not have,
// its ID.
func ruleName(id string) html.Text {
	if i := definitions.RuleIndex(id); i >= 0 {
		return html.T(rules.Texts[i].Name)
	}
	return html.Data(id)
}

func (q *request) diagnostics(c *api.Opened, a *api.Analysis) html.Node {
	if !q.shows(definitions.LevelFindings) {
		return html.Group()
	}
	head := []html.Part{html.H2(html.ID("diagnostics-title"), html.T("ui.diagnostics"))}
	if a.Analyzed {
		head = append(head, q.usedProfile(a))
	}
	if c.DetailState == string(storage.StateFound) && c.State != search.CallLive {
		head = append(head, q.evaluateAgain(c, deref(a.Profile)))
	}
	parts := []html.Part{html.Class("card"), html.ID("diagnostics"), html.Header(head...)}
	if !a.Analyzed {
		if c.State == search.CallLive {
			list := q.listed(a)
			return html.Div(append(parts,
				html.P(html.Class("body secondary"), html.ID("live-rules"), html.T("ui.diagnostics.live")),
				html.P(html.Class("body"), html.ID("none-so-far"), html.If(len(list) > 0, html.Hidden), html.T("ui.diagnostics.none.so_far")),
				html.Ol(html.Class("findings"), html.ID("findings"), html.If(len(list) == 0, html.Hidden), html.Each(list, func(f shownFinding) html.Node { return findingItem(&f) })),
			)...)
		}
		return html.Div(append(parts, html.P(html.Class("body secondary"), html.T("ui.diagnostics.not_analyzed")))...)
	}
	if a.LateMessages > 0 {
		parts = append(parts, html.P(html.Class("body secondary"), html.ID("late-messages"), html.T("ui.diagnostics.late", q.format.Number(int64(a.LateMessages)))))
	}
	return html.Div(append(parts, q.found(c, a, ""))...)
}

func (q *request) usedProfile(a *api.Analysis) html.Node {
	version := "–"
	if a.Version != nil {
		version = strconv.FormatInt(*a.Version, 10)
	}
	return html.Span(html.Class("caption"), html.T("ui.diagnostics.profile", deref(a.Profile), version))
}

func (q *request) evaluateAgain(c *api.Opened, now string) html.Node {
	return html.Form(
		html.Class("actions"), html.ID("evaluate"), html.Method("get"), html.Action(q.to("/calls/{uuid}/analysis", c.Call.CallUUID)),
		html.Label(html.For("profile"), html.T("ui.profile")),
		html.Select(html.ID("profile"), html.Name("profile"), html.Each(q.Profiles(), func(p string) html.Node {
			return html.Option(html.Value(p), html.If(p == now, html.Selected), html.Data(p))
		})),
		html.Button(html.Type("submit"), html.T("ui.diagnostics.again")),
	)
}

// found has the findings and the rules without one. The names of its parts
// begin with prefix.
func (q *request) found(c *api.Opened, a *api.Analysis, prefix string) html.Node {
	readable := a.DetailState == string(storage.StateFound)
	parts := []html.Part{}
	if !readable {
		parts = append(parts, html.P(html.Class("body secondary"), html.T("ui.diagnostics.expired")))
	}
	if len(a.Findings) == 0 {
		parts = append(parts, html.P(html.Class("body"), html.T("ui.diagnostics.none")))
	} else {
		rules := map[string]bool{}
		parts = append(parts, html.Ol(html.Class("findings"), html.ID(prefix+"findings"), html.Each(a.Findings, func(f api.Finding) html.Node {
			var more html.Part
			if prefix == "" { // not where two evaluations are compared
				more = q.review(c, &f, !rules[f.Rule])
			}
			rules[f.Rule] = true
			return q.finding(c, &f, readable, more)
		})))
	}
	var notMet, not []api.RuleOutcome
	for _, o := range a.Outcomes {
		switch o.Result {
		case "not_met":
			notMet = append(notMet, o)
		case "not_evaluated":
			not = append(not, o)
		}
	}
	section := func(id string, title html.Text, list []api.RuleOutcome) html.Node {
		return html.Details(html.Class("body"), html.ID(prefix+id), html.Summary(title), html.Ul(html.Class("outcomes"), html.Each(list, func(o api.RuleOutcome) html.Node {
			return html.Li(ruleName(o.Rule), html.If(len(o.Reasons) > 0, html.Span(html.Class("secondary"), html.Data(": "+q.reasons(o.Reasons)))))
		})))
	}
	if len(notMet) > 0 {
		parts = append(parts, section("not-met", html.T("ui.diagnostics.not_met", strconv.Itoa(len(notMet))), notMet))
	}
	if len(not) > 0 {
		parts = append(parts, section("not-evaluated", html.T("ui.diagnostics.not_evaluated", strconv.Itoa(len(not))), not))
	}
	if q.shows(definitions.LevelSuggestions) {
		parts = append(parts, q.suggestions(a, prefix))
	}
	return html.Div(append([]html.Part{html.Class("found")}, parts...)...)
}

func (q *request) reasons(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = q.reason(n)
	}
	return strings.Join(out, "; ")
}

// colorOf is the class of a finding: that of its severity only when an
// administrator set or confirmed its threshold.
func colorOf(f *api.ListedFinding) string {
	if f.Threshold == nil {
		return "default"
	}
	return severityOf(deref(f.Threshold.Origin), f.Severity)
}

// shownFinding is a finding as a person reads it. The script writes the same
// one for a call in progress.
type shownFinding struct {
	Class    string      `json:"class"` // that of its color, or "default"
	Rule     string      `json:"rule"`
	Severity string      `json:"severity"`
	Name     string      `json:"name"`
	What     string      `json:"what"`
	Facts    []shownFact `json:"facts"`
}

type shownFact struct {
	Term  string `json:"term"`
	Value string `json:"value"`
}

func (f *shownFinding) add(q *request, term html.Text, value string) {
	f.Facts = append(f.Facts, shownFact{q.in(term), value})
}

func (q *request) shownAs(rule, severity, color string) shownFinding {
	out := shownFinding{Class: color, Rule: rule, Severity: q.in(severityName(severity)), Name: q.in(ruleName(rule)), Facts: []shownFact{}}
	if i := definitions.RuleIndex(rule); i >= 0 {
		out.What = q.in(html.T(rules.Texts[i].What))
	}
	return out
}

func (q *request) thresholdOf(t *api.Quantity, color string) string {
	if color != "default" {
		return q.in(html.T("ui.finding.threshold.set", q.quantity(t.Value, t.Unit)))
	}
	return q.in(html.T("ui.finding.threshold.default", q.quantity(t.Value, t.Unit)))
}

func (q *request) shown(f *api.Finding) shownFinding {
	color := colorOf(&f.ListedFinding)
	out := q.shownAs(f.Rule, f.Severity, color)
	if m := f.Measured; m != nil {
		out.add(q, html.T("ui.finding.measured"), q.quantity(m.Value, m.Unit))
	}
	if t := f.Threshold; t != nil {
		out.add(q, html.T("ui.finding.threshold"), q.thresholdOf(t, color))
	}
	if f.Direction != nil {
		out.add(q, html.T("ui.media.direction"), q.sideOf(*f.Direction))
	}
	if f.Node != nil {
		out.add(q, html.T("ui.media.node"), *f.Node)
	}
	if f.From != nil {
		when := q.format.Exact(*f.From)
		if f.To != nil && !f.To.Equal(*f.From) {
			when += " – " + q.format.Exact(*f.To)
		}
		out.add(q, html.T("ui.finding.when"), when)
	}
	if f.Confidence != nil {
		out.add(q, html.T("ui.finding.confidence"), q.format.Percent(100**f.Confidence))
	}
	if p := q.otherParameters(f); p != "" {
		out.add(q, html.T("ui.finding.parameters"), p)
	}
	out.add(q, html.T("ui.finding.rule"), q.in(html.T("ui.finding.rule.version", f.Rule, strconv.Itoa(f.Version))))
	if f.SuppressedBy != nil {
		out.add(q, html.T("ui.finding.suppressed"), q.suppressedBy()(*f.SuppressedBy))
	}
	return out
}

// soFar is a finding of a call in progress.
func (q *request) soFar(f *api.LiveFinding) shownFinding {
	color := severityOf(deref(f.Threshold.Origin), f.Severity)
	out := q.shownAs(f.Rule, f.Severity, color)
	when := html.T("ui.finding.so_far", q.format.Exact(f.Since))
	if f.Until != nil {
		when = html.Data(q.format.Exact(f.Since) + " – " + q.format.Exact(*f.Until))
	}
	out.add(q, html.T("ui.finding.when"), q.in(when))
	out.add(q, html.T("ui.finding.threshold"), q.thresholdOf(&f.Threshold, color))
	if f.Direction != nil {
		out.add(q, html.T("ui.media.direction"), q.sideOf(*f.Direction))
	}
	out.add(q, html.T("ui.finding.rule"), f.Rule)
	if f.SuppressedBy != nil {
		out.add(q, html.T("ui.finding.suppressed"), q.suppressedBy()(*f.SuppressedBy))
	}
	return out
}

// listed are the findings of a call: those so far, or those of its close.
func (q *request) listed(a *api.Analysis) []shownFinding {
	out := []shownFinding{}
	if !q.shows(definitions.LevelFindings) {
		return out
	}
	for i := range a.Provisional {
		out = append(out, q.soFar(&a.Provisional[i]))
	}
	for i := range a.Findings {
		out = append(out, q.shown(&a.Findings[i]))
	}
	return out
}

func findingItem(f *shownFinding, more ...html.Part) html.Node {
	return html.Li(append([]html.Part{
		html.Class("finding " + f.Class), html.DataAttr("rule", f.Rule),
		html.H3(severityBadge(f.Class, html.Data(f.Severity)), html.Data(" "), html.Data(f.Name)),
		html.If(f.What != "", html.P(html.Class("secondary"), html.Data(f.What))),
		html.Dl(html.Class("pairs facts"), html.Each(f.Facts, func(x shownFact) html.Node { return html.Div(html.Dt(html.Data(x.Term)), html.Dd(html.Data(x.Value))) })),
	}, more...)...)
}

func (q *request) finding(c *api.Opened, f *api.Finding, readable bool, more html.Part) html.Node {
	return findingItem(new(q.shown(f)), html.If(len(f.Evidence) > 0, html.P(
		html.Class("evidence"), html.T("ui.finding.evidence"), html.Data(" "),
		html.Each(f.Evidence, func(e string) html.Node { return q.evidence(c, e, readable) }),
		html.If(f.EvidenceCut, html.Span(html.Class("caption"), html.T("ui.finding.evidence.cut"))),
	)), more)
}

// otherParameters are those besides the threshold.
func (q *request) otherParameters(f *api.Finding) string {
	i := definitions.RuleIndex(f.Rule)
	if i < 0 {
		return ""
	}
	var out []string
	for j := range definitions.Rules[i].Params {
		p := &definitions.Rules[i].Params[j]
		v, ok := f.Parameters[p.Name]
		if !ok || j == 0 && f.Threshold != nil {
			continue
		}
		if n, ok := p.Read(v); ok {
			out = append(out, q.in(html.T(rules.Parameters[p.Name]))+": "+q.parameter(p, n))
		}
	}
	return strings.Join(out, "; ")
}

// parameter writes the value of a parameter as a person reads it.
func (q *request) parameter(p *definitions.Param, v float64) string {
	switch p.Kind {
	case definitions.Choice:
		if i := int(v); i >= 0 && i < len(p.Options) {
			return q.in(html.T(rules.Options[p.Options[i]]))
		}
	case definitions.Flag:
		if v != 0 {
			return q.in(html.T("ui.yes"))
		}
		return q.in(html.T("ui.no"))
	case definitions.Count:
		return q.format.Number(int64(v))
	}
	return q.quantity(v, p.Unit)
}

const layoutOfRange = "20060102T150405.000Z"

// evidence is a link to what a finding is based on. Without the detail it is
// only its name.
func (q *request) evidence(c *api.Opened, ref string, readable bool) html.Node {
	kind, rest, _ := strings.Cut(ref, ":")
	page := q.to("/calls/{uuid}", c.Call.CallUUID)
	text, to, data := html.Data(ref), page, []html.Part{}
	switch kind {
	case "message":
		name := ""
		if n, err := strconv.Atoi(rest); err == nil && readable {
			for m := range c.Messages {
				if m.Seq == n {
					name = what(&m)
					break
				}
			}
		}
		text, to, data = html.T("ui.evidence.message", strings.TrimSpace(rest+" "+name)), page.With("m", rest), append(data, html.DataAttr("message", rest))
	case "stream":
		i := strings.LastIndex(rest, ":")
		if i < 0 {
			break
		}
		flow, err := strconv.Atoi(rest[i+1:])
		if err != nil {
			break
		}
		text, to, data = html.T("ui.evidence.stream", rest[:i]), page.At(streamID(flow)), append(data, html.DataAttr("stream", strconv.Itoa(flow)))
	case "report":
		text, to = html.T("ui.evidence.report", rest), page.At("media")
	case "range":
		a, b, _ := strings.Cut(rest, ":")
		from, err1 := time.Parse(layoutOfRange, a)
		until, err2 := time.Parse(layoutOfRange, b)
		if err1 != nil || err2 != nil {
			break
		}
		text, to = html.Data(q.format.Exact(from)+" – "+q.format.Exact(until)), page.At("over-time")
		data = append(data, html.DataAttr("from", from.Format(time.RFC3339Nano)), html.DataAttr("to", until.Format(time.RFC3339Nano)))
	}
	if !readable {
		return html.Group(html.Span(html.Class("chip"), text), html.Data(" "))
	}
	return html.Group(html.A(append(data, html.Class("chip"), html.Href(to), text)...), html.Data(" "))
}

// suggestions are those of the rules with findings, apart from what was
// measured.
func (q *request) suggestions(a *api.Analysis, prefix string) html.Node {
	var list []*rules.Suggestion
	for i := range a.Findings {
		s := rules.SuggestionFor(a.Findings[i].Rule, a.Findings[i].Version)
		if s != nil && a.Findings[i].SuppressedBy == nil && !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	if len(list) == 0 {
		return html.Group()
	}
	lines := func(keys []string) html.Node {
		return html.Ul(html.Class("outcomes"), html.Each(keys, func(k string) html.Node { return html.Li(html.T(k)) }))
	}
	return html.Details(
		html.Class("body suggested"), html.ID(prefix+"suggestions"), html.Summary(html.T("ui.suggestions")),
		html.P(html.Class("caption"), html.T("ui.suggestions.about")),
		html.Each(list, func(s *rules.Suggestion) html.Node {
			return html.Group(html.H3(ruleName(s.Rule)), html.P(html.Class("secondary"), html.T("ui.suggestions.causes")), lines(s.Causes), html.P(html.Class("secondary"), html.T("ui.suggestions.checks")), lines(s.Checks))
		}),
	)
}

// analysisPage has what a profile gives now beside what was stored.
func analysisPage(q *request) error {
	c, err := q.s.open(q.Caller, q.vars["uuid"])
	if err != nil {
		return err
	}
	stored, err := q.analyzed(c)
	if err != nil {
		return err
	}
	now, err := q.Analysis(c, cmp.Or(q.params.Get("profile"), deref(stored.Profile), definitions.Conservative))
	if err != nil {
		return err
	}
	side := func(id string, title html.Text, a *api.Analysis) html.Node {
		parts := []html.Part{html.Class("card"), html.ID(id)}
		if !a.Analyzed {
			return html.Div(append(parts, html.Header(html.H2(title)), html.P(html.Class("body secondary"), html.T("ui.diagnostics.not_analyzed")))...)
		}
		return html.Div(append(parts, html.Header(html.H2(title), q.usedProfile(a)), q.found(c, a, id+"-"))...)
	}
	back := q.to("/calls/{uuid}", c.Call.CallUUID)
	return q.show(http.StatusOK, view{title: html.T("ui.analysis.title"), body: []html.Part{
		html.Div(html.Class("card"), html.Header(
			html.H2(html.Class("parties"), or(c.Call.Caller), html.Data(" → "), or(c.Call.Callee)),
			html.A(html.Class("button"), html.ID("back"), html.Href(back), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.analysis.back")),
			q.evaluateAgain(c, deref(now.Profile)),
		), html.P(html.Class("body secondary"), html.T("ui.analysis.about"))),
		html.If(q.shows(definitions.LevelFindings), html.Div(html.Class("sides"), side("stored", html.T("ui.analysis.stored"), stored), side("now", html.T("ui.analysis.now"), now))),
		html.If(!q.shows(definitions.LevelFindings), notice("", "about", html.P(html.T("ui.analysis.level")))),
	}})
}
