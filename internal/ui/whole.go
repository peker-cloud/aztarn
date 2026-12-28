// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/ladder"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// wholePage shows several legs as one call: one flow, and the media of each
// leg in the order of the route (007 FR-024). Inside a leg it is what the
// page of that call has.
func wholePage(q *request) error {
	page, err := q.positive("page", 1)
	if err != nil {
		return err
	}
	at, err := q.positive("m", 0)
	if err != nil {
		return err
	}
	uuid := q.vars["uuid"]
	w, err := q.OpenWhole(uuid, q.params["leg"])
	if err != nil {
		return err
	}
	if at > 0 && at <= w.Count() && !q.params.Has("page") {
		page = (at-1)/messagesPerPage + 1
	}
	raw := q.Who.Can(access.ViewRaw)
	v := q.legs(&api.CallGroup{Group: w.Group}, uuid)
	number, in, visit := map[string]int{}, map[string]bool{}, newVisit()
	live := false
	for i := range w.Group.Legs {
		number[w.Group.Legs[i].CallUUID] = i + 1
	}
	for _, l := range w.Legs {
		in[l.Call.CallUUID] = true
		live = live || l.State == search.CallLive
	}
	first := (page - 1) * messagesPerPage
	flow := []html.Part{
		html.ID("whole"), html.Class("card"), html.DataAttr("uuid", uuid), html.DataAttr("zone", q.location().String()), html.DataAttr("m", strconv.Itoa(at)),
		html.DataAttr("first", strconv.Itoa(first)), html.DataAttr("cursor", w.Cursor(first)),
	}
	data := func(leg string) []html.Part {
		out := []html.Part{html.DataAttr("leg", leg)}
		if !in[leg] {
			return out
		}
		out = append(out, html.DataAttr("shown", "yes"))
		if raw {
			out = append(out, html.DataAttr("raw", q.to("/calls/{uuid}/raw", leg).With("visit", visit).String()))
		}
		for i := range w.Group.Legs {
			if l := &w.Group.Legs[i]; l.CallUUID == leg && l.State == search.CallLive {
				out = append(out, html.DataAttr("live", l.CallID))
			}
		}
		return out
	}
	start := &w.Group.Legs[0]
	body := []html.Part{
		html.Div(append(
			flow,
			html.Header(
				html.H2(html.Class("parties"), html.ID("legs-title"), or(start.Caller), html.Data(" → "), or(start.Callee)),
				html.A(html.Class("button"), html.ID("back"), html.Href(q.to("/calls/{uuid}", uuid)), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.detail.back_to_call")),
				html.Button(html.Type("button"), html.Hidden, html.ID("copy-link"), html.Icon("link"), html.T("ui.detail.copy_link")),
			),
			html.Form(
				html.Method("get"), html.Action(q.to("/calls/{uuid}/whole", uuid)), html.ID("choice"), q.legTable(v, in, data),
				html.If(len(w.Group.Legs) > 1, html.P(
					html.Class("body actions"), html.Button(html.T("ui.whole.choose")),
					html.If(overLimit(w.Group), html.Span(html.Class("caption"), html.T("ui.whole.limit", strconv.Itoa(len(w.Group.Legs)), strconv.Itoa(ladder.MaxLegs)))),
				)),
			),
			q.legsMore(v),
		)...),
		html.Div(html.ID("notices"), html.Each(q.wholeRemarks(w, number), func(r remark) html.Node { return notice(r.Class, r.Class, html.P(html.Data(r.Text))) })),
		q.flowCard(w, number, page, at, raw, live),
	}
	for _, l := range w.Legs {
		if l.DetailState != string(storage.StateFound) {
			continue
		}
		a, err := q.analyzed(l)
		if err != nil {
			return err
		}
		body = append(body, q.legMedia(l, a, number[l.Call.CallUUID]))
	}
	return q.show(http.StatusOK, view{title: html.T("ui.whole.title"), body: body, script: "whole.js"})
}

// wholeRemarks are those of each leg, with its number.
func (q *request) wholeRemarks(w *api.Whole, number map[string]int) []remark {
	out := []remark{}
	for _, l := range w.Legs {
		for _, r := range q.remarks(l) {
			r.Text = q.in(html.T("ui.legs.leg", strconv.Itoa(number[l.Call.CallUUID]))) + ": " + r.Text
			out = append(out, r)
		}
	}
	return out
}

func (q *request) flowCard(w *api.Whole, number map[string]int, page, at int, raw, live bool) html.Node {
	uuid, first := q.vars["uuid"], (page-1)*messagesPerPage
	opened := map[string]*api.Opened{}
	for _, l := range w.Legs {
		opened[l.Call.CallUUID] = l
	}
	var rows []html.Part
	for i, m := range w.Messages(first, first+messagesPerPage) {
		n := strconv.Itoa(number[m.Leg])
		leg := html.Td(html.Span(html.Class("leg"), html.Title(html.T("ui.legs.leg", n)), html.Data(n)))
		rows = append(rows, q.messageRow(opened[m.Leg], &m.Message, first+i+1 == at, raw, leg))
	}
	head := html.Header(
		html.H2(html.ID("messages"), html.T("ui.detail.messages")),
		html.Span(html.ID("live"), html.Class("caption"), html.Hidden),
		html.If(raw, html.Button(html.Type("button"), html.Hidden, html.ID("raw-button"), html.DataAttr("key", "r"), html.Aria("expanded", "false"), html.Aria("controls", "raw"), html.T("ui.detail.raw"))),
	)
	if len(rows) == 0 {
		return html.Div(html.Class("card"), html.ID("flow"), head, html.Div(html.Class("empty"), html.P(html.T("ui.detail.messages.none"))))
	}
	when := w.Group.Legs[0].StartedAt
	columns := []html.Part{
		html.Th(html.Scope("col"), html.T("ui.legs.number")), html.Th(html.Scope("col"), html.T("ui.detail.time", q.format.Date(when), q.format.Zone(when))), html.Th(html.Scope("col"), html.T("ui.detail.message")),
		html.Th(html.Scope("col"), html.T("ui.detail.sender")), html.Th(html.Scope("col"), html.T("ui.detail.receiver")), html.Th(html.Scope("col"), html.T("ui.call.nodes")), html.Th(html.Scope("col"), html.T("ui.call.marks")),
	}
	to := func(n int) html.Address {
		a := q.to("/calls/{uuid}/whole", uuid)
		for _, l := range q.params["leg"] {
			a = a.With("leg", strings.ToLower(l))
		}
		return a.With("page", strconv.Itoa(n))
	}
	return html.Div(
		html.Class("card"), html.ID("flow"), head,
		html.If(len(w.Legs) > 1, html.P(html.Class("body secondary"), html.ID("order"), html.T("ui.whole.order", q.largest(w.Largest)))),
		html.If(!raw, html.P(html.Class("body secondary"), html.T("ui.detail.raw.permission"))),
		html.If(live, html.NoScript(html.P(html.Class("body secondary"), html.T("ui.detail.live.noscript")))),
		html.Div(
			html.Class("columns"),
			html.Div(
				html.Div(html.ID("list"), html.Div(
					html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "messages"),
					html.Table(html.Aria("labelledby", "messages"), html.THead(html.Tr(columns...)), html.TBody(rows...)),
				)),
				q.parts(w.Count(), page, to),
			),
			html.If(raw, html.Section(html.ID("raw"), html.Class("reader"), html.Hidden, html.AriaLabel(html.T("ui.detail.raw")))),
		),
	)
}

// largest writes the largest correction of the clocks.
func (q *request) largest(d time.Duration) string {
	if d < 50*time.Microsecond {
		return "0 ms"
	}
	return strings.TrimPrefix(q.shift(d), "+")
}
