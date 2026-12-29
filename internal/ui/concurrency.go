// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/ui/format"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

var concurrencyParams = []string{"by", quality.ByTrunk, quality.ByNode, quality.ByTenant, "last", "from", "to", "step", "compare", "cursor"}

// concurrencyAddress leads to the calls in progress in the time of a view:
// divided by something, or of one trunk or node.
func (q *request) concurrencyAddress(a *qualityAsked, by, of, name string) html.Address {
	to := q.to("/concurrency")
	if by != "" {
		to = to.With("by", by)
	}
	if of != "" {
		to = to.With(of, name)
	}
	in := *a
	in.weeks = strconv.Itoa(min(a.Weeks, quality.MaxHistoryWeeks))
	return in.with(to)
}

// concurrencyPage shows how many calls were in progress over time: all, one
// chart for each trunk or node, or those of one.
func concurrencyPage(q *request) error {
	a, err := q.qualityAsked(quality.MaxHistoryWeeks, quality.MaxHistoryWeeks)
	a.By = q.params.Get("by")
	of, name := "", ""
	for _, x := range concurrencyParams[1:4] {
		if !q.params.Has(x) {
			continue
		}
		if name = q.params.Get(x); err == nil && (of != "" || a.By != "" || name == "") {
			err = errcode.New(errcode.APIRequestInvalid, "it is divided by trunk, node or tenant, or it needs one of them, or none")
		}
		of = x
	}
	switch of {
	case quality.ByTrunk:
		a.Trunks = []string{name}
	case quality.ByNode:
		a.Nodes = []string{name}
	case quality.ByTenant:
		a.Tenants = []string{name}
	}
	if err == nil && q.params.Get("cursor") != "" {
		err = api.OpenGroups(q.params.Get("cursor"), &a.Request)
	}
	var h *quality.History
	if err == nil {
		a.Cells = mapCells
		h, err = q.Concurrency(a.Request)
	}
	body := []html.Part{q.qualityForm(a, q.to("/concurrency"), []int{0, quality.MaxHistoryWeeks}, q.kept(concurrencyParams[:4]...))}
	if err != nil {
		x := q.refusal(err)
		return q.show(x.Status, view{title: html.T("ui.concurrency.title"), body: append(body, html.Div(html.ID("why"), html.Role("alert"), q.why(&x)))})
	}
	c := &concurrent{q: q, a: a, h: h, of: of, name: name}
	body = append(body, q.partly(h.View)...)
	body = append(body, c.head())
	if len(h.Groups) > 0 {
		body = append(body, c.charts(), c.table())
	}
	return q.show(http.StatusOK, view{title: html.T("ui.concurrency.title"), body: body, script: "concurrency.js"})
}

type concurrent struct {
	q        *request
	a        *qualityAsked
	h        *quality.History
	of, name string // the one trunk or node
}

// groupName is what a chart is of.
func (c *concurrent) groupName(g int) html.Text {
	switch {
	case c.h.By != "":
		return groupName(c.h.By, c.h.Groups[g])
	case c.of == quality.ByTrunk:
		return groupName(c.of, quality.Group{Name: c.name, Label: c.q.trunkName(c.name)})
	case c.of == quality.ByTenant && c.q.SeesTenant(c.name):
		return groupName(c.of, quality.Group{Name: c.name, Label: c.q.tenantName(c.name)})
	case c.of != "":
		return groupName(c.of, quality.Group{Name: c.name})
	}
	return html.T("ui.quality.all")
}

