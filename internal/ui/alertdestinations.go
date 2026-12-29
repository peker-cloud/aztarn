// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"
	"strings"

	"github.com/peker-cloud/aztarn/internal/alerts/notify"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/integrations"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// Where alerts are sent. The configuration has the destinations, because they
// have secrets; here is how each one is, and its test (009 FR-008, FR-017,
// FR-019).

var destinationStates = map[string]string{
	notify.StateAnswers: i18n.Key("ui.alerts.destination.answers"), notify.StateSilent: i18n.Key("ui.alerts.destination.silent"), notify.StateRefuses: i18n.Key("ui.alerts.destination.refuses"),
	notify.StateUnknown: i18n.Key("ui.alerts.destination.unknown"), api.DestinationMissing: i18n.Key("ui.alerts.destination.missing"),
}

func destinationsPage(q *request) error { return q.destinationsView(http.StatusOK, nil) }

func (q *request) destinationsView(status int, said html.Part) error {
	list := q.AlertDestinations()
	body := []html.Part{q.alertPages(), said, html.P(html.Class("secondary"), html.T("ui.alerts.destinations.about"))}
	if len(list) == 0 {
		body = append(body, html.Div(html.Class("card"), html.ID("no-destinations"), html.Header(html.H2(html.T("ui.alerts.destinations.none"))), html.Div(html.Class("body form"), html.P(html.T("ui.alerts.destinations.how")),
			html.Pre(html.Code(html.Data(exampleDestination))), html.P(html.Class("secondary"), html.T("ui.alerts.destinations.then")))))
	}
	for i := range list {
		body = append(body, q.destinationCard(&list[i]))
	}
	return q.show(status, view{title: html.T("ui.alerts.destinations"), body: append(body, q.integrationCard())})
}

// exampleDestination is what the configuration needs for one.
const exampleDestination = `alerts:
  destinations:
    - name: chat
      type: webhook
      url: https://hooks.example.com/aztarn
      secret_env: AZTARN_CHAT_SECRET`

func (q *request) destinationCard(d *api.AlertDestination) html.Node {
	f := q.format
	dot := "dot"
	if d.State != notify.StateAnswers {
		dot = "dot off"
	}
	state := []html.Part{html.Span(html.Class(dot)), html.Data(" "), named(destinationStates, d.State)}
	if d.Since != nil {
		state = append(state, html.Span(html.Class("caption block"), html.T("ui.live.finding.since", f.Time(*d.Since))))
	}
	facts := []html.Part{html.Class("body pairs facts"), factOf(i18n.Key("ui.alerts.state"), state...)}
	if d.Kind != nil {
		facts = append(facts, factOf(i18n.Key("ui.alerts.destination.kind"), html.Data(*d.Kind)), factOf(i18n.Key("ui.alerts.destination.address"), or(d.Address)))
	}
	if d.Error != nil {
		last := []html.Part{html.Data(*d.Error)}
		if d.ErrorAt != nil {
			last = append(last, html.Span(html.Class("caption block"), html.Data(f.Time(*d.ErrorAt))))
		}
		facts = append(facts, factOf(i18n.Key("ui.alerts.destination.error"), last...))
	}
	facts = append(facts, factOf(i18n.Key("ui.alerts.destination.queue"), html.T("ui.alerts.destination.queued", f.Number(int64(d.Queued)), f.Number(int64(d.Dropped)))))
	if len(d.Tenants) > 0 {
		names := make([]string, len(d.Tenants))
		for i, n := range d.Tenants {
			names[i] = q.tenantName(n)
		}
		facts = append(facts, factOf(i18n.Key("ui.alerts.destination.tenants"), html.Data(strings.Join(names, ", "))))
	}
	if d.Running {
		facts = append(facts, factOf(i18n.Key("ui.alerts.destination.running"), html.T("ui.alerts.destination.running.yes")))
	}
	rules := html.Node(html.Span(html.Class("secondary"), html.T("ui.alerts.destination.no_rules")))
	if len(d.Rules) > 0 {
		rules = html.Data(strings.Join(d.Rules, ", "))
	}
	facts = append(facts, factOf(i18n.Key("ui.alerts.rules.title"), rules))
	if len(d.NotAllowed) > 0 {
		facts = append(facts, factOf(i18n.Key("ui.alerts.destination.not_allowed"), html.Data(strings.Join(d.NotAllowed, ", ")), html.Span(html.Class("caption block"), html.T("ui.alerts.destination.not_allowed.about"))))
	}
	head := []html.Part{html.H2(html.Data(d.Name))}
	if d.State != api.DestinationMissing {
		head = append(head, html.Form(html.Method("post"), html.Action(q.to("/alerts/destinations/{name}/test", d.Name)), html.Button(html.Type("submit"), html.T("ui.alerts.destination.test"), html.Span(html.Class("unseen"), html.Data(" "+d.Name)))))
	}
	return html.Div(html.Class("card"), html.DataAttr("destination", d.Name), html.Header(head...),
		html.If(d.State == api.DestinationMissing, html.P(html.Class("body secondary"), html.T("ui.alerts.destination.missing.about"))),
		html.If(d.Unencrypted, html.P(html.Class("body secondary"), html.DataAttr("plain", d.Name), html.T("ui.alerts.destination.plain"))),
		html.Dl(facts...))
}

func testDestination(q *request) error {
	name := q.vars["name"]
	x, err := q.TestAlertDestination(name)
	if err != nil {
		return err
	}
	f, said := q.format, html.Node(nil)
	if x.Delivered {
		said = notice("", "ok", html.P(html.T("ui.alerts.test.delivered", name, f.Millis(x.Took))))
	} else {
		said = notice("", "about", html.P(html.T("ui.alerts.test.not", name, f.Millis(x.Took))), html.P(html.Class("caption"), html.Data(x.Error)))
	}
	return q.destinationsView(http.StatusOK, html.Div(html.ID("result"), html.Role("status"), said))
}

// integrationCard has the dashboards and the template of Zabbix.
func (q *request) integrationCard() html.Node {
	return html.Div(html.Class("card"), html.ID("files"), html.Header(html.H2(html.T("ui.alerts.files"))), html.P(html.Class("body secondary"), html.T("ui.alerts.files.about")),
		html.Ul(html.Class("body templates"), html.Each(integrations.Files(), func(f integrations.File) html.Node {
			return html.Li(html.A(html.Href(q.to("/alerts/files/{name}", f.Name)), html.Data(f.Name)), html.P(html.Class("caption"), html.T(f.Text)))
		})))
}

func integrationFile(q *request) error {
	b, f, err := q.IntegrationFile(q.vars["name"], q.loc)
	if err != nil {
		return err
	}
	api.FileHeaders(q.w.Header(), f)
	return q.Send(http.StatusOK, q.w.Header().Get("Content-Type"), b)
}
