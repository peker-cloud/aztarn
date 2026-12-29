// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/audit"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The audit viewer (008 FR-025): both records in one list.

var (
	viewAudit    = access.Rule{Permission: access.ViewAudit, Whole: true}
	auditParams  = append([]string{"from", "to", "last", "cursor"}, api.AuditFilters...)
	exportParams = append([]string{"from", "to", "format"}, api.AuditFilters...)
)

const (
	auditDay  = 24 * time.Hour
	auditMost = 100 * 365 * auditDay
)

var auditRanges = append(ranges[:len(ranges):len(ranges)],
	recentRange{30 * auditDay, i18n.Key("ui.audit.last.30d")}, recentRange{90 * auditDay, i18n.Key("ui.audit.last.90d")}, recentRange{365 * auditDay, i18n.Key("ui.audit.last.365d")},
)

type textOf struct{ value, key string }

func textIn(list []textOf, value string) html.Text {
	for _, x := range list {
		if x.value == value {
			return html.T(x.key)
		}
	}
	return html.Data(value)
}

// auditActions are those of both records, as the list shows them.
var auditActions = []textOf{
	{"token_create", i18n.Key("ui.audit.does.token_create")},
	{"agent_revoke", i18n.Key("ui.audit.does.agent_revoke")},
	{"config_reload", i18n.Key("ui.audit.does.config_reload")},
	{"storage_rehydrate", i18n.Key("ui.audit.does.storage_rehydrate")},
	{"storage_restore", i18n.Key("ui.audit.does.storage_restore")},
	{"api_token.create", i18n.Key("ui.audit.does.api_token.create")},
	{"api_token.revoke", i18n.Key("ui.audit.does.api_token.revoke")},
	{"api_token.renew", i18n.Key("ui.audit.does.api_token.renew")},
	{"api_token.permissions", i18n.Key("ui.audit.does.api_token.permissions")},
	{"api_token.owner", i18n.Key("ui.audit.does.api_token.owner")},
	{"definitions.change", i18n.Key("ui.audit.does.definitions.change")},
	{"definitions.confirm", i18n.Key("ui.audit.does.definitions.confirm")},
	{"definitions.reset", i18n.Key("ui.audit.does.definitions.reset")},
	{"suppression.create", i18n.Key("ui.audit.does.suppression.create")},
	{"suppression.end", i18n.Key("ui.audit.does.suppression.end")},
	{"alert_silence.create", i18n.Key("ui.audit.does.alert_silence.create")},
	{"alert_silence.end", i18n.Key("ui.audit.does.alert_silence.end")},
	{"alert_destination.test", i18n.Key("ui.audit.does.alert_destination.test")},
	{"link.review", i18n.Key("ui.audit.does.link.review")},
	{"statistics.recompute", i18n.Key("ui.audit.does.statistics.recompute")},
	{"user.create", i18n.Key("ui.audit.does.user.create")},
	{"user.change", i18n.Key("ui.audit.does.user.change")},
	{"user.disable", i18n.Key("ui.audit.does.user.disable")},
	{"user.enable", i18n.Key("ui.audit.does.user.enable")},
	{"user.delete", i18n.Key("ui.audit.does.user.delete")},
	{"user.password", i18n.Key("ui.audit.does.user.password")},
	{"user.second_factor", i18n.Key("ui.audit.does.user.second_factor")},
	{"user.unlock", i18n.Key("ui.audit.does.user.unlock")},
	{"user.sessions_end", i18n.Key("ui.audit.does.user.sessions_end")},
	{"role.create", i18n.Key("ui.audit.does.role.create")},
	{"role.change", i18n.Key("ui.audit.does.role.change")},
	{"role.delete", i18n.Key("ui.audit.does.role.delete")},
	{"mapping.create", i18n.Key("ui.audit.does.mapping.create")},
	{"mapping.change", i18n.Key("ui.audit.does.mapping.change")},
	{"mapping.delete", i18n.Key("ui.audit.does.mapping.delete")},
	{"sign_in.tokens", i18n.Key("ui.audit.does.sign_in.tokens")},
	{"audit.export", i18n.Key("ui.audit.does.audit.export")},
	{"audit.expired", i18n.Key("ui.audit.does.audit.expired")},
	{"search", i18n.Key("ui.audit.does.search")},
	{"deep_search.create", i18n.Key("ui.audit.does.deep_search.create")},
	{"deep_search.cancel", i18n.Key("ui.audit.does.deep_search.cancel")},
	{"deep_search.read_matches", i18n.Key("ui.audit.does.deep_search.read_matches")},
	{"call.*", i18n.Key("ui.audit.does.call.any")},
	{"call.open", i18n.Key("ui.audit.does.call.open")},
	{"call.read_raw", i18n.Key("ui.audit.does.call.read_raw")},
	{"live.search", i18n.Key("ui.audit.does.live.search")},
	{"live.subscribe", i18n.Key("ui.audit.does.live.subscribe")},
	{"live.end", i18n.Key("ui.audit.does.live.end")},
	{"transactions.search", i18n.Key("ui.audit.does.transactions.search")},
	{"access.denied", i18n.Key("ui.audit.does.access.denied")},
	{"session.begin", i18n.Key("ui.audit.does.session.begin")},
	{"session.end", i18n.Key("ui.audit.does.session.end")},
	{"finding.acknowledge", i18n.Key("ui.audit.does.finding.acknowledge")},
	{"finding.undo", i18n.Key("ui.audit.does.finding.undo")},
	{"alert.view", i18n.Key("ui.audit.does.alert.view")},
	{"correlation.pairs", i18n.Key("ui.audit.does.correlation.pairs")},
	{"audit.search", i18n.Key("ui.audit.does.audit.search")},
	{"sso.test", i18n.Key("ui.audit.does.sso.test")},
	{"records.expired", i18n.Key("ui.audit.does.records.expired")},
}

