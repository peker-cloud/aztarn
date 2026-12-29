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

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The alert rules with their present values, for whoever sees everything, and
// their switches, for who manages them (009 FR-003, FR-014, FR-026).

var alertReasons = map[string]string{
	alerts.ReasonMemory: i18n.Key("ui.alerts.reason.memory"), alerts.ReasonWeeks: i18n.Key("ui.alerts.reason.weeks"),
	alerts.ReasonStorage: i18n.Key("ui.alerts.reason.storage"), alerts.ReasonMissingObject: i18n.Key("ui.alerts.reason.missing_object"),
}

var alertDivisions = map[string]string{
	definitions.ByAll: i18n.Key("ui.alerts.by.all"), definitions.ByTrunk: i18n.Key("ui.alerts.by.trunk"), definitions.ByNode: i18n.Key("ui.alerts.by.node"),
	definitions.ByTenant: i18n.Key("ui.alerts.by.tenant"), definitions.ByDestination: i18n.Key("ui.alerts.by.destination"),
}

func alertRulesPage(q *request) error { return q.alertRulesView(http.StatusOK, nil) }

func (q *request) alertRulesView(status int, x *api.Refusal) error {
	list, version := q.AlertRules()
	manage := q.may(manageAlerts)
	body := []html.Part{q.alertPages(), q.saved(html.T("ui.alerts.rules.kept")), q.setupOffer()}
	if x != nil {
		body = append(body, html.Div(html.ID("why"), html.Role("alert"), q.why(x)))
	}
	body = append(body, html.P(html.Class("secondary"), html.T("ui.alerts.rules.about")))
	if id := q.params.Get("rule"); id != "" {
		i := slices.IndexFunc(list, func(r api.AlertRuleNow) bool { return r.ID == id })
		if i < 0 {
			return errcode.New(errcode.AlertNotFound)
		}
		body = append(body, q.ruleObjects(&list[i]))
	}
	head := []html.Part{html.H2(html.ID("alert-rules-title"), html.T("ui.alerts.rules.count", q.format.Number(int64(len(list))))), html.A(html.Class("button"), html.Href(q.to("/alerts/rules")), html.Icon("refresh"), html.T("ui.system.again"))}
	if manage {
		head = append(head, html.A(html.Class("button primary"), html.ID("add"), html.Href(q.to("/alerts/rules/edit")), html.Icon("plus"), html.T("ui.alerts.rules.add")))
	}
	var table html.Node = html.Div(html.Class("empty"), html.P(html.T("ui.alerts.rules.none")))
	if len(list) > 0 {
		table = q.alertRuleTable(list, version, manage)
	}
	body = append(body, html.Div(html.Class("card"), html.Header(head...), table))
	return q.show(status, view{title: html.T("ui.alerts.rules.title"), body: body})
}

func (q *request) alertRuleTable(list []api.AlertRuleNow, version int64, manage bool) html.Node {
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "alert-rules-title"), html.Table(
		html.ID("alert-rules"), html.Aria("labelledby", "alert-rules-title"),
		html.THead(html.Tr(col(html.T("ui.alerts.rule")), col(html.T("ui.alerts.threshold")), col(html.T("ui.alerts.now")), col(html.T("ui.alerts.state")), col(html.T("ui.alerts.destinations")), html.If(manage, col(html.T("ui.alerts.actions"))))),
		html.TBody(html.Each(list, func(r api.AlertRuleNow) html.Node {
			name := html.Node(html.B(html.Data(r.Name)))
			if manage {
				name = html.A(html.Href(q.to("/alerts/rules/edit").With("rule", r.ID)), name)
			}
			sent := html.Node(html.Span(html.Class("secondary"), html.T("ui.alerts.rules.nobody")))
			if len(r.Destinations) > 0 {
				sent = html.Data(strings.Join(r.Destinations, ", "))
			}
			row := []html.Part{
				html.DataAttr("rule", r.ID),
				html.Td(html.Class("wide"), name, html.Span(html.Class("caption block"), html.Data(q.whatRule(&r.AlertRule)))),
				html.Td(q.thresholdsOf(&r.AlertRule)), html.Td(q.valueNow(&r)), html.Td(q.stateOf(&r)...), html.Td(sent),
			}
			if manage {
				do, text := "enable", html.T("ui.alerts.enable")
				if r.Enabled {
					do, text = "disable", html.T("ui.alerts.disable")
				}
				row = append(row, html.Td(html.Span(html.Class("caption block"), q.enabledText(r.Enabled)), q.ruleAction(r.ID, version, do, text, r.Name)))
			}
			return html.Tr(row...)
		})),
	))
}

