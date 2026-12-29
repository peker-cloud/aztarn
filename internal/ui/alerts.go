// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/ui/assets"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The alerts that fire, and one of them with what is behind it (009 FR-012,
// FR-013, FR-026). Only the severity has a color: an administrator set its
// threshold.

var (
	readAlertRules = access.Rule{Permission: access.ViewCalls, Whole: true}
	manageAlerts   = access.Rule{Permission: access.ManageAlerts, Whole: true}
	silenceAlerts  = access.Rule{Permission: access.SilenceAlerts}
)

var alertFilterParams = []string{"severity", "rule", "trunk", "node", "tenant"}

// alertBases say which calls a value counts.
var alertBases = map[string]string{
	string(definitions.BasisEnded): i18n.Key("ui.alerts.basis.ended"), string(definitions.BasisStarted): i18n.Key("ui.alerts.basis.started"),
	string(definitions.BasisNow): i18n.Key("ui.alerts.basis.now"), string(definitions.BasisState): i18n.Key("ui.alerts.basis.state"),
}

var alertStates = map[string]string{
	alerts.StateFiring: i18n.Key("ui.alerts.state.firing"), alerts.StateSilenced: i18n.Key("ui.alerts.state.silenced"), alerts.StateEnded: i18n.Key("ui.alerts.state.ended"),
	alerts.StateWithin: i18n.Key("ui.alerts.state.within"), alerts.StatePending: i18n.Key("ui.alerts.state.pending"), alerts.StateFewCalls: i18n.Key("ui.alerts.state.few_calls"),
	alerts.StateCollecting: i18n.Key("ui.alerts.state.collecting"), alerts.StateOutsideSchedule: i18n.Key("ui.alerts.state.outside_schedule"),
	alerts.StateNotEvaluated: i18n.Key("ui.alerts.state.not_evaluated"), alerts.StateNotApplicable: i18n.Key("ui.alerts.state.not_applicable"), alerts.StateDisabled: i18n.Key("ui.alerts.state.disabled"),
}

var alertEnds = map[string]string{
	alerts.EndRecovered: i18n.Key("ui.alerts.end.recovered"), alerts.EndWithoutData: i18n.Key("ui.alerts.end.without_data"), alerts.EndOutsideSchedule: i18n.Key("ui.alerts.end.outside_schedule"),
	alerts.EndRuleChanged: i18n.Key("ui.alerts.end.rule_changed"), alerts.EndObjectRemoved: i18n.Key("ui.alerts.end.object_removed"), alerts.EndExpired: i18n.Key("ui.alerts.end.expired"),
	alerts.EndRestored: i18n.Key("ui.alerts.end.restored"),
}

var alertEvents = map[string]string{
	alerts.EventStarted: i18n.Key("ui.alerts.event.started"), alerts.EventSeverityChanged: i18n.Key("ui.alerts.event.severity_changed"),
	alerts.EventReminder: i18n.Key("ui.alerts.event.reminder"), alerts.EventEnded: i18n.Key("ui.alerts.event.ended"),
}

var alertResults = map[string]string{
	alerts.Delivered: i18n.Key("ui.alerts.result.delivered"), alerts.Refused: i18n.Key("ui.alerts.result.refused"), alerts.Failed: i18n.Key("ui.alerts.result.failed"),
}

func (q *request) alertPages() html.Node { return q.tabs("alerts", html.T("ui.alerts.title")) }

func (q *request) alertTexts() *notify.Texts { return notify.NewTexts(q.loc.Lang()) }

// labelled is an object with the names that people read.
func (q *request) labelled(o alerts.Object) alerts.Object {
	switch {
	case o.Name == "none":
	case o.Kind == definitions.ByTrunk:
		o.Name = q.trunkName(o.Name)
	case o.Kind == definitions.ByTenant:
		o.Name = q.tenantName(o.Name)
	}
	return o
}

func (q *request) alertObject(o alerts.Object) string { return q.alertTexts().Object(q.labelled(o)) }

// activeAlerts is how many fire and are not silenced, of those that this
// person sees.
func (q *request) activeAlerts() (n int) {
	if q.Caller == nil || !q.may(access.Rule{Permission: access.ViewCalls}) {
		return 0
	}
	for _, a := range q.Alerts(alerts.Filter{}) {
		if a.State == alerts.StateFiring {
			n++
		}
	}
	return n
}