// auditObjects are the parts of what an action was about, in the order in
// which they are shown.
var auditObjects = []textOf{
	{"target", i18n.Key("ui.audit.of.target")},
	{"query", i18n.Key("ui.audit.of.query")},
	{"saved", i18n.Key("ui.audit.of.saved")},
	{"from", i18n.Key("ui.audit.of.from")},
	{"to", i18n.Key("ui.audit.of.to")},
	{"text", i18n.Key("ui.audit.of.text")},
	{"header", i18n.Key("ui.audit.of.header")},
	{"call", i18n.Key("ui.audit.of.call")},
	{"transaction", i18n.Key("ui.audit.of.transaction")},
	{"job", i18n.Key("ui.audit.of.job")},
	{"rule", i18n.Key("ui.audit.of.rule")},
	{"state", i18n.Key("ui.audit.of.state")},
	{"severity", i18n.Key("ui.audit.of.severity")},
	{"method", i18n.Key("ui.audit.of.method")},
	{"session", i18n.Key("ui.audit.of.session")},
	{"pairs", i18n.Key("ui.audit.of.pairs")},
	{"reason", i18n.Key("ui.audit.of.reason")},
	{"provider", i18n.Key("ui.audit.of.provider")},
	{"groups", i18n.Key("ui.audit.of.groups")},
	{"roles", i18n.Key("ui.audit.of.roles")},
	{"api_token", i18n.Key("ui.audit.of.api_token")},
	{"expired", i18n.Key("ui.audit.of.expired")},
	{"last_sha256", i18n.Key("ui.audit.of.last_sha256")},
}

var (
	auditResults = []textOf{{"ok", i18n.Key("ui.audit.result.ok")}, {"partial", i18n.Key("ui.audit.result.partial")}, {"refused", i18n.Key("ui.audit.result.refused")}, {"error", i18n.Key("ui.audit.result.error")}}
	auditRecords = []textOf{{audit.Administrative, i18n.Key("ui.audit.record.administrative")}, {audit.Access, i18n.Key("ui.audit.record.access")}}
)

func (q *request) auditAddress(path string, r *api.AuditRequest, rng query.RangeText) html.Address {
	a, f := q.to(path), &r.Filter
	for i, v := range []string{f.User, f.Token, f.Action, f.Object, f.Address, f.Result, f.Record} {
		if v != "" {
			a = a.With(api.AuditFilters[i], v)
		}
	}
	for _, x := range []struct{ name, value string }{{"from", rng.From}, {"to", rng.To}, {"last", rng.Last}} {
		if x.value != "" {
			a = a.With(x.name, x.value)
		}
	}
	return a
}

