// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The list of findings, and what people do with one: acknowledging it, for
// everybody, and suppressing its rule for a time (006 FR-015, FR-033).

var (
	findingParams     = []string{"q", "from", "to", "last", "cursor", "state", "rule", "severity"}
	acknowledgeFields = []string{"rule", "note", "state"}
	suppressFields    = []string{"rule", "scope", "from", "for", "reason"}
)

var findingStates = map[string]string{
	search.FindingsPending: i18n.Key("ui.findings.state.pending"), search.FindingsAcknowledged: i18n.Key("ui.findings.state.acknowledged"),
	search.FindingsSuppressed: i18n.Key("ui.findings.state.suppressed"), search.FindingsAll: i18n.Key("ui.findings.state.all"),
}

// findingsAddress is that of the list with another range.
func (q *request) findingsAddress(r *api.FindingsRequest, rng query.RangeText) html.Address {
	a := q.to("/findings")
	for _, x := range []struct{ name, value string }{
		{"q", r.Query}, {"state", r.State}, {"rule", r.Rule}, {"severity", r.Severity}, {"from", rng.From}, {"to", rng.To}, {"last", rng.Last},
	} {
		if x.value != "" {
			a = a.With(x.name, x.value)
		}
	}
	return a
}

// findingsPage shows a range that does not move, as the search does: another
// address leads to it before anything is read or recorded.
func findingsPage(q *request) error {
	p := q.params
	r := api.FindingsRequest{State: cmp.Or(p.Get("state"), search.FindingsPending), Rule: p.Get("rule"), Severity: p.Get("severity")}
	r.Query, r.Limit, r.Cursor = query.Plain(p.Get("q")), q.choice.PageSize, p.Get("cursor")
	r.Range = query.RangeText{From: p.Get("from"), To: p.Get("to")}
	if p.Has("last") || !canonical(r.Range.From) || !canonical(r.Range.To) {
		r.Range.Zone = q.zone()
		if last := p.Get("last"); last != "" || r.Range.From == "" && r.Range.To == "" {
			r.Range = query.RangeText{Last: last}
		}
		without, _ := q.SearchRanges()
		if rng, err := r.Range.Parse(q.s.o.Clock.Now().Truncate(time.Second), without); err == nil {
			return q.redirect(q.findingsAddress(&r, absolute(rng.From, rng.To)))
		}
	}
	found, err := q.Findings(r)
	if err != nil {
		x := q.refusal(err)
		return q.findingsView(x.Status, &r, &x, q.noFindings(&r, &x)...)
	}
	return q.findingsView(http.StatusOK, &r, nil, q.foundFindings(&r, found)...)
}

func absolute(from, to time.Time) query.RangeText {
	return query.RangeText{From: from.UTC().Format(time.RFC3339Nano), To: to.UTC().Format(time.RFC3339Nano)}
}

func (q *request) findingsView(status int, r *api.FindingsRequest, x *api.Refusal, more ...html.Part) error {
	return q.show(status, view{title: html.T("ui.findings.title"), body: append([]html.Part{q.findingsForm(r, x)}, more...)})
}