// severity is that of an alert, in color and in words.
func severity(s string) html.Node {
	return html.Span(html.Class("crossed "+s), html.Data("▲ "), severityName(s))
}

func alertFilter(p url.Values) (f alerts.Filter, err error) {
	one := func(name string) []string {
		if v := p.Get(name); v != "" {
			return []string{v}
		}
		return nil
	}
	f = alerts.Filter{Severities: one("severity"), Rules: one("rule"), Trunks: one("trunk"), Nodes: one("node"), Tenants: one("tenant")}
	if s := p.Get("severity"); s != "" && !slices.Contains(alerts.Severities, s) {
		return f, invalid("severity is not one of " + strings.Join(alerts.Severities, ", "))
	}
	return f, nil
}

// filtered adds the filters of a list to an address.
func filtered(a html.Address, p url.Values, names []string) html.Address {
	for _, n := range names {
		if v := p.Get(n); v != "" {
			a = a.With(n, v)
		}
	}
	return a
}

func isFiltered(p url.Values) bool {
	return slices.ContainsFunc(alertFilterParams, func(n string) bool { return p.Get(n) != "" })
}

// alertRuleNames are the rules that this person may know: all of them, or
// those of the alerts that they see.
func (q *request) alertRuleNames() (out []option) {
	if q.SeesEverything() {
		for _, r := range q.InUse().Document().Alerts.Rules {
			out = append(out, option{r.ID, html.Data(r.Name)})
		}
		return out
	}
	for _, a := range q.Alerts(alerts.Filter{}) {
		if !slices.ContainsFunc(out, func(o option) bool { return o.value == a.Rule }) {
			out = append(out, option{a.Rule, html.Data(a.RuleName)})
		}
	}
	return out
}

func (q *request) shownTrunks() (out []option) {
	for _, t := range q.InUse().Document().Trunks {
		if q.SeesTrunk(t.Name) {
			out = append(out, option{t.Name, html.Data(cmp.Or(t.Label, t.Name))})
		}
	}
	return out
}

func (q *request) shownNodes() (out []option) {
	for _, n := range q.nodeNames() {
		out = append(out, option{n, html.Data(n)})
	}
	return out
}

func (q *request) shownTenants() (out []option) {
	for _, t := range q.tenantNames() {
		out = append(out, option{t, html.Data(q.tenantName(t))})
	}
	return out
}

// chooser is a list to choose one of, with one more that means all. A value
// that is not there any more stays, so that the page says what it shows.
func chooser(id string, label, every html.Text, now string, list []option) html.Part {
	if len(list) == 0 && now == "" {
		return nil
	}
	if now != "" && !slices.ContainsFunc(list, func(o option) bool { return o.value == now }) {
		list = append(list, option{now, html.Data(now)})
	}
	parts := []html.Part{html.ID(id), html.Name(id)}
	for _, o := range append([]option{{"", every}}, list...) {
		parts = append(parts, html.Option(html.Value(o.value), html.If(o.value == now, html.Selected), o.text))
	}
	return html.Div(html.Class("field"), html.Label(html.For(id), label), html.Select(parts...))
}

func severityOptions() (out []option) {
	for _, s := range alerts.Severities {
		out = append(out, option{s, severityName(s)})
	}
	return out
}

func (q *request) alertChoosers(p url.Values) []html.Part {
	return []html.Part{
		chooser("severity", html.T("ui.rules.severity"), html.T("ui.alerts.any"), p.Get("severity"), severityOptions()),
		chooser("rule", html.T("ui.alerts.rule"), html.T("ui.alerts.any"), p.Get("rule"), q.alertRuleNames()),
		chooser("trunk", html.T("ui.trunks.trunk"), html.T("ui.alerts.any"), p.Get("trunk"), q.shownTrunks()),
		chooser("node", html.T("ui.live.node"), html.T("ui.alerts.any"), p.Get("node"), q.shownNodes()),
		chooser("tenant", html.T("ui.tenants.tenant"), html.T("ui.alerts.any"), p.Get("tenant"), q.shownTenants()),
	}
}