// auditPage shows a range that does not move, as the list of findings does.
func auditPage(q *request) error {
	p := q.params
	r := api.AuditRequest{Filter: api.AuditFilterOf(p), Limit: q.choice.PageSize, Cursor: p.Get("cursor"), Range: query.RangeText{From: p.Get("from"), To: p.Get("to")}}
	if p.Has("last") || !canonical(r.Range.From) || !canonical(r.Range.To) {
		r.Range.Zone = q.zone()
		if last := p.Get("last"); last != "" || r.Range.From == "" && r.Range.To == "" {
			r.Range = query.RangeText{Last: last}
		}
		if rng, err := r.Range.Parse(q.s.o.Clock.Now().Truncate(time.Second).Add(time.Second), auditDay); err == nil {
			return q.redirect(q.auditAddress("/audit", &r, absolute(rng.From, rng.To)))
		}
	}
	found, err := q.AuditRecords(r)
	if err != nil {
		x := q.refusal(err)
		return q.auditView(x.Status, &r, q.noRecords(&r, &x))
	}
	return q.auditView(http.StatusOK, &r, q.foundRecords(&r, found))
}

func (q *request) auditView(status int, r *api.AuditRequest, more html.Part) error {
	return q.show(status, view{title: html.T("ui.audit.title"), body: []html.Part{q.auditForm(r), more}})
}

func (q *request) auditForm(r *api.AuditRequest) html.Node {
	field := func(id string, label html.Text, control html.Node) html.Node {
		return html.Div(html.Class("field"), html.Label(html.For(id), label), control)
	}
	text := func(id string, label html.Text, value string, more ...html.Part) html.Node {
		return field(id, label, html.Input(append([]html.Part{html.ID(id), html.Name(id), html.Type("text"), html.AutoComplete("off"), html.MaxLength(256), html.Value(value)}, more...)...))
	}
	list := func(id string, label html.Text, value string, any html.Text, of []textOf) html.Node {
		l := []option{{"", any}}
		for _, x := range of {
			l = append(l, option{x.value, html.T(x.key)})
		}
		if value != "" && !slices.ContainsFunc(of, func(x textOf) bool { return x.value == value }) {
			l = append(l, option{value, html.Data(value)})
		}
		return field(id, label, options(id, value, l))
	}
	f := &r.Filter
	return html.Form(
		html.Class("card query"), html.ID("choose"), html.Role("search"), html.Method("get"), html.Action(q.to("/audit")),
		html.Div(
			html.Class("line"),
			text("object", html.T("ui.audit.object"), f.Object, html.Placeholder(html.T("ui.audit.object.hint"))), text("user", html.T("ui.audit.user"), f.User),
			list("action", html.T("ui.audit.action"), f.Action, html.T("ui.audit.any"), auditActions),
		),
		html.Div(
			html.Class("line"),
			list("record", html.T("ui.audit.record"), f.Record, html.T("ui.audit.both"), auditRecords), list("result", html.T("ui.audit.result"), f.Result, html.T("ui.audit.any"), auditResults),
			text("address", html.T("ui.audit.address"), f.Address), text("token", html.T("ui.audit.token"), f.Token),
		),
		html.Div(
			html.Class("line"),
			field("last", html.T("ui.audit.when"), lastOf(auditRanges, r.Range, auditDay, auditMost)),
			q.momentField("from", html.T("ui.search.from"), r.Range.From), q.momentField("to", html.T("ui.search.to"), r.Range.To),
			html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.quality.show")),
			html.P(html.Class("caption"), html.T("ui.search.zone", cmp.Or(q.zone(), "UTC"))),
		),
	)
}

func (q *request) noRecords(r *api.AuditRequest, x *api.Refusal) html.Part {
	why := html.Div(html.ID("why"), html.Role("alert"), q.why(x))
	switch {
	case x.Error.Code == errcode.SearchCursorInvalid:
		return html.Group(why, html.P(html.A(html.Class("button"), html.Href(q.auditAddress("/audit", r, r.Range)), html.T("ui.search.first"))))
	case x.Status >= http.StatusInternalServerError || x.Wait > 0:
		return html.Group(why, html.P(html.A(html.Class("button"), html.Href(q.here()), html.Icon("refresh"), html.T("ui.search.retry"))))
	}
	return why
}

// chain says what the last verification of the records found.
func (q *request) chain(c *audit.Chain) html.Node {
	switch {
	case c == nil:
		return html.P(html.ID("chain"), html.Class("secondary"), html.T("ui.audit.chain.waiting"))
	case len(c.Where) > 0:
		return html.Div(html.ID("chain"), notice("notice-level", "about", html.P(html.T("ui.audit.chain.altered", strings.Join(c.Where, "; "), q.format.Time(c.CheckedAt)))))
	}
	return html.P(html.ID("chain"), html.Class("secondary"), html.T("ui.audit.chain.ok", q.format.Time(c.CheckedAt)))
}

