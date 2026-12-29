// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The silences: what is quiet now, what will be, and what was (009 FR-004).

var (
	silenceParams = []string{"rule", "trunk", "node", "tenant", "saved"}
	silenceNames  = []string{"rule", "trunk", "node", "tenant"}
	silenceFields = append([]string{"everything", "severity", "for", "from", "to", "reason"}, silenceNames...)
)

var silenceStates = map[string]string{
	api.SilenceActive: i18n.Key("ui.alerts.silences.active"), api.SilencePlanned: i18n.Key("ui.alerts.silences.planned"), api.SilenceEnded: i18n.Key("ui.alerts.silences.ended"),
}

// quickSilences are the hours that can be chosen without writing a time.
var quickSilences = []int{1, 2, 4, 8}

// silenceAddress is the form for one alert.
func (q *request) silenceAddress(a *alerts.Alert) html.Address {
	to := q.to("/alerts/silences")
	if a.Rule != "" {
		to = to.With("rule", a.Rule)
	}
	switch o := &a.Object; {
	case o.Name == "" || o.Name == "none" || a.More():
	case o.Kind == definitions.ByTrunk || o.Kind == definitions.ByNode || o.Kind == definitions.ByTenant:
		to = to.With(o.Kind, o.Name)
	}
	return to.At("new")
}

func silenceEnd(s *api.SeenSilence) time.Time {
	if s.EndedAt != nil {
		return *s.EndedAt
	}
	return s.EndsAt
}

func silencesPage(q *request) error { return q.silencesView(http.StatusOK, q.params, nil) }

func (q *request) silencesView(status int, v url.Values, x *api.Refusal) error {
	body := []html.Part{q.alertPages(), q.saved(html.T("ui.alerts.silences.kept"))}
	if x != nil {
		body = append(body, html.Div(html.ID("why"), html.Role("alert"), q.why(x)))
	}
	body = append(body, html.P(html.Class("secondary"), html.T("ui.alerts.silences.about")))
	now, by := q.s.o.Clock.Now(), map[string][]api.SeenSilence{}
	for _, s := range q.AlertSilences() {
		state := s.State(now)
		by[state] = append(by[state], s)
	}
	chosen := slices.ContainsFunc(silenceNames, v.Has)
	form := html.Part(nil)
	if q.may(silenceAlerts) {
		form = q.silenceForm(v, x)
	}
	if chosen || x != nil { // the form is what they came for
		body = append(body, form)
	}
	for _, state := range []string{api.SilenceActive, api.SilencePlanned, api.SilenceEnded} {
		if list := by[state]; len(list) > 0 || state == api.SilenceActive {
			body = append(body, q.silenceTable(state, list))
		}
	}
	if !chosen && x == nil {
		body = append(body, form)
	}
	return q.show(status, view{title: html.T("ui.alerts.silences.title"), body: body})
}

func (q *request) silenceTable(state string, list []api.SeenSilence) html.Node {
	id, f := "silences-"+state, q.format
	head := html.Header(html.H2(html.ID(id+"-title"), html.T(silenceStates[state]), html.Data(" · "+f.Number(int64(len(list))))))
	if len(list) == 0 {
		return html.Div(html.Class("card"), html.ID(id), head, html.Div(html.Class("empty"), html.P(html.T("ui.alerts.silences.none"))))
	}
	end := state != api.SilenceEnded && q.may(silenceAlerts)
	return html.Div(html.Class("card"), html.ID(id), head, html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", id+"-title"), html.Table(
		html.Aria("labelledby", id+"-title"),
		html.THead(html.Tr(col(html.T("ui.alerts.silences.what")), col(html.T("ui.alerts.silences.reason")), col(html.T("ui.alerts.silences.from")), col(html.T("ui.alerts.silences.until")), col(html.T("ui.alerts.silences.by")), html.If(end, col(html.T("ui.alerts.actions"))))),
		html.TBody(html.Each(list, func(s api.SeenSilence) html.Node {
			reason, by := html.Node(html.Data(s.Reason)), html.Node(html.Data(s.CreatedBy.User))
			if !s.Complete {
				reason, by = html.Span(html.Class("secondary"), html.T("ui.alerts.silences.others")), absent()
			}
			if s.EndedAt != nil && s.EndedBy != nil && s.Complete {
				by = html.Group(by, html.Span(html.Class("caption block"), html.T("ui.alerts.silences.ended.by", s.EndedBy.User)))
			}
			return html.Tr(
				html.ID("silence-"+s.ID), html.DataAttr("silence", s.ID), html.Td(q.silenced(&s)), html.Td(html.Class("wide"), reason),
				html.Td(html.Class("time"), html.Data(f.Time(s.StartsAt))), html.Td(html.Class("time"), html.Data(f.Time(silenceEnd(&s)))), html.Td(by),
				html.If(end, html.Td(html.If(s.Complete, html.Form(html.Method("post"), html.Action(q.to("/alerts/silences/{id}/end", s.ID)),
					html.Button(html.Type("submit"), html.T("ui.alerts.silences.end"), html.Span(html.Class("unseen"), html.Data(" "+s.Reason))))))),
			)
		})),
	)))
}

