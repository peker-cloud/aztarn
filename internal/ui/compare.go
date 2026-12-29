// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/calldiff"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// Two calls side by side (R-11).

// comparePage compares the calls a and b. The form of a list sends the two
// that were chosen as call, and is sent on to their address.
func comparePage(q *request) error {
	if chosen := q.params["call"]; len(chosen) > 0 || q.params.Get("a") == "" && q.params.Get("b") == "" {
		if len(chosen) != 2 {
			return errcode.New(errcode.APIRequestInvalid, errcode.Say(i18n.Key("compare.error.two")))
		}
		return q.redirect(q.to("/compare").With("a", chosen[0]).With("b", chosen[1]))
	}
	uuids := [2]string{q.params.Get("a"), q.params.Get("b")}
	if uuids[0] == "" || uuids[1] == "" || strings.EqualFold(uuids[0], uuids[1]) {
		return errcode.New(errcode.APIRequestInvalid, errcode.Say(i18n.Key("compare.error.two")))
	}
	raw, all := q.Who.Can(access.ViewRaw), q.params.Get("all") != ""
	var calls [2]*api.Opened
	var sides [2]calldiff.Side
	keys := false // hidden in what is compared
	for i, id := range uuids {
		c, err := q.OpenCall(id, raw)
		if err != nil {
			return err
		}
		calls[i], sides[i] = c, calldiff.Side{UUID: c.Call.CallUUID, Messages: func(yield func(api.Message) bool) {
			for m := range c.Messages {
				keys = keys || m.KeysHidden
				if !yield(m) {
					return
				}
			}
		}}
		for _, f := range q.compared(c) {
			sides[i].Summary = append(sides[i].Summary, calldiff.Value{Name: f.name, Text: f.value})
		}
	}
	d := calldiff.Compare(sides[0], sides[1], all)
	to := q.to("/compare").With("a", d.First).With("b", d.Second)
	other := html.A(html.Class("button"), html.ID("all"), html.Href(to.With("all", "1")), html.T("ui.compare.all"))
	if all {
		other = html.A(html.Class("button"), html.ID("all"), html.Href(to), html.T("ui.compare.less"))
	}
	body := []html.Part{
		html.Div(
			html.Class("card"), html.ID("compare"),
			html.Header(
				html.H2(html.T("ui.compare.calls")),
				html.A(html.Class("button"), html.ID("back"), html.Href(q.to("/search")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.detail.back")),
				html.A(html.Class("button"), html.ID("swap"), html.Href(q.swapped(d, all)), html.T("ui.compare.swap")),
				other,
			),
			html.If(!all, html.P(html.Class("body secondary"), html.T("ui.compare.about"))),
			q.summaryTable(calls, d),
		),
		html.If(!raw, notice("", "about", html.P(html.ID("no-raw"), html.T("ui.compare.raw.permission")))), html.If(keys, keysHidden()),
		html.If(d.Cut, notice("warning", "warning", html.P(html.ID("cut"), html.T("ui.compare.cut", q.format.Number(calldiff.MaxMessages))))),
	}
	for i, c := range calls {
		for _, r := range q.remarks(c) {
			body = append(body, notice(r.Class, r.Class, html.P(html.T(sideNames[i]), html.Data(": "+r.Text))))
		}
		if c.State == search.CallLive {
			body = append(body, notice("", "about", html.P(html.T(sideNames[i]), html.Data(": "), html.T("ui.compare.live"))))
		}
	}
	return q.show(http.StatusOK, view{title: html.T("ui.compare.title"), script: "compare.js", body: append(body, q.comparedMessages(calls, d, raw))})
}

func (q *request) swapped(d *calldiff.Comparison, all bool) html.Address {
	to := q.to("/compare").With("a", d.Second).With("b", d.First)
	if all {
		to = to.With("all", "1")
	}
	return to
}

// compared is the summary of a call, with the time that its answer took.
func (q *request) compared(c *api.Opened) []fact {
	out := q.summary(c)
	var after *string
	if t := c.Call.AnsweredAt; t != nil {
		after = new(q.format.Millis(t.Sub(c.Call.FirstAt)))
	}
	i := slices.IndexFunc(out, func(f fact) bool { return f.name == "srd" })
	return slices.Insert(out, i+1, fact{"answer", html.T("ui.compare.answer"), after})
}

var sideNames = [2]string{i18n.Key("ui.compare.first"), i18n.Key("ui.compare.second")}

// sign says with a character and with words whether a row differs.
func sign(s calldiff.State) html.Node {
	mark, text := html.Data("="), html.T("ui.compare.equal")
	switch s {
	case calldiff.Different:
		mark, text = html.Data("≠"), html.T("ui.compare.different")
	case calldiff.OnlyFirst:
		mark, text = html.Data("−"), html.T("ui.compare.only_first")
	case calldiff.OnlySecond:
		mark, text = html.Data("+"), html.T("ui.compare.only_second")
	}
	return html.Span(html.Class("sign"), html.Title(text), html.Span(html.Aria("hidden", "true"), mark), html.Span(html.Class("unseen"), text))
}

func (q *request) summaryTable(calls [2]*api.Opened, d *calldiff.Comparison) html.Node {
	head := func(i int) html.Node {
		c := &calls[i].Call
		return html.Th(html.Scope("col"), html.T(sideNames[i]), html.Data(" "),
			html.A(html.Href(q.to("/calls/{uuid}", c.CallUUID)), or(c.Caller), html.Data(" → "), or(c.Callee)))
	}
	terms := map[string]html.Text{}
	for _, f := range q.compared(calls[0]) {
		terms[f.name] = f.term
	}
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.AriaLabel(html.T("ui.compare.calls")), html.Table(
		html.Class("compare"), html.ID("summary"), html.AriaLabel(html.T("ui.compare.calls")),
		html.THead(html.Tr(html.Th(html.Scope("col"), html.T("ui.compare.sign")), html.Th(html.Scope("col"), html.T("ui.compare.value")), head(0), head(1))),
		html.TBody(html.Each(d.Summary, func(f calldiff.Fact) html.Node {
			state := calldiff.Equal
			if f.Different {
				state = calldiff.Different
			}
			cell := func(v, other *string) html.Node {
				code := html.If(f.Name == "outcome" || f.Name == "release_status", errorCode(deref(v)))
				if v == nil {
					return html.Td(absent())
				}
				if other != nil && *other != *v {
					return html.Td(code, html.B(html.Class("differs"), html.Data(*v)))
				}
				return html.Td(code, html.Data(*v))
			}
			return html.Tr(html.DataAttr("state", string(state)), html.DataAttr("fact", f.Name), html.Td(sign(state)), html.Th(html.Scope("row"), terms[f.Name]), cell(f.First, f.Second), cell(f.Second, f.First))
		})),
	))
}

func (q *request) comparedMessages(calls [2]*api.Opened, d *calldiff.Comparison, raw bool) html.Node {
	head := html.Header(html.H2(html.ID("messages"), html.T("ui.detail.messages")))
	if len(d.Rows) == 0 {
		return html.Div(html.Class("card"), head, html.Div(html.Class("empty"), html.P(html.T("ui.detail.messages.none"))))
	}
	message := func(i int, m *calldiff.Message) html.Node {
		if m == nil {
			return html.Td()
		}
		o := &m.Observations[0]
		return html.Td(
			html.Span(html.Class("time"), html.Data("+"+q.format.Millis(m.After))), html.Data(" "),
			html.A(html.Href(q.to("/calls/{uuid}", calls[i].Call.CallUUID).With("m", strconv.Itoa(m.Seq))), html.If(m.Status != nil, errorCode(strconv.Itoa(orZero(m.Status)))), html.Data(what(&m.Message))),
			html.If(m.Retransmission, html.Group(html.Data(" "), html.Span(html.Class("badge"), html.T("ui.detail.retransmission")))),
			html.Span(html.Class("caption"), html.Data(" "), way(o)),
		)
	}
	value := func(v, other *string) html.Node {
		if v == nil {
			return html.Td(html.Span(html.Class("caption"), html.T("ui.compare.absent")))
		}
		return html.Td(html.Code(marking(*v, other)))
	}
	rows := html.Each(d.Rows, func(r calldiff.Row) html.Node {
		return html.Group(
			html.Tr(html.Class("message"), html.DataAttr("state", string(r.State)), html.Td(sign(r.State)), html.Td(), message(0, r.First), message(1, r.Second)),
			html.Each(r.Differences, func(x calldiff.Difference) html.Node {
				name := html.Data(x.Name)
				switch x.Part {
				case calldiff.InLine:
					name = html.T("ui.compare.line")
				case calldiff.InSDP:
					name = html.T("ui.compare.sdp")
				case calldiff.InBody:
					name = html.T("ui.compare.body")
				}
				return html.Tr(html.Class("difference"), html.DataAttr("part", string(x.Part)), html.Td(sign(calldiff.Different)), html.Th(html.Scope("row"), name), value(x.First, x.Second), value(x.Second, x.First))
			}),
		)
	})
	return html.Div(
		html.Class("card"), head,
		html.P(html.Class("body secondary"), html.If(raw, html.T("ui.compare.messages")), html.If(!raw, html.T("ui.compare.messages.raw"))),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "messages"), html.Table(
			html.Class("compare"), html.ID("aligned"), html.Aria("labelledby", "messages"),
			html.THead(html.Tr(html.Th(html.Scope("col"), html.T("ui.compare.sign")), html.Th(html.Scope("col"), html.T("ui.compare.where")), html.Th(html.Scope("col"), html.T(sideNames[0])), html.Th(html.Scope("col"), html.T(sideNames[1])))),
			html.TBody(rows),
		)),
	)
}

func orZero(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

// marking underlines the part of a value that is not in the other one:
// what is left without their common start and end.
func marking(s string, other *string) html.Node {
	if other == nil || *other == s {
		return html.Data(s)
	}
	o := *other
	from := 0
	for from < len(s) && from < len(o) && s[from] == o[from] {
		from++
	}
	for from > 0 && from < len(s) && !utf8.RuneStart(s[from]) {
		from--
	}
	end, cut := len(s), len(o)
	for end > from && cut > from && s[end-1] == o[cut-1] {
		end, cut = end-1, cut-1
	}
	for end < len(s) && !utf8.RuneStart(s[end]) {
		end++
	}
	if from == end {
		return html.Data(s)
	}
	return html.Group(html.Data(s[:from]), html.B(html.Class("differs"), html.Data(s[from:end])), html.Data(s[end:]))
}
