// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// Rules (006 FR-009, FR-010, FR-034): every value in use with its origin,
// and the forms that change them. A form carries the version of the
// definitions that it showed.

var manageRules = access.Rule{Permission: access.ManageRules, Whole: true}

// metricRule begins the ID of the thresholds of a metric of the quality
// views, which have a page as a rule does.
const metricRule = "metric."

var viewMetricNames = map[string]string{
	"ner": i18n.Key("quality.metric.ner"), "asr": i18n.Key("quality.metric.asr"), "ser": i18n.Key("quality.metric.ser"), "seer": i18n.Key("quality.metric.seer"),
	"ineffective": i18n.Key("quality.metric.ineffective"), "attempts": i18n.Key("quality.metric.attempts"), "acd": i18n.Key("quality.metric.acd"),
	"srd_p95": i18n.Key("quality.metric.srd_p95"), "one_way": i18n.Key("quality.metric.one_way"), "no_media": i18n.Key("quality.metric.no_media"),
	"loss": i18n.Key("quality.metric.loss"), "jitter_p95": i18n.Key("quality.metric.jitter_p95"), "mos_p50": i18n.Key("quality.metric.mos_p50"),
}

// ruleFields are those of the form of a rule: every parameter of every one.
var ruleFields = func() []string {
	out := []string{"version", "scope", "return", "enabled", "severity", "warning", "critical", "minimum_calls"}
	for i := range definitions.Rules {
		for j := range definitions.Rules[i].Params {
			if n := definitions.Rules[i].Params[j].Name; !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}()

// level is where a value is set: the whole installation, a cloned profile,
// a node or a trunk.
type level struct{ kind, name string }

func levelOf(text string) (level, bool) {
	kind, name, _ := strings.Cut(text, ":")
	switch kind {
	case "":
		return level{}, name == ""
	case definitions.FromProfile, definitions.FromTenant, definitions.FromNode, definitions.FromTrunk:
		return level{kind, name}, name != ""
	}
	return level{}, false
}

func (l level) String() string {
	if l.kind == "" {
		return ""
	}
	return l.kind + ":" + l.name
}

func (l level) text() html.Text {
	return originText(definitions.Origin{Kind: cmp.Or(l.kind, definitions.FromInstallation), Name: l.name})
}

func originText(o definitions.Origin) html.Text {
	switch o.Kind {
	case definitions.FromProfile:
		return html.T("ui.origin.profile", o.Name)
	case definitions.FromInstallation:
		return html.T("ui.origin.installation")
	case definitions.FromTenant:
		return html.T("ui.origin.tenant", o.Name)
	case definitions.FromNode:
		return html.T("ui.origin.node", o.Name)
	case definitions.FromTrunk:
		return html.T("ui.origin.trunk", o.Name)
	}
	return html.T("ui.origin.default")
}

// changes are the rules of a level. With make they are added when there are
// none, to a document that is a copy.
func (l level) changes(d *definitions.Document, add bool) map[string]definitions.RuleChange {
	fill := func(m *map[string]definitions.RuleChange) map[string]definitions.RuleChange {
		if *m == nil && add {
			*m = map[string]definitions.RuleChange{}
		}
		return *m
	}
	switch l.kind {
	case "":
		return fill(&d.Rules)
	case definitions.FromProfile:
		for i := range d.Profiles {
			if d.Profiles[i].Name == l.name {
				return fill(&d.Profiles[i].Rules)
			}
		}
		return nil
	}
	s := definitions.Scope{Node: l.name}
	switch l.kind {
	case definitions.FromTenant:
		s = definitions.Scope{Tenant: l.name}
	case definitions.FromTrunk:
		s = definitions.Scope{Trunk: l.name}
	}
	for i := range d.Overrides {
		if d.Overrides[i].Scope == s {
			return fill(&d.Overrides[i].Rules)
		}
	}
	if !add {
		return nil
	}
	d.Overrides = append(d.Overrides, definitions.Override{Scope: s, Rules: map[string]definitions.RuleChange{}})
	return d.Overrides[len(d.Overrides)-1].Rules
}

// put gives a level a change of a rule, or none.
func (l level) put(d *definitions.Document, rule string, c definitions.RuleChange) {
	if c.Enabled != nil || c.Severity != "" || len(c.Parameters) > 0 {
		l.changes(d, true)[rule] = c
		return
	}
	delete(l.changes(d, false), rule)
	d.Overrides = slices.DeleteFunc(d.Overrides, func(o definitions.Override) bool { return len(o.Rules) == 0 })
}

// use returns the values of a rule at a level.
func (l level) use(set *definitions.Set, rule int) definitions.Settings {
	switch l.kind {
	case definitions.FromProfile:
		if with, ok := set.WithProfile(l.name); ok {
			d := with.Document().Clone()
			d.Rules, d.Profile = nil, l.name // those of the installation win over it
			set = definitions.Compile(d)
		}
	case definitions.FromTenant:
		return set.Rule(rule, definitions.Of{Tenant: l.name})
	case definitions.FromNode:
		return set.Rule(rule, definitions.Of{Node: l.name})
	case definitions.FromTrunk:
		return set.Rule(rule, definitions.Of{Trunk: l.name})
	}
	return set.Rule(rule, definitions.Of{})
}

// below returns the values of a rule without what the level itself has.
func (l level) below(set *definitions.Set, rule int) definitions.Settings {
	d := set.Document().Clone()
	l.put(d, definitions.Rules[rule].ID, definitions.RuleChange{})
	return l.use(definitions.Compile(d), rule)
}

func rulesPage(q *request) error { return q.rulesView(http.StatusOK, nil, nil) }

func (q *request) saved(kept html.Text) html.Part {
	if !q.params.Has("saved") {
		return nil
	}
	return html.Div(html.ID("kept"), html.Role("status"), notice("", "ok", html.P(kept)))
}

// rulesView has the values in use and the suppressions, with the form of one
// that was not accepted.
func (q *request) rulesView(status int, x *api.Refusal, sent *typed) error {
	set, manage := q.InUse(), q.may(manageRules)
	var said html.Part = q.saved(html.T("ui.rules.kept"))
	if x != nil {
		said = html.Div(html.ID("why"), html.Role("alert"), q.why(x), q.notAccepted(sent.why()))
	}
	version := strconv.FormatInt(set.Document().Version, 10)
	head := []html.Part{html.H2(html.ID("rules-title"), html.T("ui.rules.list")), html.Span(html.Class("caption"), html.ID("in-use"), html.T("ui.diagnostics.profile", set.Profile(), version))}
	if manage {
		head = append(head, html.A(html.Class("button"), html.Href(q.to("/rules/profiles")), html.T("ui.rules.profiles")), q.confirmForm("confirm-all", "all", "1", html.T("ui.rules.confirm.all")))
	}
	a := set.Assistance()
	levels := html.P(html.Class("body secondary"), html.ID("levels"), html.T("ui.rules.levels", html.T(levelNames[a.Level("")]).In(q.loc), html.T(levelNames[a.Allowed()[len(a.Allowed())-1]]).In(q.loc)))
	return q.show(status, view{title: html.T("ui.rules.title"), body: []html.Part{
		said,
		html.P(html.Class("secondary"), html.T("ui.rules.about")),
		html.Div(html.Class("card"), html.Header(head...), q.ruleTable(set, manage), levels),
		html.Div(html.Class("card"), html.Header(html.H2(html.ID("metrics-title"), html.T("ui.rules.metrics"))), html.P(html.Class("body secondary"), html.T("ui.rules.metrics.about")), q.metricTable(set, manage)),
		q.suppressions(manage, sent),
	}})
}

func (q *request) confirmForm(id, name, value string, label html.Text) html.Node {
	return html.Form(
		html.ID(id), html.Method("post"), html.Action(q.to("/rules/confirm")),
		html.Input(html.Type("hidden"), html.Name("version"), html.Value(strconv.FormatInt(q.InUse().Document().Version, 10))),
		html.Input(html.Type("hidden"), html.Name(name), html.Value(value)),
		html.Button(html.Type("submit"), html.Title(html.T("ui.rules.confirm.about")), label),
	)
}

func (q *request) ruleTable(set *definitions.Set, manage bool) html.Node {
	rows := []html.Part{}
	suppressed, said := q.Suppressions().Suppressions, q.suppressedBy()
	for i := range definitions.Rules {
		r := &definitions.Rules[i]
		link := func(l level, text html.Node) html.Node {
			if !manage {
				return text
			}
			to := q.to("/rules/{rule}", r.ID)
			if l.kind != "" {
				to = to.With("scope", l.String())
			}
			return html.A(html.Href(to), text)
		}
		row := func(l level, title html.Node) {
			s := l.use(set, i)
			rows = append(rows, html.Tr(
				html.DataAttr("rule", r.ID), html.DataAttr("scope", l.String()),
				html.Td(title), html.Td(q.enabledText(s.Enabled), from(s.EnabledOrigin)), html.Td(severityName(s.Severity.Value.String()), from(s.Severity.Origin)),
				html.Td(html.Each(r.Params, func(p definitions.Param) html.Node {
					v := s.Params[r.ParamIndex(p.Name)]
					return html.Div(html.T("ui.rules.parameter", html.T(rules.Parameters[p.Name]).In(q.loc), q.parameter(&p, v.Value)), html.Data(" "), html.Span(html.Class("caption"), originText(v.Origin)))
				})),
			))
		}
		row(level{}, html.Group(html.B(link(level{}, ruleName(r.ID))), html.Span(html.Class("caption block"), html.T(rules.Texts[i].What)), html.Each(suppressed, func(x api.Suppression) html.Node {
			if x.Rule != r.ID || x.State != definitions.SuppressionActive {
				return html.Group()
			}
			return html.Span(html.Class("caption block"), html.DataAttr("suppressed", x.ID), html.T("ui.suppressions.of_rule", scopeOf(&x).text().In(q.loc), said(x.ID)))
		})))
		for _, o := range set.Document().Overrides {
			l := level{definitions.FromNode, o.Scope.Node}
			switch {
			case o.Scope.Tenant != "":
				l = level{definitions.FromTenant, o.Scope.Tenant}
			case o.Scope.Trunk != "":
				l = level{definitions.FromTrunk, o.Scope.Trunk}
			}
			if _, ok := o.Rules[r.ID]; ok && q.sees(l) {
				row(l, html.Span(html.Class("over"), link(l, l.text())))
			}
		}
	}
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "rules-title"), html.Table(
		html.ID("rules"), html.Class("wrap"), html.Aria("labelledby", "rules-title"),
		html.THead(html.Tr(col(html.T("ui.finding.rule")), col(html.T("ui.rules.state")), col(html.T("ui.rules.severity")), col(html.T("ui.rules.values")))),
		html.TBody(rows...),
	))
}

