// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The alerts that ended (009 FR-012, FR-026).

var (
	pastFilters   = append([]string{"reason", "from", "to", "last"}, alertFilterParams...)
	historyParams = append([]string{"cursor"}, pastFilters...)
)

var historyRanges = slices.Concat(ranges[1:], []recentRange{{30 * query.Day, i18n.Key("ui.quality.last.30d")}})

func historyPage(q *request) error {
	p := q.params
	f, err := alertFilter(p)
	if err != nil {
		return err
	}
	if s := p.Get("reason"); s != "" {
		if !slices.Contains(alerts.EndReasons, s) {
			return invalid("reason is not one of " + strings.Join(alerts.EndReasons, ", "))
		}
		f.Reasons = []string{s}
	}
	rng := query.RangeText{From: p.Get("from"), To: p.Get("to"), Zone: q.zone()}
	if last := p.Get("last"); last != "" || rng.From == "" && rng.To == "" { // a form sends the other two as well
		rng = query.RangeText{Last: cmp.Or(last, query.LastText(api.DefaultHistoryRange))}
	}
	found, err := q.AlertHistory(api.AlertHistoryRequest{Filter: f, Range: rng, Limit: q.choice.PageSize, Cursor: p.Get("cursor")})
	status, body := http.StatusOK, []html.Part{q.alertPages(), q.historyForm(rng)}
	if err != nil {
		x := q.refusal(err)
		status = x.Status
		body = append(body, html.Div(html.ID("why"), html.Role("alert"), q.why(&x)))
		if errcode.Is(err, errcode.SearchCursorInvalid) {
			body = append(body, html.Div(html.Class("card body"), html.P(html.A(html.Class("button"), html.Href(filtered(q.to("/alerts/history"), p, pastFilters)), html.T("ui.search.first")))))
		}
	} else {
		body = append(body, q.pastAlerts(found))
	}
	return q.show(status, view{title: html.T("ui.alerts.history.title"), body: body})
}

func (q *request) historyForm(rng query.RangeText) html.Node {
	reasons := make([]option, len(alerts.EndReasons))
	for i, r := range alerts.EndReasons {
		reasons[i] = option{r, named(alertEnds, r)}
	}
	first := append([]html.Part{html.Class("line")}, q.alertChoosers(q.params)...)
	first = append(first, chooser("reason", html.T("ui.alerts.end"), html.T("ui.alerts.any"), q.params.Get("reason"), reasons))
	return html.Form(
		html.Class("card query"), html.ID("choose"), html.Role("search"), html.Method("get"), html.Action(q.to("/alerts/history")),
		html.Div(first...),
		html.Div(
			html.Class("line"),
			html.Div(html.Class("field"), html.Label(html.For("last"), html.T("ui.search.range")), lastOf(historyRanges, rng, api.DefaultHistoryRange, 400*24*time.Hour)),
			q.momentField("from", html.T("ui.search.from"), rng.From), q.momentField("to", html.T("ui.search.to"), rng.To),
			html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.quality.show")),
			html.P(html.Class("caption"), html.T("ui.search.zone", cmp.Or(q.zone(), "UTC"))),
		),
	)
}

func (q *request) pastAlerts(p *api.AlertHistoryPage) html.Node {
	f, first := q.format, !q.params.Has("cursor")
	here := filtered(q.to("/alerts/history"), q.params, pastFilters)
	var body html.Node = html.Div(html.Class("empty"), html.P(html.T("ui.alerts.history.none")))
	if len(p.Alerts) > 0 {
		body = q.alertTable("past", p.Alerts, true)
	}
	foot := html.Div(html.Class("body actions"),
		html.If(!first, html.A(html.Class("button"), html.Href(here), html.T("ui.search.first"))),
		html.If(p.Next != "", html.A(html.Class("button"), html.ID("next"), html.Href(here.With("cursor", p.Next)), html.T("ui.search.next"), html.Icon("right"))))
	return html.Div(html.Class("card"), html.Header(
		html.H2(html.ID("past-title"), html.T("ui.alerts.history.count", f.Number(int64(len(p.Alerts))))),
		html.Span(html.Class("caption"), html.T("ui.search.covers", f.Time(p.Range.From), f.Time(p.Range.To))),
	), body, html.If(!first || p.Next != "", foot))
}