// silenced says what a silence covers.
func (q *request) silenced(s *api.SeenSilence) html.Node {
	var parts []html.Part
	if s.Everything {
		parts = append(parts, html.Div(html.T("ui.alerts.silences.everything")))
	}
	line := func(title html.Text, list []string, name func(string) string) {
		if len(list) == 0 {
			return
		}
		names := make([]string, len(list))
		for i, n := range list {
			names[i] = name(n)
		}
		parts = append(parts, html.Div(html.Span(html.Class("caption"), title, html.Data(": ")), html.Data(strings.Join(names, ", "))))
	}
	doc := q.InUse().Document()
	line(html.T("ui.alerts.rules.title"), s.Rules, func(id string) string {
		if r := doc.AlertRule(id); r != nil {
			return r.Name
		}
		return html.T("ui.alerts.rule.gone").In(q.loc)
	})
	same := func(s string) string { return s }
	line(html.T("ui.trunks.title"), s.Trunks, q.trunkName)
	line(html.T("ui.nodes.title"), s.Nodes, same)
	line(html.T("ui.tenants.title"), s.Tenants, q.tenantName)
	if s.MinimumSeverity != "" {
		parts = append(parts, html.Div(html.Class("caption"), html.T("ui.findings.severity.least", severityName(s.MinimumSeverity).In(q.loc))))
	}
	return html.Div(parts...)
}

// silenceForm is that of a new silence. Whoever has a limit is told what they
// can silence.
func (q *request) silenceForm(v url.Values, x *api.Refusal) html.Node {
	lists := []html.Part{html.Class("form")}
	add := func(name string, title html.Text, all []option) {
		have := v[name]
		if len(all) == 0 && len(have) == 0 {
			return
		}
		text, values := map[string]html.Text{}, make([]string, len(all))
		for i, o := range all {
			text[o.value], values[i] = o.text, o.value
		}
		lists = append(lists, q.checks(name, title, html.T("ui.alerts.none.here"), values, have, func(s string) html.Node {
			if t, ok := text[s]; ok {
				return html.Span(t)
			}
			return html.Span(html.Data(s))
		}, false))
	}
	add("rule", html.T("ui.alerts.rules.title"), q.alertRuleNames())
	add("trunk", html.T("ui.trunks.title"), q.shownTrunks())
	add("node", html.T("ui.nodes.title"), q.shownNodes())
	add("tenant", html.T("ui.tenants.title"), q.shownTenants())
	about := html.T("ui.alerts.silences.match")
	if !q.SeesEverything() {
		about = html.T("ui.alerts.silences.yours")
	}
	chosen, quick := v.Get("for"), []html.Part{html.ID("for"), html.Name("for")}
	if !v.Has("for") {
		chosen = "2h"
	}
	for _, h := range quickSilences {
		value := strconv.Itoa(h) + "h"
		quick = append(quick, html.Option(html.Value(value), html.If(chosen == value, html.Selected), html.T("ui.alerts.silences.hours", strconv.Itoa(h))))
	}
	quick = append(quick, html.Option(html.Value(""), html.If(chosen == "", html.Selected), html.T("ui.alerts.silences.time")))
	severities := append([]option{{"", html.T("ui.findings.severity.any")}}, severityOptions()...)
	for i := range severities[1:] {
		severities[i+1].text = html.T("ui.findings.severity.least", severities[i+1].text.In(q.loc))
	}
	least := []html.Part{html.ID("severity"), html.Name("severity")}
	for _, o := range severities {
		least = append(least, html.Option(html.Value(o.value), html.If(o.value == v.Get("severity"), html.Selected), o.text))
	}
	return html.Form(
		html.Class("card body form"), html.ID("new"), html.Method("post"), html.Action(q.to("/alerts/silences")),
		html.H2(html.T("ui.alerts.silences.new")), html.P(html.Class("secondary"), about),
		html.Div(lists...),
		html.If(q.SeesEverything(), html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.ID("everything"), html.Name("everything"), html.Value("1"), html.If(v.Has("everything"), html.Checked)), html.T("ui.alerts.silences.everything"))),
		html.Div(html.Class("line top"),
			html.Div(html.Class("field"), html.Label(html.For("for"), html.T("ui.alerts.silences.for")), html.Select(quick...)),
			q.momentField("to", html.T("ui.alerts.silences.until"), v.Get("to")),
			html.Div(html.Class("field"), html.Label(html.For("severity"), html.T("ui.rules.severity")), html.Select(least...)),
		),
		html.Details(html.If(v.Get("from") != "", html.Open), html.Summary(html.T("ui.alerts.silences.later")), html.Div(html.Class("line"), q.momentField("from", html.T("ui.alerts.silences.from"), v.Get("from")), html.P(html.Class("caption"), html.T("ui.alerts.silences.later.about")))),
		html.Div(html.Class("field"), html.Label(html.For("reason"), html.T("ui.alerts.silences.reason")),
			html.Input(html.ID("reason"), html.Name("reason"), html.Type("text"), html.Required, html.MaxLength(alerts.MaxSilenceReason), html.AutoComplete("off"), html.Value(v.Get("reason")), html.If(x != nil, html.Aria("describedby", "why")))),
		html.Div(html.Class("line"), html.Button(html.Type("submit"), html.Class("primary"), html.ID("silence"), html.T("ui.alerts.silence.now"))),
	)
}

