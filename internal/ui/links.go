// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The review of links (007 FR-006, FR-022): a person confirms or rejects one
// in the detail of a call, or in the list of those that wait for it.

var (
	linkParams   = []string{"state", "method", "below", "from", "to", "last", "cursor"}
	reviewFields = []string{"state", "note", "next"}
	reviewLinks  = access.Rule{Permission: access.ManageCorrelation}
)

var linkStates = map[string]string{
	api.Pending: i18n.Key("ui.links.state.pending"), string(correlation.Confirmed): i18n.Key("ui.links.state.confirmed"), string(correlation.Rejected): i18n.Key("ui.links.state.rejected"),
	string(correlation.Withdrawn): i18n.Key("ui.links.state.withdrawn"), api.AllLinks: i18n.Key("ui.links.state.all"),
}

// reviewLink is who reviewed a link, and what this person can say of it once
// both of its calls are stored.
func (q *request) reviewLink(k *api.Link, stored bool, next html.Address) html.Part {
	var parts []html.Part
	if r := k.Review; r != nil {
		text := html.T("ui.links.by", r.By, q.format.Time(r.At))
		if r.Note != nil {
			text = html.T("ui.links.by.note", r.By, q.format.Time(r.At), *r.Note)
		}
		parts = append(parts, html.P(html.Class("secondary acknowledged"), text))
	}
	if stored && q.may(reviewLinks) && k.State != string(correlation.Withdrawn) {
		id := "note-" + k.Legs[0] + "-" + k.Legs[1]
		form := []html.Part{html.Method("post"), html.Action(q.to("/calls/{uuid}/links/{other}", k.Legs[0], k.Legs[1])), hidden("next", next.String())}
		if k.Review != nil {
			parts = append(parts, html.Form(append(form[:len(form):len(form)], hidden("state", string(correlation.Automatic)), html.Div(html.Button(html.Type("submit"), html.T("ui.links.undo"))))...))
		}
		answer := func(state correlation.State, text html.Text) html.Part {
			return html.If(k.State != string(state), html.Button(html.Type("submit"), html.Name("state"), html.Value(string(state)), text))
		}
		parts = append(parts, html.Details(html.Class("answer"), html.Summary(html.Class("button"), html.T("ui.links.review")), html.Form(append(
			form, html.Class("form"),
			html.Div(html.Class("field"), html.Label(html.For(id), html.T("ui.findings.note")), html.TextArea(html.ID(id), html.Name("note"), html.Rows(2), html.MaxLength(storage.MaxNote))),
			html.P(html.Class("caption"), html.T("ui.links.review.about")),
			html.Div(html.Class("actions"), answer(correlation.Confirmed, html.T("ui.links.confirm")), answer(correlation.Rejected, html.T("ui.links.reject"))),
		)...)))
	}
	if len(parts) == 0 {
		return nil
	}
	return html.Div(append([]html.Part{html.Class("review")}, parts...)...)
}

// saveReview does it, and goes back to where the link was.
func saveReview(q *request) error {
	uuid := q.vars["uuid"]
	if _, err := q.ReviewLink(uuid, q.vars["other"], q.form.Get("state"), strings.ReplaceAll(q.form.Get("note"), "\r\n", "\n")); err != nil {
		return err
	}
	next, ok := q.s.pages.next(q.form.Get("next"))
	if !ok {
		next = q.to("/calls/{uuid}", uuid).At("legs")
	}
	return q.redirect(next)
}

// rejectedLinks are the links of a call that join nothing any more.
func (q *request) rejectedLinks(v *shownLegs) html.Part {
	if len(v.others) == 0 {
		return nil
	}
	uuid := q.vars["uuid"]
	return html.Details(html.Class("body"), html.ID("rejected"), html.Summary(html.T("ui.links.others", q.format.Number(int64(len(v.others))))), html.Ul(html.Class("links"), html.Each(v.others, func(k shownLink) html.Node {
		other := k.link.Legs[0]
		if other == uuid {
			other = k.link.Legs[1]
		}
		return html.Li(html.H3(html.Data(k.Title)), html.P(html.A(html.Href(q.to("/calls/{uuid}", other)), html.T("ui.links.other"))), drawEvidence(k.Lines), q.reviewLink(k.link, true, q.to("/calls/{uuid}", uuid).At("legs")))
	})))
}