func (q *request) ruleAction(id string, version int64, do string, text html.Text, name string) html.Node {
	return html.Form(html.Method("post"), html.Action(q.to("/alerts/rules/{id}/action", id)), hidden("version", strconv.FormatInt(version, 10)), hidden("do", do),
		html.Button(html.Type("submit"), text, html.If(name != "", html.Span(html.Class("unseen"), html.Data(" "+name)))))
}

func (q *request) seconds(d time.Duration) string { return q.alertTexts().Period(d) }

// whatRule says in a line what a rule measures.
func (q *request) whatRule(r *definitions.AlertRule) string {
	t, p := q.alertTexts(), &r.Parameters
	what := t.Type(r.Type)
	switch {
	case r.Type == definitions.AlertMetric:
		what = t.Name(p.Metric)
	case definitions.TypeOf(r.Type) != nil && definitions.TypeOf(r.Type).Compares():
		what += ": " + t.Name(p.Metric)
	}
	if v, ok := r.Measured(); ok && v.Percentile {
		what += " p" + strconv.Itoa(p.PercentileInUse())
	}
	if len(p.Codes) > 0 {
		what += " " + strings.Join(p.Codes, ", ")
	}
	if p.Finding != "" {
		what += ": " + ruleName(p.Finding).In(q.loc)
	}
	parts := []string{what}
	if by := r.Division(); by != "" {
		parts = append(parts, named(alertDivisions, by).In(q.loc))
	}
	basis := r.Basis()
	parts = append(parts, named(alertBases, string(basis)).In(q.loc))
	if basis == definitions.BasisEnded || basis == definitions.BasisStarted {
		parts = append(parts, html.T("ui.alerts.rules.window", q.seconds(r.WindowTime())).In(q.loc))
	}
	if n := r.Calls(); n > 0 {
		parts = append(parts, html.T("ui.alerts.rules.calls", q.format.Number(int64(n))).In(q.loc))
	}
	if s := q.limitsOf(&r.Limits); s != "" {
		parts = append(parts, s)
	}
	return strings.Join(parts, " · ")
}

func (q *request) limitsOf(l *definitions.AlertLimits) string {
	if l.Query != "" {
		return html.T("ui.alerts.rules.only", l.Query).In(q.loc)
	}
	var names []string
	for _, n := range l.Tenants {
		names = append(names, q.tenantName(n))
	}
	for _, n := range l.Trunks {
		names = append(names, q.trunkName(n))
	}
	names = append(append(names, l.Nodes...), l.Destinations...)
	if len(names) == 0 {
		return ""
	}
	if n := len(names) - 5; n > 0 {
		names = append(names[:5], "+"+q.format.Number(int64(n)))
	}
	return html.T("ui.alerts.rules.only", strings.Join(names, ", ")).In(q.loc)
}

// setSeverity is the severity that a rule gives, which nothing has now: it
// has no color.
func setSeverity(s string) html.Node { return html.Span(html.Class("crossed"), severityName(s)) }

// thresholdsOf are those that an administrator set, with the severity that
// each one gives.
func (q *request) thresholdsOf(r *definitions.AlertRule) html.Node {
	t, typ := q.alertTexts(), definitions.TypeOf(r.Type)
	if typ == nil {
		return absent()
	}
	if !typ.Value {
		value := ""
		if typ.Limit != "" {
			value = " " + t.Quantity(r.LimitInUse(), typ.Unit, "")
		}
		return html.Span(setSeverity(r.AlertSeverity()), html.Data(value))
	}
	v, _ := r.Threshold()
	metric := ""
	if r.Type == definitions.AlertMetric {
		metric = r.Parameters.Metric
	}
	var parts []html.Part
	for _, x := range []struct {
		severity string
		value    *float64
	}{{"warning", r.Warning}, {"critical", r.Critical}} {
		if x.value == nil {
			continue
		}
		sign := " > "
		if v.Under {
			sign = " < "
		}
		parts = append(parts, html.Div(setSeverity(x.severity), html.Data(sign+t.Quantity(*x.value, v.Unit, metric))))
	}
	return html.Div(parts...)
}