// sees tells whether this person may know a tenant, a node or a trunk.
func (q *request) sees(l level) bool {
	switch l.kind {
	case definitions.FromTenant:
		return q.SeesTenant(l.name)
	case definitions.FromNode:
		return q.SeesNode(l.name)
	}
	return q.SeesTrunk(l.name)
}

func from(o definitions.Origin) html.Node {
	return html.Group(html.Data(" "), html.Span(html.Class("caption block"), originText(o)))
}

// limit is an end of the range of a value, with all its digits.
func (q *request) limit(v float64, unit string) string {
	digits := 0
	if _, part, ok := strings.Cut(number(v), "."); ok {
		digits = len(part)
	}
	text := q.format.Decimal(v, digits)
	switch unit {
	case "":
		return text
	case definitions.UnitPercent:
		return text + strings.TrimLeft(q.format.Percent(0), "0")
	}
	return text + " " + unit
}

func (q *request) enabledText(on bool) html.Text {
	if on {
		return html.T("ui.rules.on")
	}
	return html.T("ui.rules.off")
}

func (q *request) metricTable(set *definitions.Set, manage bool) html.Node {
	value := func(t definitions.Threshold, unit string) html.Node {
		if t.Value == nil {
			return html.Td(html.T("ui.rules.none"))
		}
		return html.Td(html.Data(q.quantity(*t.Value, unit)), from(t.Origin))
	}
	rows := []html.Part{}
	for i := range definitions.ViewMetrics {
		m := &definitions.ViewMetrics[i]
		row := func(l level) {
			t := set.Metric(i, l.name)
			var title html.Node = html.T(viewMetricNames[m.Name])
			if l.kind != "" {
				title = html.Span(html.Class("over"), l.text())
			}
			if manage {
				to := q.to("/rules/{rule}", metricRule+m.Name)
				if l.kind != "" {
					to = to.With("scope", l.String())
				}
				title = html.A(html.Href(to), title)
			}
			side := html.T("ui.rules.over")
			if m.Under {
				side = html.T("ui.rules.under")
			}
			rows = append(rows, html.Tr(html.DataAttr("metric", m.Name), html.DataAttr("scope", l.String()), html.Td(title), html.Td(side), value(t.Warning, m.Unit), value(t.Critical, m.Unit), html.Td(html.Class("number"), html.Data(q.format.Number(int64(t.MinimumCalls))))))
		}
		row(level{})
		for _, t := range set.Document().Trunks {
			if _, ok := set.Document().Metrics.Trunks[t.Name][m.Name]; ok && q.SeesTrunk(t.Name) {
				row(level{definitions.FromTrunk, t.Name})
			}
		}
	}
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "metrics-title"), html.Table(
		html.ID("metrics"), html.Aria("labelledby", "metrics-title"),
		html.THead(html.Tr(col(html.T("ui.rules.metric")), col(html.T("ui.rules.crossed")), col(html.T("ui.severity.warning")), col(html.T("ui.severity.critical")), colNumber(html.T("ui.rules.minimum_calls")))),
		html.TBody(rows...),
	))
}