func (q *request) findingsForm(r *api.FindingsRequest, x *api.Refusal) html.Node {
	states, severities := make([]option, 0, len(search.FindingStates)), []option{{"", html.T("ui.findings.severity.any")}}
	for _, s := range search.FindingStates {
		states = append(states, option{s, html.T(findingStates[s])})
	}
	for _, s := range query.Severities {
		severities = append(severities, option{s, html.T("ui.findings.severity.least", severityName(s).In(q.loc))})
	}
	field := func(id string, label html.Text, control html.Node) html.Node {
		return html.Div(html.Class("field"), html.Label(html.For(id), label), control)
	}
	without, most := q.SearchRanges()
	return html.Form(
		html.Class("card query"), html.ID("choose"), html.Role("search"), html.Method("get"), html.Action(q.to("/findings")),
		html.Div(
			html.Class("line"),
			field("state", html.T("ui.findings.state"), options("state", r.State, states)),
			field("rule", html.T("ui.finding.rule"), options("rule", r.Rule, append([]option{{"", html.T("ui.findings.rule.any")}}, ruleOptions()...))),
			field("severity", html.T("ui.rules.severity"), options("severity", r.Severity, severities)),
			html.Div(html.Class("field grow"), html.Label(html.For("q"), html.T("ui.findings.query")), html.Input(
				html.ID("q"), html.Name("q"), html.Type("text"), html.Value(r.Query), html.AutoComplete("off"), html.DataAttr("key", "/"), html.Placeholder(html.T("ui.search.placeholder")),
				html.If(x != nil && x.Details != nil, html.Aria("invalid", "true")), html.If(x != nil, html.Aria("describedby", "why")),
			)),
		),
		html.Div(
			html.Class("line"),
			field("last", html.T("ui.search.range"), lastOf(ranges, r.Range, without, most)),
			q.momentField("from", html.T("ui.search.from"), r.Range.From), q.momentField("to", html.T("ui.search.to"), r.Range.To),
			html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.quality.show")),
			html.P(html.Class("caption"), html.T("ui.search.zone", cmp.Or(q.zone(), "UTC"))),
		),
	)
}

func ruleOptions() []option {
	out := make([]option, len(definitions.Rules))
	for i := range definitions.Rules {
		out[i] = option{definitions.Rules[i].ID, ruleName(definitions.Rules[i].ID)}
	}
	return out
}

// noFindings says why there is no list, and what can be done.
func (q *request) noFindings(r *api.FindingsRequest, x *api.Refusal) []html.Part {
	out := []html.Part{html.Div(html.ID("why"), html.Role("alert"), q.why(x))}
	other := *r
	other.Range.Zone = ""
	switch {
	case x.Details != nil && x.Details.Position+x.Details.Length <= len(r.Query):
		return append(out, html.Div(html.Class("card body"), q.mistake(r.Query, x, query.Calls, func(s string) html.Address {
			other.Query = s
			return q.findingsAddress(&other, r.Range)
		})))
	case x.Error.Code == errcode.SearchCursorInvalid:
		return append(out, html.Div(html.Class("card body"), html.P(html.A(html.Class("button"), html.Href(q.findingsAddress(r, r.Range)), html.T("ui.search.first")))))
	case x.Status >= http.StatusInternalServerError || x.Wait > 0:
		return append(out, html.Div(html.Class("card body"), html.P(html.A(html.Class("button"), html.Href(q.here()), html.Icon("refresh"), html.T("ui.search.retry")))))
	}
	return out
}

func (q *request) foundFindings(r *api.FindingsRequest, found *api.Findings) []html.Part {
	here := q.findingsAddress(r, r.Range)
	next := html.Address{}
	if found.Next != nil {
		next = here.With("cursor", *found.Next)
	}
	out := q.gaps(&found.PageInfo, next)
	first := r.Cursor == ""
	var body html.Node = html.Div(html.Class("empty"), html.P(html.T("ui.findings.none")))
	if len(found.Calls) > 0 {
		body = q.findingTable(found.Calls)
	}
	foot := html.Div(html.Class("body actions"),
		html.If(!first, html.A(html.Class("button"), html.Href(here), html.T("ui.search.first"))),
		html.If(found.Next != nil && !found.Partial, html.A(html.Class("button"), html.ID("next"), html.Href(next), html.T("ui.search.next"), html.Icon("right"))))
	length := query.LastText(found.Range.To.Sub(found.Range.From))
	return append(out, html.Div(
		html.Class("card"),
		html.Header(
			html.H2(html.ID("count"), q.countOf(len(found.Calls), first, &found.PageInfo)),
			html.Span(html.Class("caption"), html.T("ui.search.covers", q.format.Time(found.Range.From), q.format.Time(found.Range.To))),
			html.A(html.Class("button"), html.ID("again"), html.Href(q.findingsAddress(r, query.RangeText{Last: length})), html.Icon("refresh"), html.T("ui.search.again")),
		),
		body, html.If(!first || found.Next != nil && !found.Partial, foot),
	))
}