func alertsPage(q *request) error {
	f, err := alertFilter(q.params)
	if err != nil {
		return err
	}
	form := append([]html.Part{html.Class("line")}, q.alertChoosers(q.params)...)
	form = append(form, html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.quality.show")),
		html.If(isFiltered(q.params), html.A(html.Class("button"), html.ID("all"), html.Href(q.to("/alerts")), html.T("ui.alerts.all"))))
	return q.show(http.StatusOK, view{title: html.T("ui.alerts.title"), script: "alerts.js", body: []html.Part{
		q.alertPages(), q.setupOffer(),
		html.Form(html.Class("card query"), html.ID("choose"), html.Role("search"), html.Method("get"), html.Action(q.to("/alerts")), html.Div(form...)),
		html.Div(html.ID("current"), html.Hidden, html.Class("notice"), html.Icon("clock"), html.P()),
		html.NoScript(notice("", "about", html.P(html.T("ui.alerts.noscript")))),
		html.Div(html.ID("alerts"), html.Class("form"), html.DataAttr("stream", filtered(q.to("/alerts/live"), q.params, alertFilterParams).String()), html.DataAttr("version", assets.Hash()), html.DataAttr("zone", cmp.Or(q.zone(), "UTC")), q.alertList(q.Alerts(f), isFiltered(q.params))),
	}})
}

// evaluated counts the rules that are enabled: those that have a value, and
// those that do not now.
func (q *request) evaluated() (yes, no int) {
	list, _ := q.AlertRules()
	for i := range list {
		switch list[i].Now.State {
		case alerts.StateDisabled:
		case alerts.StateWithin, alerts.StatePending, alerts.StateFiring, alerts.StateSilenced, alerts.StateFewCalls:
			yes++
		default:
			no++
		}
	}
	return yes, no
}

// noAlerts never says that everything is in order: only what was looked at.
func (q *request) noAlerts(some bool) html.Node {
	parts := []html.Part{html.Class("empty"), html.ID("no-alerts")}
	yes, no := q.evaluated()
	switch {
	case yes+no == 0:
		return html.Div(append(parts, html.P(html.T("ui.alerts.no_rules")), html.If(q.may(manageAlerts), html.P(html.Class("actions"),
			html.A(html.Class("button primary"), html.ID("begin"), html.Href(q.to("/alerts/setup")), html.T("ui.alerts.setup.open")), html.A(html.Class("button"), html.Href(q.to("/alerts/rules")), html.T("ui.alerts.rules.title")))))...)
	case some:
		return html.Div(append(parts, html.P(html.T("ui.alerts.none.filtered")))...)
	case !q.may(readAlertRules):
		return html.Div(append(parts, html.P(html.T("ui.alerts.none.yours")))...)
	}
	n := func(v int) string { return q.format.Number(int64(v)) }
	return html.Div(append(parts, html.P(html.T("ui.alerts.none"), html.Data(" "), html.A(html.Href(q.to("/alerts/rules")), html.T("ui.alerts.evaluated", n(yes), n(no)))))...)
}

func (q *request) alertList(list []alerts.Alert, some bool) html.Node {
	var active, silenced []alerts.Alert
	for _, a := range list {
		if a.State == alerts.StateSilenced {
			silenced = append(silenced, a)
		} else {
			active = append(active, a)
		}
	}
	n := func(l []alerts.Alert) string { return q.format.Number(int64(len(l))) }
	body := q.noAlerts(some)
	if len(active) > 0 {
		body = q.alertTable("active", active, false)
	}
	out := []html.Node{html.Div(html.Class("card"), html.ID("firing"), html.Header(html.H2(html.ID("active-title"), html.T("ui.alerts.active", n(active)))), body)}
	if len(silenced) > 0 {
		out = append(out, html.Div(html.Class("card"), html.ID("quiet"), html.Header(html.H2(html.ID("silenced-title"), html.T("ui.alerts.silenced", n(silenced)))),
			html.P(html.Class("body secondary"), html.T("ui.alerts.silenced.about")), q.alertTable("silenced", silenced, false)))
	}
	return html.Group(out...)
}