// ruleOf finds what the page is about: a rule, or a metric.
func (q *request) ruleOf() (rule, metric int, err error) {
	id := q.vars["rule"]
	if name, ok := strings.CutPrefix(id, metricRule); ok {
		metric = definitions.MetricIndex(name)
		if metric >= 0 {
			return -1, metric, nil
		}
	} else if rule = definitions.RuleIndex(id); rule >= 0 {
		return rule, -1, nil
	}
	return -1, -1, errcode.New(errcode.DefinitionNotFound, id)
}

// where reads the level of a form or an address, which has to exist.
func (q *request) where(text string, metric bool) (level, error) {
	l, ok := levelOf(text)
	d := q.InUse().Document()
	switch l.kind {
	case definitions.FromProfile:
		ok = ok && !metric && slices.ContainsFunc(d.Profiles, func(p definitions.Profile) bool { return p.Name == l.name })
	case definitions.FromTenant:
		ok = ok && !metric && slices.ContainsFunc(d.Tenants, func(t definitions.Tenant) bool { return t.Name == l.name })
	case definitions.FromNode:
		ok = ok && !metric
	case definitions.FromTrunk:
		ok = ok && slices.ContainsFunc(d.Trunks, func(t definitions.Trunk) bool { return t.Name == l.name })
	}
	if !ok {
		return l, errcode.New(errcode.DefinitionNotFound, text)
	}
	return l, nil
}

// typed is a form that was not saved: what it had, and why.
type typed struct {
	values url.Values
	err    error
	x      api.Refusal
}