func (q *request) findingTable(calls []api.CallFindings) html.Node {
	times := q.format.Over(calls[len(calls)-1].FirstAt, calls[0].FirstAt)
	said := q.suppressedBy()
	return html.Div(html.Class("scroll"), html.Table(
		html.ID("found"), html.Class("reviewed"), html.Aria("labelledby", "count"),
		html.THead(html.Tr(col(html.T("ui.call.start", times.Heading())), col(html.T("ui.findings.parties")), col(html.T("ui.call.outcome")), col(html.T("ui.call.trunks")), col(html.T("ui.findings.title")))),
		html.TBody(html.DataAttr("list", ""), html.Each(calls, func(c api.CallFindings) html.Node {
			return html.Tr(
				html.DataAttr("row", c.CallUUID),
				html.Td(html.A(html.Href(q.to("/calls/{uuid}", c.CallUUID)), html.Time(html.Class("time"), html.DateTime(c.FirstAt.UTC().Format(time.RFC3339Nano)), html.Data(times.Cell(c.FirstAt))))),
				html.Td(or(c.Caller), html.Data(" → "), or(c.Callee)), html.Td(outcome(&c.Call)), html.Td(or(new(q.trunksOf(deref(c.TrunkIn), deref(c.TrunkOut))))),
				html.Td(html.Ul(html.Class("reviewed"), html.Each(c.Findings, func(f api.ListedFinding) html.Node { return q.listedFinding(&f, said) }))),
			)
		})),
	))
}

// listedFinding is a finding in one line, and its state in another.
func (q *request) listedFinding(f *api.ListedFinding, said func(string) string) html.Node {
	color := colorOf(f)
	var facts []string
	if m := f.Measured; m != nil {
		facts = append(facts, q.quantity(m.Value, m.Unit))
	}
	if t := f.Threshold; t != nil {
		facts = append(facts, q.in(html.T("ui.findings.threshold", q.thresholdOf(t, color))))
	}
	if f.Direction != nil {
		facts = append(facts, q.sideOf(*f.Direction))
	}
	if f.Node != nil {
		facts = append(facts, *f.Node)
	}
	return html.Li(
		html.Class("finding "+color), html.DataAttr("rule", f.Rule),
		html.Span(severityBadge(color, severityName(f.Severity)), html.Data(" "), html.B(ruleName(f.Rule)), html.If(len(facts) > 0, html.Data(" · "+strings.Join(facts, " · ")))),
		html.Span(html.Class("caption"), html.Data(q.reviewed(f, said))),
	)
}

// reviewed is the state of a finding.
func (q *request) reviewed(f *api.ListedFinding, said func(string) string) string {
	var out []string
	if f.SuppressedBy != nil {
		out = append(out, q.in(html.T("ui.findings.suppressed", said(*f.SuppressedBy))))
	}
	if a := f.Acknowledgement; a != nil {
		out = append(out, q.acknowledged(a))
	}
	if len(out) == 0 {
		return q.in(html.T("ui.findings.pending"))
	}
	return strings.Join(out, " · ")
}

func (q *request) acknowledged(a *api.Acknowledgement) string {
	if a.Note == nil {
		return q.in(html.T("ui.findings.acknowledged", a.By, q.format.Time(a.At)))
	}
	return q.in(html.T("ui.findings.acknowledged.note", a.By, q.format.Time(a.At), *a.Note))
}

func severityBadge(color string, name html.Text) html.Node {
	return html.Span(html.Class("severity"), html.If(color == "default", html.Data("▲ ")), html.If(color != "default", html.Span(html.Class("dot "+color))), name)
}