// silenceTime reads a time in the zone of the person.
func (q *request) silenceTime(text string) (time.Time, error) {
	r, err := query.RangeText{To: text, Zone: q.zone()}.Parse(q.s.o.Clock.Now(), time.Hour)
	if err != nil || text == "" {
		return time.Time{}, errcode.New(errcode.SilenceInvalid, errcode.Say(i18n.Key("alert.silence.error.time")))
	}
	return r.To, nil
}

func (q *request) typedSilence() (s alerts.Silence, err error) {
	f := q.form
	s = alerts.Silence{Rules: f["rule"], Trunks: f["trunk"], Nodes: f["node"], Tenants: f["tenant"], Everything: f.Has("everything"), MinimumSeverity: f.Get("severity"), Reason: strings.TrimSpace(f.Get("reason"))}
	if from := f.Get("from"); from != "" {
		if s.StartsAt, err = q.silenceTime(from); err != nil {
			return s, err
		}
	}
	if f.Get("for") == "" {
		s.EndsAt, err = q.silenceTime(f.Get("to"))
		return s, err
	}
	hours, err := strconv.Atoi(strings.TrimSuffix(f.Get("for"), "h"))
	if err != nil || !slices.Contains(quickSilences, hours) {
		return s, invalid("for is not 1h, 2h, 4h or 8h")
	}
	begin := s.StartsAt
	if begin.IsZero() {
		begin = q.s.o.Clock.Now()
	}
	s.EndsAt = begin.Add(time.Duration(hours) * time.Hour)
	return s, nil
}

func createSilence(q *request) error {
	s, err := q.typedSilence()
	if err == nil {
		_, err = q.SilenceAlerts(s)
	}
	if errcode.Is(err, errcode.SilenceInvalid) {
		x := q.refusal(err)
		return q.silencesView(x.Status, q.form, &x)
	}
	if err != nil {
		return err
	}
	return q.redirect(q.to("/alerts/silences").With("saved", "1"))
}

func endSilence(q *request) error {
	_, err := q.EndAlertSilence(q.vars["id"])
	if errcode.Is(err, errcode.SilenceEnded) { // somebody else did, or its time came
		x := q.refusal(err)
		return q.silencesView(x.Status, url.Values{}, &x)
	}
	if err != nil {
		return err
	}
	return q.redirect(q.to("/alerts/silences").With("saved", "1"))
}