// present writes a present value of a rule.
func (q *request) present(r *definitions.AlertRule, v *alerts.Value) html.Node {
	if v == nil {
		return absent()
	}
	t, metric := q.alertTexts(), ""
	if r.Type == definitions.AlertMetric {
		metric = r.Parameters.Metric
	}
	parts := []html.Part{html.Data(t.Quantity(v.Value, v.Unit, metric))}
	if v.Usual != nil {
		parts = append(parts, html.Span(html.Class("caption block"), html.T("ui.alerts.usual", q.format.Decimal(*v.Usual, 1))))
	}
	if r.Basis() == definitions.BasisEnded {
		parts = append(parts, html.Span(html.Class("caption block"), html.T("ui.alerts.of", q.format.Number(v.Calls))))
	}
	return html.Span(parts...)
}

// valueNow is the present value of a rule about one object, and how many
// objects it has when there are more.
func (q *request) valueNow(r *api.AlertRuleNow) html.Node {
	switch l := r.Now.Objects; {
	case len(l) == 0:
		return absent()
	case len(l) == 1:
		return html.Div(q.present(&r.AlertRule, l[0].Value), html.Span(html.Class("caption block"), html.Data(q.alertObject(l[0].Object))))
	default:
		return html.A(html.Href(q.to("/alerts/rules").With("rule", r.ID).At("objects")), html.T("ui.alerts.rules.objects", q.format.Number(int64(len(l)))))
	}
}

func (q *request) stateOf(r *api.AlertRuleNow) []html.Part {
	s, f := &r.Now, q.format
	out := []html.Part{named(alertStates, s.State)}
	say := func(n html.Node) { out = append(out, html.Span(html.Class("caption block"), n)) }
	if s.Reason != "" {
		say(named(alertReasons, s.Reason))
	}
	if s.State == alerts.StateCollecting && !s.From.IsZero() {
		say(html.T("ui.alerts.rules.from", f.Time(s.From)))
	}
	if s.State == alerts.StateOutsideSchedule && !s.Next.IsZero() {
		say(html.T("ui.alerts.rules.next", f.Time(s.Next)))
	}
	if len(s.Gone) > 0 {
		say(html.T("ui.alerts.rules.gone", strings.Join(s.Gone, ", ")))
	}
	if t := definitions.TypeOf(r.Type); t != nil && t.Weeks && r.Enabled && s.Weeks > 0 {
		say(html.T("ui.alerts.rules.weeks", strconv.Itoa(s.Weeks)))
	}
	if s.Active > 0 {
		say(html.A(html.Href(q.to("/alerts").With("rule", r.ID)), html.T("ui.alerts.rules.active", f.Number(int64(s.Active)))))
	}
	if s.Over > 0 {
		say(html.T("ui.alerts.over", f.Number(int64(s.Over))))
	}
	return out
}

// ruleObjects are the present values of a rule, one for each object.
func (q *request) ruleObjects(r *api.AlertRuleNow) html.Node {
	f := q.format
	head := html.Header(html.H2(html.ID("objects-title"), html.T("ui.alerts.rules.present", r.Name)))
	if len(r.Now.Objects) == 0 {
		return html.Div(html.Class("card"), html.ID("objects"), head, html.Div(html.Class("empty"), html.P(append([]html.Part{}, q.stateOf(r)...)...)))
	}
	return html.Div(html.Class("card"), html.ID("objects"), head,
		html.Div(html.Class("body"), html.P(html.Class("secondary"), html.Data(q.whatRule(&r.AlertRule))), q.thresholdsOf(&r.AlertRule)),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "objects-title"), html.Table(
			html.Aria("labelledby", "objects-title"),
			html.THead(html.Tr(col(html.T("ui.alerts.object")), col(html.T("ui.alerts.now")), col(html.T("ui.alerts.state")), col(html.T("ui.alerts.since")))),
			html.TBody(html.Each(r.Now.Objects, func(o alerts.ObjectState) html.Node {
				state := html.Node(named(alertStates, o.State))
				if o.Alert != "" {
					state = html.A(html.Href(q.to("/alerts/{id}", o.Alert)), state)
				}
				since := absent()
				if !o.Since.IsZero() {
					since = html.Data(f.Time(o.Since))
				}
				return html.Tr(html.DataAttr("object", o.Object.Name), html.Td(html.Data(q.alertObject(o.Object))), html.Td(q.present(&r.AlertRule, o.Value)), html.Td(state), html.Td(html.Class("time"), since))
			})),
		)))
}