// alertTable lists alerts: those that fire, or those of the history.
func (q *request) alertTable(id string, list []alerts.Alert, past bool) html.Node {
	f, silence := q.format, !past && q.may(silenceAlerts)
	head := []html.Part{col(html.T("ui.rules.severity")), col(html.T("ui.alerts.alert")), col(html.T("ui.alerts.value")), col(html.T("ui.alerts.behind")), col(html.T("ui.alerts.since"))}
	if past {
		head = append(head, col(html.T("ui.alerts.ended")))
	}
	if silence {
		head = append(head, col(html.T("ui.alerts.actions")))
	}
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", id+"-title"), html.Table(
		html.ID(id), html.Aria("labelledby", id+"-title"), html.THead(html.Tr(head...)),
		html.TBody(html.If(past, html.DataAttr("list", "")), html.Each(list, func(a alerts.Alert) html.Node {
			v, l, s := a.Last, &a.Link, a.Severity
			if past {
				v, s = a.Highest, cmp.Or(a.HighestSeverity, a.Severity)
				l = a.HighestLink
			}
			row := []html.Part{
				html.DataAttr("row", a.ID),
				html.Td(severity(s)),
				html.Td(html.A(html.Href(q.to("/alerts/{id}", a.ID)), html.B(html.Data(a.RuleName))), html.Span(html.Class("caption block"), html.Data(q.alertObject(a.Object)))),
				html.Td(q.alertValue(&a, v)...), html.Td(q.behind(&a, v, l)...),
				html.Td(html.Class("time"), html.Data(f.Time(a.StartedAt))),
			}
			if past {
				row = append(row, html.Td(html.Span(html.Class("time"), known(a.EndedAt, f.Time)), html.Span(html.Class("caption block"), named(alertEnds, a.EndReason))))
			}
			if silence {
				row = append(row, html.Td(html.A(html.Class("button"), html.Href(q.silenceAddress(&a)), html.T("ui.alerts.silence"), html.Span(html.Class("unseen"), html.Data(" "+a.RuleName+", "+q.alertObject(a.Object))))))
			}
			return html.Tr(row...)
		})),
	))
}

// alertValue is what was measured, beside the threshold that it crossed.
func (q *request) alertValue(a *alerts.Alert, v *alerts.Value) []html.Part {
	t := q.alertTexts()
	out := []html.Part{}
	caption := func(x html.Node) { out = append(out, html.Span(html.Class("caption block"), x)) }
	switch {
	case v == nil:
		out = append(out, absent())
	case a.More():
		return append(out, html.T("ui.alerts.over", q.format.Number(int64(v.Value))))
	case a.Metric != "" && a.Basis != definitions.BasisState:
		out = append(out, html.Data(t.Name(a.Metric)+" "), html.B(html.Data(t.Value(a, v))))
	default:
		out = append(out, html.B(html.Data(t.Value(a, v))))
	}
	if v != nil && v.Usual != nil {
		b := *a
		b.Object, b.Window, b.Threshold, b.Last, b.Basis = alerts.Object{}, 0, nil, v, definitions.BasisStarted
		out = []html.Part{html.Data(t.Summary(&b))}
	}
	if s := t.Threshold(a); s != "" {
		caption(html.T("ui.alerts.threshold.is", s))
	}
	if a.NotEvaluated {
		caption(html.T("ui.alerts.value.before"))
	}
	return out
}

// behind is in how many calls a value was seen, with the link to them, and
// which calls count.
func (q *request) behind(a *alerts.Alert, v *alerts.Value, l *alerts.Link) (out []html.Part) {
	to, ok := html.Address{}, false
	if l != nil {
		to, ok = q.alertLink(*l)
	}
	link := func(t html.Text) html.Node {
		if !ok {
			return html.Span(t)
		}
		return html.A(html.Href(to), t)
	}
	n := func(v int64) html.Text { return html.Data(q.format.Number(v)) }
	switch {
	case a.Basis == definitions.BasisState:
		if ok {
			out = append(out, link(html.T("ui.alerts.open_state")))
		} else {
			out = append(out, absent())
		}
	case v == nil:
		out = append(out, absent())
	case a.Basis == definitions.BasisEnded:
		out = append(out, link(n(v.Matching)), html.Data(" "), html.T("ui.alerts.of", q.format.Number(v.Calls)))
	default:
		out = append(out, link(n(v.Matching)))
	}
	return append(out, html.Span(html.Class("caption block"), named(alertBases, string(a.Basis))))
}

// alertLink is the page with what is behind an alert, for who can open it.
func (q *request) alertLink(l alerts.Link) (html.Address, bool) {
	path := l.Path()
	if path == "" {
		return html.Address{}, false
	}
	a, ok := q.s.pages.next(path)
	if !ok {
		return a, false
	}
	p, _, _ := q.s.pages.find(http.MethodGet, a.Path())
	return a, p != nil && p.open(q.Who, q.monitoring())
}

// alertFeed sends the list again when something in it changes.
type alertFeed struct {
	q     *request
	f     alerts.Filter
	some  bool
	wake  <-chan struct{}
	stop  func()
	last  string
	known map[string]string // names of the alerts by ID
}