func (q *request) foundRecords(r *api.AuditRequest, found *api.AuditRecords) html.Part {
	here, first := q.auditAddress("/audit", r, r.Range), r.Cursor == ""
	n := q.format.Number(int64(len(found.Records)))
	count := html.T("ui.audit.count", n)
	switch {
	case found.Next != nil:
		count = html.T("ui.audit.count.more", n)
	case len(found.Records) == 1:
		count = html.T("ui.audit.count.one")
	}
	var body html.Node = html.Group()
	switch {
	case len(found.Records) > 0:
		body = q.recordTable(r, found.Records)
	case !found.Partial:
		body = html.Div(html.Class("empty"), html.P(html.T("ui.audit.none")))
	}
	var foot []html.Part
	if !first {
		foot = append(foot, html.A(html.Class("button"), html.Href(here), html.T("ui.search.first")))
	}
	if found.Next != nil {
		next := html.T("ui.search.next")
		if found.Partial {
			next = html.T("ui.audit.go_on")
		}
		foot = append(foot, html.A(html.Class("button"), html.ID("next"), html.Href(here.With("cursor", *found.Next)), next, html.Icon("right")))
	}
	export := q.auditAddress("/audit/export", r, r.Range)
	return html.Div(
		q.chain(found.Chain),
		html.If(found.Partial, html.Div(html.ID("partial"), notice("info", "about", html.P(html.T("ui.audit.partial"))))),
		html.Div(
			html.Class("card"),
			html.Header(
				html.H2(html.ID("count"), count),
				html.A(html.Class("button"), html.ID("csv"), html.Href(export.With("format", audit.CSV)), html.T("ui.audit.export.csv")),
				html.A(html.Class("button"), html.ID("json"), html.Href(export.With("format", audit.JSON)), html.T("ui.audit.export.json")),
			),
			body, html.If(len(foot) > 0, html.Div(append([]html.Part{html.Class("body actions")}, foot...)...)),
		),
	)
}

func (q *request) recordTable(r *api.AuditRequest, list []audit.JSONEntry) html.Node {
	times := q.format.Over(list[len(list)-1].At, list[0].At)
	by := func(name, value string) html.Address {
		x := api.AuditRequest{}
		switch name {
		case "user":
			x.Filter.User = value
		case "token":
			x.Filter.Token = value
		case "address":
			x.Filter.Address = value
		}
		return q.auditAddress("/audit", &x, r.Range)
	}
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "count"), html.Table(
		html.ID("records"), html.Aria("labelledby", "count"),
		html.THead(html.Tr(
			col(html.T("ui.system.event.at", times.Heading())), col(html.T("ui.audit.who")), col(html.T("ui.audit.action")), col(html.T("ui.audit.object")),
			col(html.T("ui.audit.from")), col(html.T("ui.audit.result")),
		)),
		html.TBody(html.Each(list, func(e audit.JSONEntry) html.Node {
			result := []html.Part{textIn(auditResults, e.Result)}
			if e.Code != nil {
				result = append(result, html.Span(html.Class("caption block"), html.Data(*e.Code)))
			}
			return html.Tr(
				html.DataAttr("action", e.Action), html.Td(html.Class("time"), html.Data(times.Cell(e.At))), html.Td(q.whoDid(e.Who, by)),
				html.Td(textIn(auditActions, e.Action), html.Span(html.Class("caption block"), html.Data(e.Action)), html.If(e.Until != nil, html.Span(html.Class("caption block"), q.many(&e)))),
				html.Td(html.Class("wide"), q.whatAbout(&e), wholeRecord(&e)),
				html.Td(html.Each(some(e.From), func(s string) html.Node { return html.A(html.Href(by("address", s)), html.Data(s)) })), html.Td(result...),
			)
		})),
	))
}

func some(s *string) []string {
	if s == nil {
		return nil
	}
	return []string{*s}
}

func (q *request) many(e *audit.JSONEntry) html.Part {
	if e.Until == nil {
		return nil
	}
	return html.T("ui.audit.times", q.format.Number(int64(e.Count)), q.format.Time(*e.Until))
}