// usedByAlerts says which rules are limited to something, beside what deletes
// it.
func (q *request) usedByAlerts(kind, name string) html.Part {
	names := q.InUse().Document().RulesUsing(kind, name)
	if len(names) == 0 {
		return nil
	}
	return html.P(html.ID("alert-rules-using"), html.T("ui.alerts.rules.using", strings.Join(names, ", ")))
}

// groupsOfAlerts says which destination groups have alert rules.
func (q *request) groupsOfAlerts() html.Part {
	doc := q.InUse().Document()
	var out, seen []string
	for _, d := range doc.Destinations {
		if names := doc.RulesUsing(definitions.ByDestination, d.Name); len(names) > 0 && !slices.Contains(seen, d.Name) {
			seen, out = append(seen, d.Name), append(out, d.Name+" ("+strings.Join(names, ", ")+")")
		}
	}
	if len(out) == 0 {
		return nil
	}
	return html.P(html.ID("alert-rules-using"), html.Class("caption"), html.T("ui.alerts.rules.using.groups", strings.Join(out, "; ")))
}

// shownAlertErrors are those that a form shows with what was typed.
var shownAlertErrors = []errcode.Code{
	errcode.DefinitionsChanged, errcode.DefinitionsInvalid, errcode.DefinitionsLimit, errcode.AlertRuleInvalid, errcode.AlertRuleExists, errcode.AlertRuleLimit,
	errcode.AlertDestinationTenants, errcode.AlertTenantsChange, errcode.AlertWithoutPreview, errcode.AlertBusy, errcode.APIStorageNotAvailable, errcode.SearchNoProgress, errcode.SearchRangeTooLong,
}

func shownAlertError(err error) bool {
	return slices.ContainsFunc(shownAlertErrors, func(c errcode.Code) bool { return errcode.Is(err, c) })
}

// formVersion is the version of the definitions that a form showed.
func (q *request) formVersion() (int64, error) {
	v, err := strconv.ParseInt(q.form.Get("version"), 10, 64)
	if err != nil {
		return 0, errcode.New(errcode.DefinitionsChanged)
	}
	return v, nil
}

func actOnAlertRule(q *request) error {
	id := q.vars["id"]
	version, err := q.formVersion()
	r := q.InUse().Document().AlertRule(id)
	if r == nil {
		return errcode.New(errcode.AlertNotFound)
	}
	if err == nil {
		switch do := q.form.Get("do"); do {
		case "delete":
			_, err = q.DeleteAlertRule(version, id)
		case "enable", "disable":
			x := *r
			x.Enabled = do == "enable"
			_, err = q.SaveAlertRule(version, x)
		default:
			return invalid("do is not enable, disable or delete")
		}
	}
	if err != nil {
		if !shownAlertError(err) {
			return err
		}
		x := q.refusal(err)
		return q.alertRulesView(x.Status, &x)
	}
	return q.redirect(q.to("/alerts/rules").With("saved", "1"))
}