// linksAddress is that of the list with another range.
func (q *request) linksAddress(r *api.LinksRequest, rng query.RangeText) html.Address {
	a, below := q.to("/correlation"), ""
	if r.ConfidenceBelow > 0 {
		below = strconv.Itoa(r.ConfidenceBelow)
	}
	for _, x := range []struct{ name, value string }{{"state", r.State}, {"method", r.Method}, {"below", below}, {"from", rng.From}, {"to", rng.To}, {"last", rng.Last}} {
		if x.value != "" {
			a = a.With(x.name, x.value)
		}
	}
	return a
}

// linksPage shows a range that does not move, as the list of findings does.
func linksPage(q *request) error {
	p := q.params
	r := api.LinksRequest{State: cmp.Or(p.Get("state"), api.Pending), Method: p.Get("method"), Limit: q.choice.PageSize, Cursor: p.Get("cursor")}
	if s := p.Get("below"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 100 {
			return invalid("below is not a number from 1 to 100")
		}
		r.ConfidenceBelow = n
	}
	r.Range = query.RangeText{From: p.Get("from"), To: p.Get("to")}
	if p.Has("last") || !canonical(r.Range.From) || !canonical(r.Range.To) {
		r.Range.Zone = q.zone()
		if last := p.Get("last"); last != "" || r.Range.From == "" && r.Range.To == "" {
			r.Range = query.RangeText{Last: last}
		}
		without, _ := q.SearchRanges()
		if rng, err := r.Range.Parse(q.s.o.Clock.Now().Truncate(time.Second), without); err == nil {
			return q.redirect(q.linksAddress(&r, absolute(rng.From, rng.To)))
		}
	}
	found, err := q.Links(r)
	if err != nil {
		x := q.refusal(err)
		return q.linksView(x.Status, &r, q.noLinks(&r, &x))
	}
	return q.linksView(http.StatusOK, &r, q.foundLinks(&r, found))
}

func (q *request) linksView(status int, r *api.LinksRequest, more html.Part) error {
	return q.show(status, view{title: html.T("ui.links.title"), body: []html.Part{q.linksForm(r), more}})
}

func (q *request) linksForm(r *api.LinksRequest) html.Node {
	states, methods := make([]option, 0, len(api.LinkStates)), []option{{"", html.T("ui.links.method.any")}}
	for _, s := range api.LinkStates {
		states = append(states, option{s, html.T(linkStates[s])})
	}
	for _, m := range correlation.Methods {
		methods = append(methods, option{string(m), html.T(methodNames[string(m)])})
	}
	field := func(id string, label html.Text, control html.Node) html.Node {
		return html.Div(html.Class("field"), html.Label(html.For(id), label), control)
	}
	without, most := q.SearchRanges()
	below := ""
	if r.ConfidenceBelow > 0 {
		below = strconv.Itoa(r.ConfidenceBelow)
	}
	return html.Form(
		html.Class("card query"), html.ID("choose"), html.Role("search"), html.Method("get"), html.Action(q.to("/correlation")),
		html.Div(
			html.Class("line"),
			field("state", html.T("ui.findings.state"), options("state", r.State, states)),
			field("method", html.T("ui.correlation.method"), options("method", r.Method, methods)),
			field("below", html.T("ui.links.below"), html.Input(html.ID("below"), html.Name("below"), html.Type("number"), html.Min(1), html.Max(100), html.Value(below))),
			html.If(q.may(manageCorrelation), html.A(html.Class("button"), html.ID("settings"), html.Href(q.to("/correlation/settings")), html.T("ui.links.settings"))),
		),
		html.Div(
			html.Class("line"),
			field("last", html.T("ui.links.found"), lastOf(ranges, r.Range, without, most)),
			q.momentField("from", html.T("ui.search.from"), r.Range.From), q.momentField("to", html.T("ui.search.to"), r.Range.To),
			html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.quality.show")),
			html.P(html.Class("caption"), html.T("ui.search.zone", cmp.Or(q.zone(), "UTC"))),
		),
	)
}

// noLinks says why there is no list, and what can be done.
func (q *request) noLinks(r *api.LinksRequest, x *api.Refusal) html.Part {
	var out html.Part
	switch {
	case x.Error.Code == errcode.SearchCursorInvalid:
		out = html.A(html.Class("button"), html.Href(q.linksAddress(r, r.Range)), html.T("ui.search.first"))
	case x.Status >= http.StatusInternalServerError || x.Wait > 0:
		out = html.A(html.Class("button"), html.Href(q.here()), html.Icon("refresh"), html.T("ui.search.retry"))
	}
	why := html.Div(html.ID("why"), html.Role("alert"), q.why(x))
	if out == nil {
		return why
	}
	return html.Group(why, html.Div(html.Class("card body"), html.P(out)))
}

