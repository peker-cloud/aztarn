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
		why := html.T("ui.diagnostics.not_analyzed")
		if c.State == search.CallLive {
			why = html.T("ui.diagnostics.live")
		}
		return html.Div(append(parts, html.P(html.Class("body secondary"), why))...)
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
		parts = append(parts, html.Ol(html.Class("findings"), html.ID(prefix+"findings"), html.Each(a.Findings, func(f api.Finding) html.Node { return q.finding(c, &f, readable) })))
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
		return html.Details(html.Class("body"), html.ID(prefix+id), html.If(len(a.Findings) == 0, html.Open), html.Summary(title), html.Ul(html.Class("outcomes"), html.Each(list, func(o api.RuleOutcome) html.Node {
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
func colorOf(f *api.Finding) string {
	if f.Threshold == nil {
		return "default"
	}
	return severityOf(deref(f.Threshold.Origin), f.Severity)
}

func (q *request) finding(c *api.Opened, f *api.Finding, readable bool) html.Node {
	facts := []html.Node{}
	add := func(term html.Text, value html.Part) { facts = append(facts, html.Div(html.Dt(term), html.Dd(value))) }
	color := colorOf(f)
	if m := f.Measured; m != nil {
		add(html.T("ui.finding.measured"), html.Data(q.quantity(m.Value, m.Unit)))
	}
	if t := f.Threshold; t != nil {
		text := html.T("ui.finding.threshold.default", q.quantity(t.Value, t.Unit))
		if color != "default" {
			text = html.T("ui.finding.threshold.set", q.quantity(t.Value, t.Unit))
		}
		add(html.T("ui.finding.threshold"), text)
	}
	if f.Direction != nil {
		add(html.T("ui.media.direction"), html.Data(q.sideOf(*f.Direction)))
	}
	if f.Node != nil {
		add(html.T("ui.media.node"), html.Data(*f.Node))
	}
	if f.From != nil {
		when := q.format.Exact(*f.From)
		if f.To != nil && !f.To.Equal(*f.From) {
			when += " – " + q.format.Exact(*f.To)
		}
		add(html.T("ui.finding.when"), html.Data(when))
	}
	if f.Confidence != nil {
		add(html.T("ui.finding.confidence"), html.Data(q.format.Percent(100**f.Confidence)))
	}
	if p := q.otherParameters(f); p != "" {
		add(html.T("ui.finding.parameters"), html.Data(p))
	}
	add(html.T("ui.finding.rule"), html.T("ui.finding.rule.version", f.Rule, strconv.Itoa(f.Version)))
	if f.SuppressedBy != nil {
		add(html.T("ui.finding.suppressed"), html.Data(*f.SuppressedBy))
	}
	var what html.Node = html.Group()
	if i := definitions.RuleIndex(f.Rule); i >= 0 {
		what = html.P(html.Class("secondary"), html.T(rules.Texts[i].What))
	}
	return html.Li(
		html.Class("finding "+color), html.DataAttr("rule", f.Rule),
		html.H3(html.Span(html.Class("severity"), html.If(color == "default", html.Data("▲ ")), html.If(color != "default", html.Span(html.Class("dot "+f.Severity))), severityName(f.Severity)), html.Data(" "), ruleName(f.Rule)),
		what,
		html.Dl(html.Class("pairs facts"), html.Group(facts...)),
		html.If(len(f.Evidence) > 0, html.P(
			html.Class("evidence"), html.T("ui.finding.evidence"), html.Data(" "),
			html.Each(f.Evidence, func(e string) html.Node { return q.evidence(c, e, readable) }),
			html.If(f.EvidenceCut, html.Span(html.Class("caption"), html.T("ui.finding.evidence.cut"))),
		)),
	)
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