// chooseType is the beginning of a new rule: one that comes with the product,
// or something else to measure.
func (q *request) chooseType() error {
	t := q.alertTexts()
	list := func(id string, title, about html.Text, system bool, more html.Part) html.Node {
		items := []html.Part{html.Class("body templates")}
		for _, x := range definitions.AlertTemplates() {
			if x.System != system {
				continue
			}
			items = append(items, html.Li(html.A(html.Href(q.to("/alerts/rules/edit").With("template", x.Name)), html.B(html.T(x.Title()))),
				html.P(html.Class("caption"), html.T(x.Text())), q.thresholdsOf(&x.Rule)))
		}
		return html.Div(html.Class("card"), html.ID(id), html.Header(html.H2(title), more), html.P(html.Class("body secondary"), about), html.Ul(items...))
	}
	var types []option
	for _, x := range definitions.AlertTypes {
		types = append(types, option{x.Name, html.Data(t.Type(x.Name))})
	}
	return q.show(http.StatusOK, view{title: html.T("ui.alerts.rules.add"), body: []html.Part{
		q.alertPages(),
		list("of-calls", html.T("ui.alerts.templates.calls"), html.T("ui.alerts.templates.calls.about"), false, nil),
		list("of-aztarn", html.T("ui.alerts.templates.system"), html.T("ui.alerts.templates.system.about"), true, html.A(html.Class("button"), html.Href(q.to("/alerts/setup")), html.T("ui.alerts.setup.open"))),
		html.Form(html.Class("card body form"), html.ID("other"), html.Method("get"), html.Action(q.to("/alerts/rules/edit")), html.H2(html.T("ui.alerts.templates.other")),
			html.Div(html.Class("line"), html.Div(html.Class("field"), html.Label(html.For("type"), html.T("ui.alerts.form.type")), html.Select(append([]html.Part{html.ID("type"), html.Name("type")}, optionNodes(types)...)...)),
				html.Button(html.Type("submit"), html.T("ui.alerts.templates.go")))),
	}})
}

func optionNodes(list []option) (out []html.Part) {
	for _, o := range list {
		out = append(out, html.Option(html.Value(o.value), o.text))
	}
	return out
}

func alertRulePage(q *request) error {
	id, template, typ := q.params.Get("rule"), q.params.Get("template"), q.params.Get("type")
	var r definitions.AlertRule
	switch {
	case id != "":
		x := q.InUse().Document().AlertRule(id)
		if x == nil {
			return errcode.New(errcode.AlertNotFound)
		}
		r = *x
	case template != "":
		x := definitions.AlertTemplateOf(template)
		if x == nil {
			return errcode.New(errcode.AlertNotFound)
		}
		r = x.Rule
		r.Name, r.Enabled = html.T(x.Title()).In(q.loc), true
	case typ != "":
		if definitions.TypeOf(typ) == nil {
			return errcode.New(errcode.AlertNotFound)
		}
		r = definitions.AlertRule{Type: typ, Enabled: true}
		if t := definitions.TypeOf(typ); slices.Contains(t.Params, "metric") {
			r.Parameters.Metric = definitions.AlertValues[0].Name
		}
	default:
		return q.chooseType()
	}
	return q.alertRuleView(http.StatusOK, &r, nil, nil)
}

// typedRule reads the form, or shows it again.
func (q *request) typedRule(use func(version int64, r *definitions.AlertRule) error) error {
	r, wrong := q.readAlertRule()
	version, err := q.formVersion()
	if err == nil {
		if err = wrong.Err(); err != nil {
			err = errcode.Wrap(errcode.AlertRuleInvalid, err, cmp.Or(wrong[0].Path, "–"))
		} else {
			err = use(version, r)
		}
	}
	if err == nil {
		return nil
	}
	if !shownAlertError(err) {
		return err
	}
	x := q.refusal(err)
	return q.alertRuleView(x.Status, r, &typed{q.form, inAlertForm(err), x}, nil)
}

func saveAlertRule(q *request) error {
	return q.typedRule(func(version int64, r *definitions.AlertRule) error {
		if _, err := q.SaveAlertRule(version, *r); err != nil {
			return err
		}
		return q.redirect(q.to("/alerts/rules").With("saved", "1"))
	})
}

func previewAlertRule(q *request) error {
	return q.typedRule(func(_ int64, r *definitions.AlertRule) error {
		p, rng, err := q.PreviewAlertRule(*r, rangeOfPreview(q.form.Get("last")))
		if err != nil {
			return err
		}
		return q.alertRuleView(http.StatusOK, r, &typed{values: q.form}, &rulePreview{p, rng})
	})
}