func (x *alertFeed) Wake() <-chan struct{} { return x.wake }

func (x *alertFeed) Close() { x.stop() }

func (x *alertFeed) Next() []byte {
	list := x.q.Alerts(x.f)
	tree, _ := json.Marshal(html.Tree(x.q.loc, x.q.alertList(list, x.some))) // texts always are JSON
	body := string(tree)
	active := ""
	if n := x.q.activeAlerts(); n > 0 {
		active = x.q.format.Number(int64(n))
	}
	if x.last == body+active {
		return nil
	}
	x.last = body + active
	now, began, ended := map[string]string{}, []string{}, []string{}
	for i := range list {
		a := &list[i]
		if now[a.ID] = a.RuleName + ", " + x.q.alertObject(a.Object); x.known[a.ID] == "" {
			began = append(began, now[a.ID])
		}
	}
	for id, name := range x.known {
		if now[id] == "" {
			ended = append(ended, name)
		}
	}
	slices.Sort(ended)
	var said []string
	if x.known != nil {
		for _, l := range []struct {
			key   string
			names []string
		}{{i18n.Key("ui.alerts.said.began"), began}, {i18n.Key("ui.alerts.said.ended"), ended}} {
			if len(l.names) > 0 {
				said = append(said, html.T(l.key, strings.Join(l.names[:min(len(l.names), 5)], "; ")).In(x.q.loc))
			}
		}
	}
	x.known = now
	b, _ := json.Marshal(map[string]any{"list": json.RawMessage(tree), "active": active, "said": strings.Join(said, " "), "version": assets.Hash()})
	return slices.Concat([]byte("event: alerts\ndata: "), b, []byte("\n\n"))
}

func alertsLive(q *request) error {
	f, err := alertFilter(q.params)
	if err != nil {
		return err
	}
	return q.Follow(q.Caller, "", func(*query.Query, access.Scope) (api.Feed, error) {
		wake, stop := q.WatchAlerts()
		return &alertFeed{q: q, f: f, some: isFiltered(q.params), wake: wake, stop: stop}, nil
	})
}

// alertPage is one alert, that fires or that ended.
func alertPage(q *request) error {
	a, err := q.Alert(q.vars["id"])
	if err != nil {
		return err
	}
	t, when := q.alertTexts(), func(at time.Time) html.Node { return html.Span(html.Class("time"), html.Data(q.format.Time(at))) }
	moment := func(v *alerts.Value, l *alerts.Link) html.Node {
		if v == nil {
			return absent()
		}
		parts := q.alertValue(&alerts.Alert{Type: a.Type, Metric: a.Metric, Basis: a.Basis, Object: a.Object, Unit: a.Unit}, v)
		if l != nil {
			parts = append(parts, html.Div(q.behind(a, v, l)...))
		}
		return html.Div(append(parts, html.Span(html.Class("caption block"), when(v.At)))...)
	}
	rule := html.Node(html.Data(a.RuleName))
	switch doc := q.InUse().Document(); {
	case doc.AlertRule(a.Rule) == nil:
		rule = html.Group(rule, html.Span(html.Class("caption block"), html.T("ui.alerts.rule.gone")))
	case q.may(manageAlerts):
		rule = html.A(html.Href(q.to("/alerts/rules/edit").With("rule", a.Rule)), rule)
	case q.may(readAlertRules):
		rule = html.A(html.Href(q.to("/alerts/rules").With("rule", a.Rule)), rule)
	}
	threshold := absent()
	if s := t.Threshold(a); s != "" {
		threshold = html.Data(s)
	}
	facts := []html.Part{
		html.Class("body pairs facts"),
		factOf(i18n.Key("ui.alerts.state"), named(alertStates, a.State)), factOf(i18n.Key("ui.alerts.rule"), rule), factOf(i18n.Key("ui.alerts.object"), html.Data(q.alertObject(a.Object))),
		factOf(i18n.Key("ui.alerts.threshold"), threshold), factOf(i18n.Key("ui.alerts.last"), moment(a.Last, &a.Link)), factOf(i18n.Key("ui.alerts.highest"), moment(a.Highest, a.HighestLink)),
		factOf(i18n.Key("ui.alerts.first"), moment(a.First, nil)),
		factOf(i18n.Key("ui.alerts.condition"), when(a.ConditionSince)), factOf(i18n.Key("ui.alerts.since"), when(a.StartedAt)),
	}
	if a.Window > 0 {
		facts = append(facts, factOf(i18n.Key("ui.alerts.window"), html.Data(t.Period(time.Duration(a.Window)*time.Second))))
	}
	if a.EndedAt != nil {
		facts = append(facts, factOf(i18n.Key("ui.alerts.ended"), when(*a.EndedAt), html.Span(html.Class("caption block"), named(alertEnds, a.EndReason))))
	}
	if a.Note != "" {
		facts = append(facts, factOf(i18n.Key("ui.alerts.note"), html.Span(html.Class("note"), html.Data(a.Note))))
	}
	b := *a
	b.Object = q.labelled(a.Object)
	head := []html.Part{html.H2(html.ID("summary"), severity(cmp.Or(a.Severity, a.HighestSeverity)), html.Data(" "+t.Summary(&b)))}
	if !a.Ended() && q.may(silenceAlerts) {
		head = append(head, html.A(html.Class("button"), html.ID("silence"), html.Href(q.silenceAddress(a)), html.T("ui.alerts.silence")))
	}
	if !a.Ended() {
		head = append(head, html.A(html.Class("button"), html.Href(q.to("/alerts/{id}", a.ID)), html.Icon("refresh"), html.T("ui.system.again")))
	}
	return q.show(http.StatusOK, view{title: html.T("ui.alerts.one", a.RuleName), body: []html.Part{
		q.alertPages(),
		html.Div(html.Class("card"), html.ID("alert"), html.DataAttr("alert", a.ID), html.Header(head...), html.Dl(facts...)),
		q.silencesOf(a), q.deliveries(a),
	}})
}