func (q *request) whoDid(who *audit.JSONWho, by func(name, value string) html.Address) html.Node {
	if who == nil {
		return html.Span(html.Class("secondary"), html.T("ui.audit.nobody"))
	}
	name, field, kind := cmp.Or(who.Name, deref(who.ID)), "user", html.Part(nil)
	switch who.Kind {
	case "token":
		field, kind = "token", html.Span(html.Class("caption block"), html.T("ui.audit.kind.token"))
	case "process":
		kind = html.Span(html.Class("caption block"), html.T("ui.audit.kind.process"))
	}
	return html.Div(
		html.A(html.Href(by(field, cmp.Or(deref(who.ID), name))), html.Data(name)), kind,
		html.Each(some(who.Token), func(id string) html.Node {
			return html.A(html.Class("caption block"), html.Href(by("token", id)), html.T("ui.audit.through", id))
		}),
	)
}

// asJSON writes the characters of HTML as they are: whoever shows the text
// escapes it.
func asJSON(v any, indent string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", indent)
	_ = e.Encode(v) // it came from JSON
	return strings.TrimSuffix(b.String(), "\n")
}

// whatAbout are the parts of the object of a record, and what changed.
func (q *request) whatAbout(e *audit.JSONEntry) html.Node {
	var parts []html.Part
	line := func(key string, value ...html.Part) {
		parts = append(parts, html.Div(append([]html.Part{html.Class("about-record"), html.Span(html.Class("secondary"), textIn(auditObjects, key), html.Data(": "))}, value...)...))
	}
	for _, k := range auditObjects {
		v, ok := e.Object[k.value]
		if !ok {
			continue
		}
		s, isText := v.(string)
		switch {
		case !isText:
			if l, ok := v.([]any); ok {
				each := make([]string, len(l))
				for i, x := range l {
					if each[i], ok = x.(string); !ok {
						each[i] = asJSON(x, "")
					}
				}
				line(k.value, html.Data(strings.Join(each, "; ")), html.If(len(l) == 0, absent()))
				continue
			}
			line(k.value, html.Data(asJSON(v, "")))
		case k.value == "call" && q.Who.Can(access.ViewCalls):
			line(k.value, html.A(html.Href(q.to("/calls/{uuid}", s)), html.Data(s)))
		case k.value == "from" || k.value == "to":
			if at, err := time.Parse(time.RFC3339Nano, s); err == nil {
				s = q.format.Time(at)
			}
			line(k.value, html.Data(s))
		case k.value == "target":
			if name := q.AuditedName(e.Action, s); name != "" {
				line(k.value, html.Data(name), html.Data(" "), html.Span(html.Class("caption"), html.Data(s)))
				continue
			}
			line(k.value, html.Data(s))
		case s != "":
			line(k.value, html.Data(s))
		}
	}
	for _, c := range e.Changes {
		parts = append(parts, html.Div(html.Class("about-record change"), html.Data(c)))
	}
	return html.Div(parts...)
}

// wholeRecord has every part of a record, as the API gives it.
func wholeRecord(e *audit.JSONEntry) html.Node {
	return html.Details(html.Class("record"), html.Summary(html.Class("caption"), html.T("ui.audit.whole")), html.Pre(html.Class("raw"), html.Reached(), html.Role("region"), html.AriaLabel(html.T("ui.audit.whole")), html.Data(asJSON(e, "  "))))
}

// auditExport downloads the records of a range and filters.
func auditExport(q *request) error {
	r := api.AuditRequest{Filter: api.AuditFilterOf(q.params), Range: query.RangeText{From: q.params.Get("from"), To: q.params.Get("to")}}
	format := cmp.Or(q.params.Get("format"), audit.CSV)
	end := func() error { return nil }
	err := q.ExportAudit(r, format, func() (w io.Writer, err error) {
		api.ExportHeaders(q.w.Header(), format, q.s.o.Clock.Now())
		w, end = q.Begin()
		return w, nil
	})
	if err != nil {
		return err
	}
	return end()
}

// openedBy leads to who opened a call, for who may read the records.
func (q *request) openedBy(uuid string, since time.Time) html.Part {
	if !q.may(viewAudit) {
		return nil
	}
	r := api.AuditRequest{Filter: audit.Filter{Action: "call.*", Object: uuid}}
	return html.A(html.Class("button"), html.ID("opened"), html.Href(q.auditAddress("/audit", &r, query.RangeText{From: since.UTC().Format(time.RFC3339Nano)})), html.T("ui.audit.opened"))
}