func (q *request) foundLinks(r *api.LinksRequest, found *api.Links) html.Part {
	here, first := q.linksAddress(r, r.Range), r.Cursor == ""
	n := q.format.Number(int64(len(found.Links)))
	count := html.T("ui.links.count", n)
	switch {
	case found.Next != nil:
		count = html.T("ui.links.count.more", n)
	case len(found.Links) == 1:
		count = html.T("ui.links.count.one")
	}
	var body html.Node = html.Div(html.Class("empty"), html.P(html.T("ui.links.none")))
	if len(found.Links) > 0 {
		body = q.linkTable(found.Links, q.here())
	}
	length := query.LastText(found.Range.To.Sub(found.Range.From))
	foot := html.Div(html.Class("body actions"), html.If(!first, html.A(html.Class("button"), html.Href(here), html.T("ui.search.first"))))
	if found.Next != nil {
		foot = html.Div(html.Class("body actions"), html.If(!first, html.A(html.Class("button"), html.Href(here), html.T("ui.search.first"))),
			html.A(html.Class("button"), html.ID("next"), html.Href(here.With("cursor", *found.Next)), html.T("ui.search.next"), html.Icon("right")))
	}
	return html.Div(
		html.Class("card"),
		html.Header(
			html.H2(html.ID("count"), count),
			html.Span(html.Class("caption"), html.T("ui.search.covers", q.format.Time(found.Range.From), q.format.Time(found.Range.To))),
			html.A(html.Class("button"), html.ID("again"), html.Href(q.linksAddress(r, query.RangeText{Last: length})), html.Icon("refresh"), html.T("ui.search.again")),
		),
		body, html.If(!first || found.Next != nil, foot),
	)
}

func (q *request) linkTable(links []api.LinkedLegs, next html.Address) html.Node {
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "count"), html.Table(
		html.ID("found"), html.Class("pairs-of-legs"), html.Aria("labelledby", "count"),
		html.THead(html.Tr(col(html.T("ui.links.first")), col(html.T("ui.links.second")), col(html.T("ui.legs.link")))),
		html.TBody(html.Each(links, func(x api.LinkedLegs) html.Node {
			k := &x.Link
			shown := q.link(k, firstAndSecond(k))
			joins := correlation.State(k.State).Joins()
			return html.Tr(
				html.DataAttr("row", k.Legs[0]+" "+k.Legs[1]), html.Td(q.sideOfLink(&x.Legs[0])), html.Td(q.sideOfLink(&x.Legs[1])),
				html.Td(
					html.P(html.B(html.Data(shown.Title))), html.P(html.Class("caption"), html.T("ui.links.found_at", q.format.Time(k.FoundAt))), drawEvidence(shown.Lines),
					html.If(joins, html.P(html.A(html.Href(q.to("/calls/{uuid}/whole", k.Legs[0]).With("leg", k.Legs[0]).And("leg", k.Legs[1])), html.T("ui.links.both")))),
					q.reviewLink(k, x.Legs[0].State == search.CallStored && x.Legs[1].State == search.CallStored, next),
				),
			)
		})),
	))
}

// sideOfLink is a leg with what is compared at a glance, in the same order
// in both.
func (q *request) sideOfLink(l *api.Leg) html.Node {
	f := q.format
	var duration *string
	if l.DurationMS != nil {
		duration = new(f.Duration(time.Duration(*l.DurationMS) * time.Millisecond))
	}
	result := l.Outcome
	switch {
	case l.State == search.CallLive:
		result = q.say(html.T("ui.detail.state.live"))
	case deref(l.Outcome) == "answered":
		result = q.say(html.T("ui.outcome.answered"))
	}
	line := func(term html.Text, value *string, more ...html.Part) html.Node {
		return html.Group(html.Dt(term), html.Dd(append(more, or(value))...))
	}
	return html.Group(
		html.P(html.A(html.Href(q.to("/calls/{uuid}", l.CallUUID)), html.B(or(l.Caller), html.Data(" → "), or(l.Callee)))),
		html.Dl(html.Class("pairs"),
			line(html.T("ui.legs.start"), new(f.Exact(l.StartedAt)+" · "+f.Date(l.StartedAt))),
			line(html.T("ui.media.addresses"), new(cmp.Or(deref(l.Src), "–")+" → "+cmp.Or(deref(l.Dst), "–"))),
			line(html.T("ui.call.nodes"), new(strings.Join(l.NodeIDs, ", "))),
			line(html.T("ui.call.duration"), duration),
			line(html.T("ui.call.outcome"), result, errorCode(deref(result))),
		),
	)
}