func (c *concurrent) head() html.Node {
	q, h := c.q, c.h
	tabs := q.dividedBy([]division{{"", i18n.Key("ui.concurrency.by.all")}, {quality.ByTrunk, i18n.Key("ui.trunks.title")}, {quality.ByNode, i18n.Key("ui.nodes.title")}}...)
	title := html.T("ui.concurrency.title")
	if c.of != "" {
		title = c.groupName(0)
	}
	atMost := false
	for g := range h.Points {
		for i := range h.Points[g] {
			p := &h.Points[g][i]
			atMost = atMost || p.AtMost || p.Base != nil && p.Base.AtMost
		}
	}
	swatch := func(class string) html.Node { return html.Span(html.Class("swatch " + class)) }
	from, to := h.Range.From, h.Range.To
	if now := q.s.o.Clock.Now().UTC().Truncate(time.Second); to.After(now) {
		to = now
	}
	exceeds := html.T("ui.concurrency.exceeds")
	if h.By == quality.ByTenant {
		exceeds = html.T("ui.concurrency.exceeds.tenants")
	}
	about := []html.Part{
		html.Class("body form"),
		html.P(html.Class("secondary"), html.T("ui.concurrency.about", q.format.Time(from), q.format.Time(to), html.T(stepNames[quality.StepText(h.Step)]).In(q.loc))),
		html.If(h.Exceeds, html.P(html.Class("secondary"), exceeds)),
		countedTwice(h.View),
		html.If(atMost, html.P(html.Class("secondary"), html.ID("at-most"), html.T("ui.concurrency.at_most.about"))),
		html.If(len(h.Groups) == 0, html.P(html.T("ui.concurrency.none"))),
		html.Ul(html.Class("key"),
			html.Li(swatch("value"), html.T("ui.concurrency.key.max")),
			html.Li(swatch("mean"), html.T("ui.concurrency.key.mean")),
			html.Li(swatch("found"), html.T("ui.concurrency.found.about")),
			html.If(h.Weeks > 0, html.Li(swatch("week"), html.T("ui.concurrency.key.week"))),
			html.Li(swatch("unobserved"), html.T("ui.quality.no_data.about")),
		),
	}
	if h.Next != "" {
		about = append(about, html.P(html.A(html.Class("button"), html.ID("next"), html.Href(q.concurrencyAddress(c.a, h.By, "", "").With("cursor", api.NextGroups(h.View))), html.T("ui.quality.next"))))
	}
	return html.Div(html.Class("card"), html.Header(html.H2(html.ID("concurrency-title"), title),
		html.Div(html.Class("segmented"), html.Role("group"), html.AriaLabel(html.T("ui.quality.by")), html.Each(tabs, func(x division) html.Node {
			return html.A(html.Href(q.concurrencyAddress(c.a, x.by, "", "")), html.If(c.of == "" && x.by == h.By, html.Aria("current", "true")), html.T(x.key))
		})),
		html.A(html.Class("button"), html.ID("quality"), html.Href(q.trendAddress(c.a, c.of, c.name)), html.T("ui.quality.trend")),
	), html.Div(about...))
}

// most writes a maximum. That of several places can be over the real one.
func (c *concurrent) most(p *quality.Point) html.Text {
	n := c.q.format.Number(p.Max)
	if p.AtMost {
		return html.T("ui.concurrency.at_most", n)
	}
	return html.Data(n)
}

// when writes the minute of a maximum, or its quarter of an hour.
func (c *concurrent) when(times format.Column, p *quality.Point) html.Text {
	switch {
	case p.At.IsZero():
		return html.T("ui.concurrency.no_calls")
	case c.h.Step == time.Minute:
		return html.Data(times.Cell(p.At))
	}
	return html.T("ui.concurrency.at.quarter", times.Cell(p.At), times.Cell(p.At.Add(quality.Quarter)))
}

func (c *concurrent) charts() html.Node {
	list := make([]int, len(c.h.Groups))
	for g := range list {
		list[g] = g
	}
	alone := len(list) == 1
	return html.Div(html.If(!alone, html.Class("charts")), html.ID("charts"), html.Each(list, func(g int) html.Node { return c.chart(g, alone) }))
}

func (c *concurrent) chart(g int, alone bool) html.Node {
	q, points := c.q, c.h.Points[g]
	top := int64(1)
	for i := range points {
		p := &points[i]
		if top = max(top, p.Max); p.Base != nil {
			top = max(top, p.Base.Max)
		}
	}
	high := roundUp(float64(top))
	y := func(v float64) float64 {
		return math.Round((trendHeight-v/high*(trendHeight-4)-2)*100) / 100
	}
	parts := []html.Part{html.AriaLabel(html.T("ui.concurrency.chart", c.groupName(g).In(q.loc)))}
	parts = append(parts, unobserved(len(points), func(i int) bool { return points[i].Observed == 0 })...)
	line := func(class string, filled bool, get func(*quality.Point) float64) {
		for _, l := range stepped(len(points), func(i int) (float64, bool) {
			p := &points[i]
			if class == "week" {
				p = p.Base
			}
			if p == nil || p.Observed == 0 {
				return 0, false
			}
			return y(get(p)), true
		}) {
			if filled {
				l = append(append([][2]float64{{l[0][0], y(0)}}, l...), [2]float64{l[len(l)-1][0], y(0)})
			}
			parts = append(parts, html.Trace(l, html.Class(class)))
		}
	}
	line("mean", true, func(p *quality.Point) float64 { return p.Mean })
	line("week", false, func(p *quality.Point) float64 { return float64(p.Max) })
	line("found", false, func(p *quality.Point) float64 { return float64(p.FindingMax) })
	line("value", false, func(p *quality.Point) float64 { return float64(p.Max) })

	name := html.Node(c.groupName(g))
	if c.h.By != "" && c.h.Groups[g].Name != quality.Other {
		name = html.A(html.Href(q.concurrencyAddress(c.a, "", c.h.By, c.h.Groups[g].Name)), name)
	}
	class := "card chart"
	if alone {
		class += " single"
	}
	id := "chart-" + strconv.Itoa(g)
	return html.Section(html.Class(class), html.DataAttr("group", c.h.Groups[g].Name), html.Aria("labelledby", id), html.H3(html.ID(id), name), c.whole(g),
		html.Div(html.Class("plot trend"), html.P(html.Class("caption"), html.Data(q.format.Number(int64(high)))), html.Plot(float64(len(points)), trendHeight, parts...), html.P(html.Class("caption"), html.Data("0"))),
	)
}