// suppressedBy writes a suppression from its ID: only that of one that is no
// longer kept, or that the person may not see.
func (q *request) suppressedBy() func(id string) string {
	var list []api.Suppression
	read := false
	return func(id string) string {
		if !read {
			list, read = q.Suppressions().Suppressions, true
		}
		i := slices.IndexFunc(list, func(x api.Suppression) bool { return x.ID == id })
		if i < 0 {
			return id
		}
		x := &list[i]
		if x.Reason == nil {
			return q.in(html.T("ui.findings.suppression", x.By, q.format.Time(x.Until)))
		}
		return q.in(html.T("ui.findings.suppression.reason", x.By, q.format.Time(x.Until), *x.Reason))
	}
}

// review is what a person can do with the findings of a rule in a call. The
// state is that of the rule, so it is with the first of its findings.
func (q *request) review(c *api.Opened, f *api.Finding, first bool) html.Part {
	var parts []html.Part
	if a := f.Acknowledgement; a != nil {
		parts = append(parts, html.P(html.Class("secondary acknowledged"), html.Data(q.acknowledged(a))))
	}
	if first && c.Acknowledges() && q.Who.Can(access.Acknowledge) {
		parts = append(parts, q.acknowledgeForm(c, f))
	}
	if first && q.may(manageRules) {
		parts = append(parts, html.Details(html.Class("suppress"), html.Summary(html.Class("button"), html.T("ui.suppressions.new")), q.suppressForm(f.Rule, q.scopesOf(c), nil)))
	}
	if len(parts) == 0 {
		return nil
	}
	return html.Div(append([]html.Part{html.Class("review")}, parts...)...)
}