// factOf is a fact with more than a text.
func factOf(title string, value ...html.Part) html.Node {
	return html.Div(html.Dt(html.T(title)), html.Dd(value...))
}

// silencesOf are those that covered an alert, of those that can be seen.
func (q *request) silencesOf(a *alerts.Alert) html.Part {
	var rows []html.Part
	for _, s := range q.AlertSilences() {
		if slices.Contains(a.Silences, s.ID) {
			rows = append(rows, html.Li(html.A(html.Href(q.to("/alerts/silences").At("silence-"+s.ID)), html.T("ui.alerts.silences.range", q.format.Time(s.StartsAt), q.format.Time(silenceEnd(&s)))), html.If(s.Reason != "", html.Span(html.Class("caption block"), html.Data(s.Reason)))))
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return html.Div(html.Class("card"), html.ID("silences"), html.Header(html.H2(html.T("ui.alerts.silences.title"))), html.Ul(append([]html.Part{html.Class("body outcomes")}, rows...)...))
}

// deliveries is what each destination got, for who manages them.
func (q *request) deliveries(a *alerts.Alert) html.Part {
	if !q.ManagesAlerts() {
		return nil
	}
	head := html.Header(html.H2(html.ID("deliveries-title"), html.T("ui.alerts.deliveries")))
	if len(a.Deliveries) == 0 {
		return html.Div(html.Class("card"), html.ID("deliveries"), head, html.Div(html.Class("empty"), html.P(html.T("ui.alerts.deliveries.none"))))
	}
	return html.Div(html.Class("card"), html.ID("deliveries"), head,
		html.If(a.MoreDeliveries > 0, html.P(html.Class("body secondary"), html.T("ui.alerts.deliveries.more", q.format.Number(int64(a.MoreDeliveries))))),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "deliveries-title"), html.Table(
			html.Aria("labelledby", "deliveries-title"),
			html.THead(html.Tr(col(html.T("ui.alerts.destination")), col(html.T("ui.alerts.delivery.event")), col(html.T("ui.alerts.delivery.result")), colNumber(html.T("ui.alerts.delivery.attempts")), col(html.T("ui.alerts.delivery.at")))),
			html.TBody(html.Each(a.Deliveries, func(d alerts.Delivery) html.Node {
				return html.Tr(html.Td(html.Data(d.Destination)), html.Td(named(alertEvents, d.Event)),
					html.Td(named(alertResults, d.Result), html.If(d.Error != "", html.Span(html.Class("caption block"), html.Data(d.Error)))),
					html.Td(html.Class("number"), html.Data(q.format.Number(int64(d.Attempts)))), html.Td(html.Class("time"), html.Data(q.format.Time(d.At))))
			})),
		)))
}
