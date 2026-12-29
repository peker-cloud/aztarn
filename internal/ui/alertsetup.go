// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The rules about Aztarn itself, enabled together: nothing is enabled until
// somebody asks for it (009 FR-032).

// setupOffer leads to them, while none is enabled and nobody closed it.
func (q *request) setupOffer() html.Part {
	if !q.AlertSetupOffered() {
		return nil
	}
	return html.Div(html.Class("notice"), html.ID("offer"), html.Icon("alerts"), html.P(html.T("ui.alerts.setup.offer")), html.Div(html.Class("actions"),
		html.A(html.Class("button"), html.Href(q.to("/alerts/setup")), html.T("ui.alerts.setup.open")),
		html.Form(html.Method("post"), html.Action(q.to("/alerts/setup/dismiss")), hidden("version", strconv.FormatInt(q.InUse().Document().Version, 10)), html.Button(html.Type("submit"), html.ID("dismiss"), html.T("ui.alerts.setup.dismiss")))))
}

func setupPage(q *request) error { return q.setupView(http.StatusOK, nil, nil, nil) }

// setupView has every rule ticked, or those that were sent.
func (q *request) setupView(status int, rules, to []string, x *api.Refusal) error {
	t, doc := q.alertTexts(), q.InUse().Document()
	var rows, places []html.Part
	for _, m := range definitions.AlertTemplates() {
		if !m.System {
			continue
		}
		r := m.Rule
		have := slices.IndexFunc(doc.Alerts.Rules, func(r definitions.AlertRule) bool { return r.Template == m.Name })
		var state html.Part
		if have >= 0 {
			r = doc.Alerts.Rules[have] // it keeps its own values
			state = html.Span(html.Class("caption block"), html.T("ui.alerts.setup.exists", r.Name, q.enabledText(r.Enabled).In(q.loc)))
		}
		rows = append(rows, html.Tr(
			html.DataAttr("rule", m.Name),
			html.Td(html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("rule"), html.Value(m.Name), html.If(x == nil || slices.Contains(rules, m.Name), html.Checked)), html.Span(html.B(html.T(m.Title()))))),
			html.Td(html.Class("wide"), html.T(m.Text()), state), html.Td(q.thresholdsOf(&r)), html.Td(html.Data(t.Period(r.ForTime()))),
		))
	}
	for _, d := range q.AlertDestinations() {
		if d.State == api.DestinationMissing {
			continue
		}
		reserved := len(d.Tenants) > 0 // these rules are about the whole installation
		places = append(places, html.Li(html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("destination"), html.Value(d.Name), html.If(slices.Contains(to, d.Name), html.Checked), html.If(reserved, html.Disabled)),
			html.Span(html.Data(d.Name), html.If(reserved, html.Span(html.Class("caption block"), html.T("ui.alerts.setup.reserved")))))))
	}
	where := html.Node(html.P(html.Class("caption"), html.T("ui.alerts.setup.nowhere"), html.Data(" "), html.A(html.Href(q.to("/alerts/destinations")), html.T("ui.alerts.destinations"))))
	if len(places) > 0 {
		where = html.Group(html.P(html.Class("caption"), html.T("ui.alerts.setup.where")), html.Ul(append([]html.Part{html.Class("checks")}, places...)...))
	}
	body := []html.Part{q.alertPages()}
	if x != nil {
		body = append(body, html.Div(html.ID("why"), html.Role("alert"), q.why(x)))
	}
	return q.show(status, view{title: html.T("ui.alerts.setup.title"), body: append(body,
		html.P(html.Class("secondary"), html.T("ui.alerts.setup.about")),
		html.Form(html.Class("card"), html.ID("setup"), html.Method("post"), html.Action(q.to("/alerts/setup")), hidden("version", strconv.FormatInt(doc.Version, 10)),
			html.Header(html.H2(html.ID("setup-title"), html.T("ui.alerts.templates.system"))),
			html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "setup-title"), html.Table(
				html.Aria("labelledby", "setup-title"),
				html.THead(html.Tr(col(html.T("ui.alerts.rule")), col(html.T("ui.alerts.setup.what")), col(html.T("ui.alerts.threshold")), col(html.T("ui.alerts.silences.for")))), html.TBody(rows...),
			)),
			html.Div(html.Class("body form"), html.FieldSet(html.ID("destinations"), html.Legend(html.T("ui.alerts.destinations")), where),
				html.Div(html.Class("line"), html.Button(html.Type("submit"), html.ID("enable"), html.Class("primary"), html.T("ui.alerts.setup.enable")), html.A(html.Class("button"), html.Href(q.to("/alerts/rules")), html.Icon("left"), html.T("ui.alerts.rules.back")))),
		))})
}

func enableSystemRules(q *request) error {
	rules, to := q.form["rule"], q.form["destination"]
	version, err := q.formVersion()
	if err == nil {
		_, err = q.EnableSystemRules(api.SystemRulesRequest{Version: version, Rules: rules, Destinations: to}, q.loc)
	}
	if err != nil {
		if !shownAlertError(err) {
			return err
		}
		x := q.refusal(err)
		return q.setupView(x.Status, rules, to, &x)
	}
	return q.redirect(q.to("/alerts/rules").With("saved", "1"))
}

func dismissSetup(q *request) error {
	version, err := q.formVersion()
	if err == nil {
		err = q.DismissAlertSetup(version)
	}
	if err != nil {
		return err
	}
	return q.redirect(q.to("/alerts"))
}