func rulePage(q *request) error { return q.ruleView(http.StatusOK, q.params.Get("scope"), nil) }

func (q *request) ruleView(status int, scope string, sent *typed) error {
	rule, metric, err := q.ruleOf()
	if err != nil {
		return err
	}
	l, err := q.where(scope, metric >= 0)
	if err != nil {
		return err
	}
	set := q.InUse()
	var fields []html.Part
	var title html.Text
	about := html.Group()
	if metric >= 0 {
		title, fields = html.T(viewMetricNames[definitions.ViewMetrics[metric].Name]), q.metricFields(set, metric, l, sent)
	} else {
		t := &rules.Texts[rule]
		title, fields = html.T(t.Name), q.ruleInputs(set, rule, l, sent)
		about = html.Dl(html.Class("pairs"), html.Dt(html.T("ui.rules.what")), html.Dd(html.T(t.What)), html.Dt(html.T("ui.rules.needs")), html.Dd(html.T(t.Needs)))
	}
	var said html.Part = q.saved(html.T("ui.rules.kept"))
	if sent != nil {
		parts := []html.Part{html.ID("why"), html.Role("alert"), q.why(&sent.x)}
		if errcode.Is(sent.err, errcode.DefinitionsChanged) {
			parts = append(parts, q.changedBy())
		}
		said = html.Div(append(parts, q.notAccepted(sent.err))...)
	}
	path := q.to("/rules/{rule}", q.vars["rule"])
	version := strconv.FormatInt(set.Document().Version, 10)
	if sent != nil && !errcode.Is(sent.err, errcode.DefinitionsChanged) {
		version = sent.values.Get("version") // nobody has seen a newer one
	}
	form := []html.Part{
		html.Class("card body form"), html.ID("rule"), html.Method("post"), html.Action(path),
		html.Input(html.Type("hidden"), html.Name("version"), html.Value(version)),
		html.Input(html.Type("hidden"), html.Name("scope"), html.Value(l.String())),
		html.P(html.ID("scope-in-use"), html.T("ui.rules.scope.now", l.text().In(q.loc))), about,
	}
	form = append(form, fields...)
	form = append(form, html.Div(
		html.Class("actions"),
		html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.preferences.save")),
		html.Button(html.Type("submit"), html.Name("return"), html.Value("1"), html.ID("return"), html.T("ui.rules.return")),
		html.A(html.Class("button"), html.Href(q.to("/rules")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.rules.back")),
	))
	confirm := html.Group()
	if l.kind == "" {
		name, value := "rule", q.vars["rule"]
		if metric >= 0 {
			name, value = "metric", definitions.ViewMetrics[metric].Name
		}
		confirm = html.Div(html.Class("card body form"), html.P(html.T("ui.rules.confirm.about")), q.confirmForm("confirm", name, value, html.T("ui.rules.confirm.one")))
	}
	return q.show(status, view{title: html.T("ui.rules.one", title.In(q.loc)), body: []html.Part{said, html.Form(form...), confirm, q.scopes(l, metric >= 0)}})
}

// changedBy says who saved the definitions that are in use now, and when.
func (q *request) changedBy() html.Node {
	d, when := q.InUse().Document(), "–"
	if d.ChangedAt != nil {
		when = q.format.Time(*d.ChangedAt)
	}
	return html.P(html.ID("changed-by"), html.T("ui.rules.changed", d.ChangedBy, when))
}

// notAccepted lists every value that was refused.
func (q *request) notAccepted(err error) html.Node {
	list, ok := errors.AsType[definitions.Errors](err)
	if !ok {
		return html.Group()
	}
	return html.Ul(html.ID("not-accepted"), html.Each(list, func(e definitions.Error) html.Node {
		return html.Li(html.Code(html.Data(e.Path)), html.Data(" "), html.Data(e.Localized(q.loc)))
	}))
}

// everyScope are the nodes, seen or with values of their own, and the trunks.
func (q *request) everyScope() (list []level) {
	d := q.InUse().Document()
	seen := map[string]bool{}
	for _, n := range q.Nodes().Nodes {
		seen[n.ID] = true
	}
	for _, o := range d.Overrides {
		if o.Scope.Node != "" {
			seen[o.Scope.Node] = true
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		list = append(list, level{definitions.FromNode, n})
	}
	for _, t := range d.Trunks {
		list = append(list, level{definitions.FromTrunk, t.Name})
	}
	return list
}

// scopes leads to the same rule at another level.
func (q *request) scopes(now level, metric bool) html.Node {
	d := q.InUse().Document()
	var list []level
	if !metric {
		for _, p := range d.Profiles {
			list = append(list, level{definitions.FromProfile, p.Name})
		}
		for _, t := range d.Tenants {
			list = append(list, level{definitions.FromTenant, t.Name})
		}
		list = append(list, q.everyScope()...)
	} else {
		for _, t := range d.Trunks {
			list = append(list, level{definitions.FromTrunk, t.Name})
		}
	}
	if len(list) == 0 {
		return html.Group()
	}
	return html.Form(
		html.Class("card body form"), html.ID("scopes"), html.Method("get"), html.Action(q.to("/rules/{rule}", q.vars["rule"])),
		html.P(html.Class("secondary"), html.T("ui.rules.scope.about")),
		html.Div(
			html.Class("line"),
			html.Div(html.Class("field"), html.Label(html.For("scope"), html.T("ui.rules.scope")), html.Select(
				html.ID("scope"), html.Name("scope"), html.Option(html.Value(""), html.T("ui.origin.installation")),
				html.Each(list, func(l level) html.Node {
					return html.Option(html.Value(l.String()), html.If(l == now, html.Selected), l.text())
				}),
			)),
			html.Button(html.Type("submit"), html.T("ui.rules.scope.open")),
		),
	)
}

// inputField is a field of a rule: what it takes, what it is without a value
// here, and, when somebody else changed it, what is saved now.
func (q *request) inputField(id string, label html.Text, control html.Node, without html.Text, now string, sent *typed) html.Node {
	parts := []html.Part{html.Class("field about"), html.Label(html.For(id), label), control, html.P(html.ID(id+"-about"), html.Class("caption"), without)}
	if sent != nil && errcode.Is(sent.err, errcode.DefinitionsChanged) {
		parts = append(parts, html.P(html.Class("saved-now"), html.ID(id+"-now"), html.T("ui.rules.now", cmp.Or(now, "–"))))
	}
	return html.Div(parts...)
}

func (t *typed) why() error {
	if t == nil {
		return nil
	}
	return t.err
}

// text returns the value of a field: what was typed, or what is saved.
func (t *typed) text(name, saved string) string {
	if t == nil || t.values.Has("remove") { // there were no fields
		return saved
	}
	return t.values.Get(name)
}

// refused tells whether the value of a field was not accepted.
func (t *typed) refused(name string) html.Part {
	if t == nil {
		return nil
	}
	list, _ := errors.AsType[definitions.Errors](t.err)
	if !slices.ContainsFunc(list, func(e definitions.Error) bool { return strings.HasSuffix(e.Path, "."+name) }) {
		return nil
	}
	return html.Aria("invalid", "true")
}

type option struct {
	value string
	text  html.Text
}

func options(id, now string, list []option, more ...html.Part) html.Node {
	parts := append([]html.Part{html.ID(id), html.Name(id), html.Aria("describedby", id+"-about")}, more...)
	for _, o := range list {
		parts = append(parts, html.Option(html.Value(o.value), html.If(o.value == now, html.Selected), o.text))
	}
	return html.Select(parts...)
}

// number writes a number as a form takes it, in every language the same.
func number(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func (q *request) ruleInputs(set *definitions.Set, i int, l level, sent *typed) []html.Part {
	r, below := &definitions.Rules[i], l.below(set, i)
	c := l.changes(set.Document(), false)[r.ID]
	without := func(value string, o definitions.Origin) html.Text {
		return html.T("ui.rules.without", value, originText(o).In(q.loc))
	}
	nothing := option{"", html.T("ui.rules.not_here")}
	onoff := map[bool]string{true: "on", false: "off"}
	enabled := ""
	if c.Enabled != nil {
		enabled = onoff[*c.Enabled]
	}
	named := func(v string) string {
		switch v {
		case "on", "off":
			return q.enabledText(v == "on").In(q.loc)
		case "":
			return ""
		}
		return severityName(v).In(q.loc)
	}
	severities := []option{nothing}
	for _, s := range []string{"info", "notice", "warning", "critical"} {
		severities = append(severities, option{s, severityName(s)})
	}
	line := []html.Part{
		html.Class("line top"),
		q.inputField("enabled", html.T("ui.rules.state"), options("enabled", sent.text("enabled", enabled), []option{nothing, {"on", html.T("ui.rules.on")}, {"off", html.T("ui.rules.off")}}), without(q.enabledText(below.Enabled).In(q.loc), below.EnabledOrigin), named(enabled), sent),
		q.inputField("severity", html.T("ui.rules.severity"), options("severity", sent.text("severity", c.Severity), severities, sent.refused("severity")), without(severityName(below.Severity.Value.String()).In(q.loc), below.Severity.Origin), named(c.Severity), sent),
	}
	for j := range r.Params {
		p, b := &r.Params[j], below.Params[j]
		now, saved := "", ""
		if v, ok := c.Parameters[p.Name]; ok {
			n, _ := p.Read(v)
			now, saved = q.parameter(p, n), number(n)
			if p.Kind == definitions.Choice || p.Kind == definitions.Flag {
				saved = choiceOf(p, n)
			}
		}
		var control html.Node
		about := without(q.parameter(p, b.Value), b.Origin)
		switch p.Kind {
		case definitions.Choice, definitions.Flag:
			list := []option{nothing}
			for n := range max(len(p.Options), 2) {
				list = append(list, option{choiceOf(p, float64(n)), html.Data(q.parameter(p, float64(n)))})
			}
			control = options(p.Name, sent.text(p.Name, saved), list, sent.refused(p.Name))
		default:
			control = html.Input(html.ID(p.Name), html.Name(p.Name), html.Type("text"), html.InputMode("decimal"), html.AutoComplete("off"), html.Value(sent.text(p.Name, saved)), html.Aria("describedby", p.Name+"-about"), sent.refused(p.Name))
			about = html.T("ui.rules.without.between", about.In(q.loc), q.limit(p.Min, p.Unit), q.limit(p.Max, p.Unit))
		}
		line = append(line, q.inputField(p.Name, html.T(rules.Parameters[p.Name]), control, about, now, sent))
	}
	return []html.Part{html.P(html.Class("secondary"), html.T("ui.rules.fields.about")), html.Div(line...)}
}

func choiceOf(p *definitions.Param, v float64) string {
	if p.Kind == definitions.Flag {
		return map[bool]string{true: "on", false: "off"}[v != 0]
	}
	return p.Options[int(v)]
}

func (q *request) metricFields(set *definitions.Set, i int, l level, sent *typed) []html.Part {
	m, d := &definitions.ViewMetrics[i], set.Document()
	c := d.Metrics.All[m.Name]
	if l.kind != "" {
		c = d.Metrics.Trunks[l.name][m.Name]
	}
	rest := d.Clone()
	putMetric(rest, l, m.Name, definitions.MetricChange{})
	below := definitions.Compile(rest).Metric(i, l.name)
	field := func(name string, label html.Text, v *float64, b definitions.Threshold, unit string, low, high float64) html.Node {
		now, saved := "", ""
		if v != nil {
			now, saved = q.quantity(*v, unit), number(*v)
		}
		value := html.T("ui.rules.none").In(q.loc)
		if b.Value != nil {
			value = q.quantity(*b.Value, unit)
		}
		return q.inputField(name, label,
			html.Input(html.ID(name), html.Name(name), html.Type("text"), html.InputMode("decimal"), html.AutoComplete("off"), html.Value(sent.text(name, saved)), html.Aria("describedby", name+"-about"), sent.refused(name)),
			html.T("ui.rules.without.between", html.T("ui.rules.without", value, originText(b.Origin).In(q.loc)).In(q.loc), q.limit(low, unit), q.limit(high, unit)), now, sent)
	}
	var few *float64
	if c.MinimumCalls != nil {
		few = new(float64(*c.MinimumCalls))
	}
	origin := definitions.Origin{Kind: definitions.FromProduct}
	if l.kind != "" && d.Metrics.All[m.Name].MinimumCalls != nil {
		origin.Kind = definitions.FromInstallation
	}
	side := html.T("ui.rules.metric.over")
	if m.Under {
		side = html.T("ui.rules.metric.under")
	}
	return []html.Part{html.P(html.Class("secondary"), side), html.P(html.Class("secondary"), html.T("ui.rules.fields.about")), html.Div(
		html.Class("line top"),
		field("warning", html.T("ui.severity.warning"), c.Warning, below.Warning, m.Unit, m.Min, m.Max), field("critical", html.T("ui.severity.critical"), c.Critical, below.Critical, m.Unit, m.Min, m.Max),
		field("minimum_calls", html.T("ui.rules.minimum_calls"), few, definitions.Threshold{Value: new(float64(below.MinimumCalls)), Origin: origin}, "", 1, definitions.MaxMinimumCalls),
	)}
}

// putMetric gives a level the thresholds of a metric, or none.
func putMetric(d *definitions.Document, l level, name string, c definitions.MetricChange) {
	list := &d.Metrics.All
	if l.kind != "" {
		if d.Metrics.Trunks == nil {
			d.Metrics.Trunks = map[string]map[string]definitions.MetricChange{}
		}
		m := d.Metrics.Trunks[l.name]
		list = &m
		defer func() {
			if d.Metrics.Trunks[l.name] = m; len(m) == 0 {
				delete(d.Metrics.Trunks, l.name)
			}
			if len(d.Metrics.Trunks) == 0 {
				d.Metrics.Trunks = nil
			}
		}()
	}
	if c == (definitions.MetricChange{}) {
		delete(*list, name)
		return
	}
	if *list == nil {
		*list = map[string]definitions.MetricChange{}
	}
	(*list)[name] = c
}

// numberOf reads what a person wrote, with a point or a comma. What is no
// number goes on as it is, and the validation says so.
func numberOf(text string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(text), ",", ".", 1), 64)
	return v, err == nil
}

func saveRule(q *request) error {
	rule, metric, err := q.ruleOf()
	if err != nil {
		return err
	}
	l, err := q.where(q.form.Get("scope"), metric >= 0)
	if err != nil {
		return err
	}
	d := q.InUse().Document().Clone()
	back := q.form.Has("return")
	var wrong definitions.Errors
	if metric >= 0 {
		var c definitions.MetricChange
		m := &definitions.ViewMetrics[metric]
		read := func(name string) *float64 {
			text := strings.TrimSpace(q.form.Get(name))
			if back || text == "" {
				return nil
			}
			v, ok := numberOf(text)
			if !ok {
				wrong = append(wrong, definitions.Error{Path: "metrics." + m.Name + "." + name, Key: i18n.Key("definitions.error.number")})
			}
			return &v
		}
		c.Warning, c.Critical = read("warning"), read("critical")
		if v := read("minimum_calls"); v != nil {
			if n := int(*v); float64(n) == *v {
				c.MinimumCalls = &n
			} else {
				wrong = append(wrong, definitions.Error{Path: "metrics." + m.Name + ".minimum_calls", Key: i18n.Key("definitions.error.whole"), Args: []any{"1", strconv.Itoa(definitions.MaxMinimumCalls)}})
			}
		}
		putMetric(d, l, m.Name, c)
	} else {
		var c definitions.RuleChange
		r := &definitions.Rules[rule]
		if !back {
			if v := q.form.Get("enabled"); v != "" {
				c.Enabled = new(v == "on")
			}
			c.Severity = q.form.Get("severity")
			for j := range r.Params {
				p := &r.Params[j]
				text := strings.TrimSpace(q.form.Get(p.Name))
				if text == "" {
					continue
				}
				var v any = text
				if n, ok := numberOf(text); ok && (p.Kind == definitions.Number || p.Kind == definitions.Count) {
					v = n
				} else if p.Kind == definitions.Flag {
					v = text == "on"
				}
				if c.Parameters == nil {
					c.Parameters = map[string]any{}
				}
				c.Parameters[p.Name] = v
			}
		}
		l.put(d, r.ID, c)
	}
	err = wrong.Err()
	if err == nil {
		err = q.change(d)
	}
	if err != nil {
		return q.notChanged(err, func(status int, sent *typed) error { return q.ruleView(status, l.String(), sent) })
	}
	to := q.to("/rules/{rule}", q.vars["rule"])
	if l.kind != "" {
		to = to.With("scope", l.String())
	}
	return q.redirect(to.With("saved", "1"))
}

// change saves a document over the version that the form showed.
func (q *request) change(d *definitions.Document) error {
	version, err := strconv.ParseInt(q.form.Get("version"), 10, 64)
	if err != nil {
		return errcode.New(errcode.DefinitionsChanged)
	}
	_, err = q.ChangeDefinitions(version, d, false)
	return err
}

// notChanged shows a form again with what was typed. Other errors have the
// page of errors.
func (q *request) notChanged(err error, again func(status int, sent *typed) error) error {
	if !errcode.Is(err, errcode.DefinitionsInvalid) && !errcode.Is(err, errcode.DefinitionsLimit) && !errcode.Is(err, errcode.DefinitionsChanged) {
		return err
	}
	x := q.refusal(err)
	return again(x.Status, &typed{q.form, err, x})
}

var confirmFields = []string{"version", "rule", "metric", "all"}

func confirmRules(q *request) error {
	version, err := strconv.ParseInt(q.form.Get("version"), 10, 64)
	if err != nil {
		err = errcode.New(errcode.DefinitionsChanged)
	} else {
		_, err = q.ConfirmDefinitions(api.ConfirmRequest{Version: version, Rule: q.form.Get("rule"), Metric: q.form.Get("metric"), All: q.form.Get("all") != ""})
	}
	if errcode.Is(err, errcode.DefinitionsChanged) {
		x := q.refusal(err)
		return q.rulesView(x.Status, &x, nil)
	}
	if err != nil {
		return err
	}
	return q.redirect(q.to("/rules").With("saved", "1"))
}

var profileFields = []string{"version", "action", "profile", "name", "from", "default", "maximum", "suggestions"}

func profilesPage(q *request) error { return q.profilesView(http.StatusOK, nil) }

func (q *request) profilesView(status int, sent *typed) error {
	set := q.InUse()
	d := set.Document()
	var said html.Part = q.saved(html.T("ui.rules.kept"))
	if sent != nil {
		said = html.Div(html.ID("why"), html.Role("alert"), q.why(&sent.x), q.notAccepted(sent.err))
	}
	form := func(action string, parts ...html.Part) html.Node {
		return html.Form(append([]html.Part{
			html.Class("form"), html.ID(action), html.Method("post"), html.Action(q.to("/rules/profiles")),
			html.Input(html.Type("hidden"), html.Name("version"), html.Value(strconv.FormatInt(d.Version, 10))), html.Input(html.Type("hidden"), html.Name("action"), html.Value(action)),
		}, parts...)...)
	}
	typedIn := func(action string) *typed {
		if sent != nil && sent.values.Get("action") == action {
			return sent
		}
		return nil
	}
	profiles := func(id, name, now string) html.Node {
		return html.Select(html.ID(id), html.Name(name), html.Each(set.Profiles(), func(p string) html.Node {
			return html.Option(html.Value(p), html.If(p == now, html.Selected), html.Data(p))
		}))
	}
	submit := func(t html.Text) html.Node { return html.P(html.Button(html.Type("submit"), t)) }
	card := func(title html.Text, about html.Text, parts ...html.Part) html.Node {
		return html.Div(html.Class("card"), html.Header(html.H2(title)), html.Div(append([]html.Part{html.Class("body form"), html.P(html.Class("secondary"), about)}, parts...)...))
	}

	cloned := html.Part(html.P(html.ID("no-clones"), html.T("ui.profiles.none")))
	if len(d.Profiles) > 0 {
		cloned = html.Ul(html.ID("clones"), html.Class("outcomes"), html.Each(d.Profiles, func(p definitions.Profile) html.Node {
			l := level{definitions.FromProfile, p.Name}
			return html.Li(
				html.DataAttr("profile", p.Name), html.B(html.Data(p.Name)), html.Data(" "), html.Span(html.Class("caption"), html.T("ui.profiles.base", p.Base)),
				html.Details(html.Summary(html.T("ui.profiles.rules", strconv.Itoa(len(p.Rules)))), html.Ul(html.Each(definitions.Rules, func(r definitions.Rule) html.Node {
					_, own := p.Rules[r.ID]
					return html.Li(html.A(html.Href(q.to("/rules/{rule}", r.ID).With("scope", l.String())), ruleName(r.ID)), html.If(own, html.Span(html.Class("caption"), html.Data(" "), html.T("ui.profiles.changed"))))
				}))),
				html.If(p.Name != set.Profile(), html.Form(
					html.Method("post"), html.Action(q.to("/rules/profiles")), html.Input(html.Type("hidden"), html.Name("version"), html.Value(strconv.FormatInt(d.Version, 10))),
					html.Input(html.Type("hidden"), html.Name("action"), html.Value("delete")), html.Input(html.Type("hidden"), html.Name("profile"), html.Value(p.Name)),
					html.Button(html.Type("submit"), html.T("ui.profiles.delete"), html.Span(html.Class("unseen"), html.Data(" "+p.Name))),
				)),
			)
		}))
	}

	clone, limits := typedIn("clone"), typedIn("assistance")
	a := set.Assistance()
	least, most, offered := a.Default, a.Maximum, a.Suggestions
	if limits != nil {
		least, most, offered = limits.values.Get("default"), limits.values.Get("maximum"), limits.values.Has("suggestions")
	}
	levels := func(id, now string) html.Node {
		return html.Select(html.ID(id), html.Name(id), limits.refused(id), html.Each(definitions.Levels, func(l string) html.Node {
			return html.Option(html.Value(l), html.If(l == now, html.Selected), html.T(levelNames[l]))
		}))
	}
	field := func(id string, label html.Text, control html.Node) html.Node {
		return html.Div(html.Class("field"), html.Label(html.For(id), label), control)
	}
	return q.show(status, view{title: html.T("ui.profiles.title"), body: []html.Part{
		said,
		card(html.T("ui.profiles.active"), html.T("ui.profiles.active.about"), form("use", field("active", html.T("ui.profile"), profiles("active", "profile", set.Profile())), submit(html.T("ui.profiles.use")))),
		card(html.T("ui.profiles.own"), html.T("ui.profiles.own.about"), cloned, form("clone",
			html.Div(
				html.Class("line top"), field("from", html.T("ui.profiles.from"), profiles("from", "from", clone.text("from", set.Profile()))),
				field("name", html.T("ui.profiles.name"), html.Input(html.ID("name"), html.Name("name"), html.Type("text"), html.Value(clone.text("name", "")), html.MaxLength(64), html.AutoComplete("off"), html.Required, clone.refused("name"))),
			),
			submit(html.T("ui.profiles.clone")))),
		card(html.T("ui.preferences.assistance"), html.T("ui.profiles.assistance.about"), form("assistance",
			html.Div(html.Class("line top"), field("default", html.T("ui.profiles.default"), levels("default", least)), field("maximum", html.T("ui.profiles.maximum"), levels("maximum", most))),
			html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("suggestions"), html.Value("on"), html.If(offered, html.Checked)), html.T("ui.profiles.suggestions")),
			submit(html.T("ui.preferences.save")))),
		html.P(html.A(html.Class("button"), html.Href(q.to("/rules")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.rules.back"))),
	}})
}

func saveProfiles(q *request) error {
	d, f := q.InUse().Document().Clone(), q.form
	at := func(name string) int {
		return slices.IndexFunc(d.Profiles, func(p definitions.Profile) bool { return p.Name == name })
	}
	known := func(name string) error {
		if !slices.Contains(q.InUse().Profiles(), name) {
			return errcode.New(errcode.DefinitionNotFound, name)
		}
		return nil
	}
	var err error
	switch f.Get("action") {
	case "use":
		if err = known(f.Get("profile")); err == nil {
			d.Profile = f.Get("profile")
		}
	case "clone":
		if err = known(f.Get("from")); err == nil {
			p := definitions.Profile{Base: f.Get("from")}
			if i := at(p.Base); i >= 0 {
				p = d.Clone().Profiles[i]
			}
			p.Name = strings.TrimSpace(f.Get("name"))
			d.Profiles = append(d.Profiles, p)
		}
	case "delete":
		i := at(f.Get("profile"))
		if i < 0 {
			err = errcode.New(errcode.DefinitionNotFound, f.Get("profile"))
		} else {
			d.Profiles = slices.Delete(d.Profiles, i, i+1)
		}
	case "assistance":
		d.Assistance = definitions.Assistance{Default: f.Get("default"), Maximum: f.Get("maximum"), Suggestions: new(f.Has("suggestions"))}
	default:
		err = errcode.New(errcode.DefinitionNotFound, f.Get("action"))
	}
	if err != nil {
		return err
	}
	if err := q.change(d); err != nil {
		return q.notChanged(err, q.profilesView)
	}
	return q.redirect(q.to("/rules/profiles").With("saved", "1"))
}