// whole says the maximum of the whole period, when it was, and the mean.
func (c *concurrent) whole(g int) html.Node {
	most := c.h.Most(g)
	if most.Observed == 0 {
		return html.P(html.Class("whole"), html.B(html.T("ui.quality.no_data")))
	}
	var calls, observed float64
	before := quality.Point{}
	for i := range c.h.Points[g] {
		p := &c.h.Points[g][i]
		calls, observed = calls+p.Mean*p.Observed.Seconds(), observed+p.Observed.Seconds()
		if b := p.Base; b != nil && b.Observed > 0 && (before.Observed == 0 || b.Max > before.Max) {
			before = *b
		}
	}
	said := []html.Part{html.Class("caption"), c.when(c.q.format.Over(c.h.Range.From, c.h.Range.To), &most), html.Data(" · "), html.T("ui.concurrency.whole", c.q.format.Decimal(calls/observed, 1))}
	if before.Observed > 0 {
		said = append(said, html.Data(" · "), html.T("ui.concurrency.whole.week", c.most(&before).In(c.q.loc)))
	}
	return html.P(html.Class("whole"), html.DataAttr("max", strconv.FormatInt(most.Max, 10)), html.B(c.most(&most)), html.Data(" "), html.Span(said...))
}

// table has the values of the charts: everything of one, or the maximum of
// each.
func (c *concurrent) table() html.Node {
	f, h := c.q.format, c.h
	times := f.Over(h.Range.From, h.Range.To)
	head := []html.Part{html.Th(html.Scope("col"), html.Class("fixed"), html.T("ui.call.start", times.Heading()))}
	alone := len(h.Groups) == 1
	if alone {
		head = append(head, colNumber(html.T("ui.concurrency.max")), html.Th(html.Scope("col"), html.T("ui.concurrency.at")), colNumber(html.T("ui.concurrency.mean")), colNumber(html.T("ui.concurrency.found")))
		if h.Weeks > 0 {
			head = append(head, colNumber(html.T("ui.concurrency.week")))
		}
	} else {
		for g := range h.Groups {
			head = append(head, colNumber(c.groupName(g)))
		}
	}
	number := func(p ...html.Part) html.Part { return html.Td(append([]html.Part{html.Class("number")}, p...)...) }
	none := func() html.Part { return html.Span(html.Class("caption"), html.T("ui.quality.no_data")) }
	most := func(p *quality.Point) html.Part {
		if p.Observed == 0 {
			return none()
		}
		return c.most(p)
	}
	rows := make([]html.Part, len(h.Bounds)-1)
	for i := range rows {
		row := []html.Part{html.DataAttr("step", strconv.Itoa(i)), html.Th(html.Scope("row"), html.Class("fixed time"), html.Data(times.Cell(h.Bounds[i])))}
		if !alone {
			for g := range h.Groups {
				row = append(row, number(most(&h.Points[g][i])))
			}
			rows[i] = html.Tr(row...)
			continue
		}
		p := &h.Points[0][i]
		if p.Observed == 0 {
			row = append(row, number(none()), html.Td(), html.Td(), html.Td())
		} else {
			end := h.Bounds[i+1]
			if now := c.q.s.o.Clock.Now(); end.After(now) {
				end = now
			}
			part := p.Observed < end.Sub(h.Bounds[i])-time.Second
			row = append(row, number(c.most(p), html.If(part, html.Span(html.Class("caption"), html.Data(" "), html.T("ui.quality.part")))),
				html.Td(html.Class("time"), c.when(times, p)), number(html.Data(f.Decimal(p.Mean, 1))), number(html.Data(f.Number(p.FindingMax))))
		}
		if p.Base != nil {
			row = append(row, number(most(p.Base)))
		}
		rows[i] = html.Tr(row...)
	}
	return html.Div(html.Class("card"), html.Details(html.ID("steps"), html.Class("body"), html.Summary(html.T("ui.quality.table")),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.AriaLabel(html.T("ui.quality.table")), html.Table(html.ID("concurrent"), html.THead(html.Tr(head...)), html.TBody(rows...)))))
}