func (q *request) acknowledgeForm(c *api.Opened, f *api.Finding) html.Node {
	form := []html.Part{html.Class("acknowledge form"), html.Method("post"), html.Action(q.to("/calls/{uuid}/acknowledge", c.Call.CallUUID)), hidden("rule", f.Rule)}
	if f.Acknowledgement != nil {
		return html.Form(append(form, hidden("state", search.FindingsPending), html.Div(html.Button(html.Type("submit"), html.T("ui.findings.undo"))))...)
	}
	id := "note-" + f.Rule
	return html.Details(html.Class("acknowledge"), html.Summary(html.Class("button"), html.Icon("ok"), html.T("ui.findings.acknowledge")), html.Form(append(
		form, hidden("state", search.FindingsAcknowledged),
		html.Div(html.Class("field"), html.Label(html.For(id), html.T("ui.findings.note")), html.TextArea(html.ID(id), html.Name("note"), html.Rows(2), html.MaxLength(storage.MaxNote))),
		html.P(html.Class("caption"), html.T("ui.findings.acknowledge.about")),
		html.Div(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.findings.acknowledge"))),
	)...))
}

// acknowledge changes the state of the findings of a rule, and goes back to
// them.
func acknowledge(q *request) error {
	uuid, rule := q.vars["uuid"], q.form.Get("rule")
	var err error
	switch q.form.Get("state") {
	case search.FindingsAcknowledged:
		_, err = q.Acknowledge(uuid, rule, strings.ReplaceAll(q.form.Get("note"), "\r\n", "\n"))
	case search.FindingsPending:
		_, err = q.Unacknowledge(uuid, rule)
	default:
		err = invalid("state is not acknowledged or pending")
	}
	if err != nil {
		return err
	}
	return q.redirect(q.to("/calls/{uuid}", uuid).At("diagnostics"))
}

// lengths of a suppression, which always ends.
var lengths = []recentRange{
	{time.Hour, i18n.Key("ui.suppressions.for.1h")},
	{4 * time.Hour, i18n.Key("ui.suppressions.for.4h")},
	{24 * time.Hour, i18n.Key("ui.suppressions.for.1d")},
	{7 * 24 * time.Hour, i18n.Key("ui.suppressions.for.7d")},
	{30 * 24 * time.Hour, i18n.Key("ui.suppressions.for.30d")},
	{90 * 24 * time.Hour, i18n.Key("ui.suppressions.for.90d")},
	{365 * 24 * time.Hour, i18n.Key("ui.suppressions.for.1y")},
}

// scopesOf are the nodes and the trunks of a call.
func (q *request) scopesOf(c *api.Opened) (out []level) {
	for _, n := range c.Call.NodeIDs {
		out = append(out, level{definitions.FromNode, n})
	}
	defined := q.InUse().Document().Trunks
	for _, name := range []*string{c.Call.TrunkIn, c.Call.TrunkOut} {
		l := level{definitions.FromTrunk, deref(name)}
		if name != nil && !slices.Contains(out, l) && slices.ContainsFunc(defined, func(t definitions.Trunk) bool { return t.Name == l.name }) {
			out = append(out, l)
		}
	}
	return out
}

// suppressForm suppresses a rule; without one it has all of them to choose.
func (q *request) suppressForm(rule string, scopes []level, sent *typed) html.Node {
	id := func(name string) string {
		if rule == "" {
			return "suppress-" + name
		}
		return "suppress-" + name + "-" + rule
	}
	field := func(name string, label html.Text, control func(id string) html.Node) html.Node {
		return html.Div(html.Class("field"), html.Label(html.For(id(name)), label), control(id(name)))
	}
	choose := func(name, now string, list []option) func(string) html.Node {
		return func(id string) html.Node {
			return html.Select(html.ID(id), html.Name(name), html.Each(list, func(o option) html.Node {
				return html.Option(html.Value(o.value), html.If(o.value == now, html.Selected), o.text)
			}))
		}
	}
	where, times := []option{{"", html.T("ui.origin.installation")}}, []option{}
	for _, l := range scopes {
		where = append(where, option{l.String(), l.text()})
	}
	for _, d := range lengths {
		times = append(times, option{query.LastText(d.last), html.T(d.key)})
	}
	what := hidden("rule", rule)
	if rule == "" {
		what = field("rule", html.T("ui.finding.rule"), choose("rule", sent.text("rule", ""), ruleOptions()))
	}
	return html.Form(
		html.Class("form"), html.ID(id("form")), html.Method("post"), html.Action(q.to("/suppressions")),
		html.P(html.Class("caption"), html.T("ui.suppressions.about")),
		html.Div(
			html.Class("line"), what,
			field("scope", html.T("ui.rules.scope"), choose("scope", sent.text("scope", ""), where)),
			field("from", html.T("ui.suppressions.from"), func(id string) html.Node {
				return html.Input(html.ID(id), html.Name("from"), html.Type("datetime-local"), html.Value(sent.text("from", "")))
			}),
			field("for", html.T("ui.suppressions.for"), choose("for", sent.text("for", query.LastText(24*time.Hour)), times)),
		),
		field("reason", html.T("ui.suppressions.reason"), func(id string) html.Node {
			return html.TextArea(html.ID(id), html.Name("reason"), html.Rows(2), html.MaxLength(definitions.MaxReason), html.Data(sent.text("reason", "")))
		}),
		html.P(html.Class("caption"), html.T("ui.suppressions.fields", cmp.Or(q.zone(), "UTC"))),
		html.Div(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.suppressions.new"))),
	)
}

func (q *request) suppression() (r api.SuppressionRequest, err error) {
	f := q.form
	l, ok := levelOf(f.Get("scope"))
	switch {
	case !ok || l.kind == definitions.FromProfile:
		return r, invalid("scope is not a node or a trunk")
	case l.kind == definitions.FromNode:
		r.Node = l.name
	case l.kind == definitions.FromTrunk:
		r.Trunk = l.name
	}
	length, ok := query.Last(f.Get("for"))
	if !ok {
		return r, invalid("for is not a length of time")
	}
	from := q.s.o.Clock.Now()
	if s := f.Get("from"); s != "" {
		x, err := (query.RangeText{From: s, Zone: q.zone()}).Parse(from.AddDate(10, 0, 0), 0)
		if err != nil {
			return r, err
		}
		from = x.From
		r.From = &from
	}
	r.Rule, r.Until, r.Reason = f.Get("rule"), from.Add(length), strings.ReplaceAll(f.Get("reason"), "\r\n", "\n")
	return r, nil
}

func suppress(q *request) error {
	r, err := q.suppression()
	if err == nil {
		_, err = q.Suppress(r)
	}
	if err != nil {
		x := q.refusal(err)
		return q.rulesView(x.Status, &x, &typed{values: q.form, err: err, x: x})
	}
	return q.redirect(q.to("/rules").With("saved", "1").At("suppressions"))
}

func endSuppression(q *request) error {
	if _, err := q.EndSuppression(q.vars["id"]); err != nil {
		return err
	}
	return q.redirect(q.to("/rules").With("saved", "1").At("suppressions"))
}

func scopeOf(x *api.Suppression) level {
	switch {
	case x.Node != nil:
		return level{definitions.FromNode, *x.Node}
	case x.Trunk != nil:
		return level{definitions.FromTrunk, *x.Trunk}
	}
	return level{}
}

var suppressionStates = map[string]string{
	definitions.SuppressionPlanned: i18n.Key("ui.suppressions.state.planned"), definitions.SuppressionActive: i18n.Key("ui.suppressions.state.active"),
	definitions.SuppressionExpired: i18n.Key("ui.suppressions.state.expired"),
}

// suppressions is their card in the page of the rules.
func (q *request) suppressions(manage bool, sent *typed) html.Node {
	list := q.Suppressions().Suppressions
	parts := []html.Part{html.Class("card"), html.ID("suppressions"), html.Header(html.H2(html.ID("suppressions-title"), html.T("ui.suppressions")))}
	if len(list) == 0 {
		parts = append(parts, html.P(html.Class("body secondary"), html.T("ui.suppressions.none")))
	} else {
		at := func(t time.Time) html.Node { return html.Td(html.Class("time"), html.Data(q.format.Time(t))) }
		parts = append(parts, html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "suppressions-title"), html.Table(
			html.Class("wrap"), html.Aria("labelledby", "suppressions-title"),
			html.THead(html.Tr(
				col(html.T("ui.finding.rule")), col(html.T("ui.rules.scope")), col(html.T("ui.rules.state")), col(html.T("ui.suppressions.starts")), col(html.T("ui.suppressions.until")),
				col(html.T("ui.suppressions.reason")), col(html.T("ui.suppressions.by")), html.If(manage, col(html.T("ui.suppressions.action"))),
			)),
			html.TBody(html.Each(list, func(x api.Suppression) html.Node {
				state := html.T(suppressionStates[x.State])
				if x.EndedAt != nil {
					state = html.T("ui.suppressions.state.ended", q.format.Time(*x.EndedAt))
				}
				var end html.Node = html.Group()
				if x.State == definitions.SuppressionPlanned || x.State == definitions.SuppressionActive {
					end = html.Form(html.Method("post"), html.Action(q.to("/suppressions/{id}/end", x.ID)), html.Button(html.Type("submit"), html.T("ui.suppressions.end")))
				}
				return html.Tr(
					html.DataAttr("suppression", x.ID), html.DataAttr("state", x.State),
					html.Td(ruleName(x.Rule)), html.Td(scopeOf(&x).text()), html.Td(state), at(x.From), at(x.Until), html.Td(or(x.Reason)), html.Td(html.Data(x.By)), html.If(manage, html.Td(end)),
				)
			})),
		)))
	}
	if manage {
		parts = append(parts, html.Details(html.Class("body suppress"), html.If(sent != nil, html.Open), html.Summary(html.Class("button"), html.Icon("plus"), html.T("ui.suppressions.new")), q.suppressForm("", q.everyScope(), sent)))
	}
	return html.Div(parts...)
}
