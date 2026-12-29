// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/live"
	"github.com/peker-cloud/aztarn/internal/collector/nodes"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/ui/assets"
	"github.com/peker-cloud/aztarn/internal/ui/html"
	"github.com/peker-cloud/aztarn/internal/ui/panel"
)

// The live panel (R-07, R-08). The page has the state of its moment, which is
// all that there is without the script or without room for one more stream.

// countsWithin is how long the page waits for the counts of the storage. The
// stream brings them later.
const countsWithin = 2 * time.Second

func livePage(q *request) error {
	text := query.Plain(q.params.Get("q"))
	var shot panel.Shot
	err := q.LookLive(text, func(p *query.Query, s access.Scope) int {
		ctx, cancel := context.WithTimeout(q.r.Context(), countsWithin)
		defer cancel()
		shot = q.s.o.Panels.Look(ctx, p, s, q.choice.PageSize, q.location())
		return len(shot.Rows)
	})
	v := view{title: html.T("ui.live.title")}
	if err != nil {
		x := q.refusal(err)
		v.body = append([]html.Part{q.liveFilter(text, &x)}, q.notFiltered(text, &x)...)
		return q.show(x.Status, v)
	}
	list := q.to("/live/panel").With("size", strconv.Itoa(q.choice.PageSize))
	if text != "" {
		list = list.With("q", text)
	}
	v.script = "live.js"
	v.side = q.nodeList(shot.Nodes)
	v.body = []html.Part{
		html.Div(
			html.ID("live"), html.DataAttr("panel", list.String()), html.DataAttr("zone", cmp.Or(q.zone(), "UTC")), html.DataAttr("version", assets.Hash()),
			html.DataAttr("trend", q.to("/quality/trend").String()), html.DataAttr("call", q.to("/calls/{uuid}", "-").String()), html.DataAttr("search", q.to("/search").String()),
			html.If(q.shows(definitions.LevelFindings), html.DataAttr("findings", "yes")),
			html.If(q.showsTrunks(), html.DataAttr("trunks", q.trunkNames())),
			html.Class("form"),
			html.Div(html.ID("current"), html.Hidden, html.Class("notice"), html.Icon("clock"), html.P()),
			html.Div(html.ID("slow"), html.If(!shot.Slow, html.Hidden), html.Class("notice"), html.Icon("clock"), html.P(html.T("ui.live.slow"))),
			html.NoScript(notice("", "about", html.P(html.T("ui.live.noscript")))),
			q.liveNumbers(&shot),
			q.liveQuality(&shot),
			q.liveChart(shot.Counts),
			q.liveFilter(text, nil),
			q.liveCalls(&shot),
		),
	}
	return q.show(http.StatusOK, v)
}

// livePanel sends the changes of the page. The first event says of which
// version its rows are: another one loads the page again.
func livePanel(q *request) error {
	size, err := q.positive("size", q.choice.PageSize)
	if err != nil {
		return err
	}
	if !slices.Contains(panel.Sizes, size) {
		return invalid("size is not 25, 50, 100 or 200")
	}
	return q.Follow(q.Caller, q.params.Get("q"), func(p *query.Query, s access.Scope) (api.Feed, error) {
		joined, err := q.s.o.Panels.Join(p, s, size, q.location())
		if err != nil {
			return nil, err
		}
		hello, err := json.Marshal(map[string]any{"version": assets.Hash(), "now": q.s.o.Clock.Now().UTC()})
		if err != nil {
			joined.Close()
			return nil, err
		}
		return &greeting{Panel: joined, hello: hello}, nil
	})
}

// greeting is a panel whose first event is hello.
type greeting struct {
	*panel.Panel
	hello []byte
}

func (g *greeting) Next() []byte {
	b := g.Panel.Next()
	if g.hello != nil {
		b = slices.Concat([]byte("event: hello\ndata: "), g.hello, []byte("\n\n"), b)
		g.hello = nil
	}
	return b
}

func (q *request) liveFilter(text string, x *api.Refusal) html.Node {
	field := []html.Part{
		html.ID("q"), html.Name("q"), html.Type("text"), html.Value(text), html.AutoComplete("off"), html.DataAttr("key", "/"), html.Placeholder(html.T("ui.live.filter.placeholder")),
	}
	if x != nil {
		field = append(field, html.Aria("invalid", "true"), html.Aria("describedby", "why"), html.AutoFocus)
	}
	return html.Form(
		html.Class("card query"), html.Role("search"), html.Method("get"), html.Action(q.to("/live")),
		html.Div(
			html.Class("line"),
			html.Div(html.Class("search grow"), html.Label(html.For("q"), html.Icon("search"), html.Span(html.Class("unseen"), html.T("ui.live.filter"))), html.Input(field...)),
			html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.live.filter.apply")),
			html.If(text != "", html.A(html.Class("button"), html.ID("all"), html.Href(q.to("/live")), html.T("ui.live.filter.none"))),
		),
	)
}

// notFiltered says what is wrong with a filter.
func (q *request) notFiltered(text string, x *api.Refusal) []html.Part {
	out := []html.Part{html.Div(html.ID("why"), html.Role("alert"), q.why(x))}
	if x.Details != nil {
		out = append(out, html.Div(html.Class("card body"), q.mistake(text, x, query.Live, func(s string) html.Address { return q.to("/live").With("q", s) })))
	}
	return out
}

func (q *request) liveNumbers(s *panel.Shot) html.Node {
	today, from := html.Node(absent()), html.Node(html.Span(html.ID("today-from")))
	if c := s.Counts; c != nil {
		from = html.Span(html.ID("today-from"), html.T("ui.live.today.from", q.format.Time(c.TodayFrom)))
		if c.Today != nil {
			today = html.Data(q.format.Number(int64(*c.Today)))
		}
	}
	return html.Div(
		html.Class("kpis"),
		html.Div(
			html.Class("card body"), html.P(html.Class("secondary"), html.Span(html.Class("dot"), html.ID("moving")), html.Data(" "), html.T("ui.live.active")),
			html.P(html.Class("kpi"), html.ID("active"), html.Data(q.format.Number(int64(s.Active)))),
			html.P(html.Class("caption"), html.T("ui.live.active.what")),
		),
		html.Div(
			html.Class("card body"), html.P(html.Class("secondary"), html.T("ui.live.today")),
			html.P(html.Class("kpi"), html.ID("today"), today),
			html.P(html.Class("caption"), from),
			html.P(html.ID("incomplete"), html.Class("caption"), html.If(s.Counts == nil || !s.Counts.Incomplete, html.Hidden), html.T("ui.live.incomplete")),
		),
		q.liveFigures(s.Strip),
	)
}

var figureTitles = [len(panel.FigureNames)]string{i18n.Key("ui.live.ner"), i18n.Key("ui.live.asr"), i18n.Key("ui.live.one_way")}

// liveFigures are those of every call of the last hour.
func (q *request) liveFigures(s *panel.Strip) html.Node {
	cards := make([]html.Node, len(figureTitles))
	for i, title := range figureTitles {
		value, of := html.Node(absent()), html.Node(html.Group())
		if s != nil && s.All != nil {
			value, of = q.figure(&s.All[i]), q.figureOf(&s.All[i])
		}
		cards[i] = html.Div(
			html.Class("card body"), html.P(html.Class("secondary"), html.T(title)),
			html.P(html.Class("kpi"), html.ID("hour-"+panel.FigureNames[i]), value),
			html.P(html.Class("caption"), html.ID("hour-"+panel.FigureNames[i]+"-of"), of),
		)
	}
	return html.Group(cards...)
}

func (q *request) figure(x *panel.Figure) html.Node {
	if x.Of == 0 {
		return absent()
	}
	text := html.Data(q.format.Percent(x.Value))
	if x.Crossed == "" {
		return text
	}
	return crossed(x.Crossed, text)
}

func (q *request) figureOf(x *panel.Figure) html.Node {
	if x.Few {
		return html.T("ui.live.of.few", q.format.Number(x.Of))
	}
	return html.T("ui.live.of", q.format.Number(x.Of))
}

// liveQuality is the strip: a row for each trunk with its calls in progress,
// its last hour and the NER of the last hours. Without trunks it is by node.
func (q *request) liveQuality(shot *panel.Shot) html.Node {
	s := shot.Strip
	if s == nil {
		s = &panel.Strip{By: q.usualGroups()}
	}
	title, first := html.T("ui.live.quality.trunks"), html.T("ui.trunks.trunk")
	if s.By == quality.ByNode {
		title, first = html.T("ui.live.quality.nodes"), html.T("ui.live.node")
	}
	active := shot.Along
	if s.By == quality.ByNode {
		active = map[string]int{}
		for _, n := range shot.Nodes {
			active[n.ID] = n.Active
		}
	}
	head := []html.Part{html.Th(html.Scope("col"), html.Class("fixed"), first)}
	for _, title := range []string{i18n.Key("ui.live.ner.short"), i18n.Key("ui.live.asr.short"), i18n.Key("ui.live.one_way.short")} {
		head = append(head, colNumber(html.T(title)))
	}
	for i := range max(len(s.Bounds)-1, 0) {
		head = append(head, html.Th(html.Scope("col"), html.Class("number"), html.Title(html.Data(q.format.Time(s.Bounds[i]))), html.Data(q.format.Clock(s.Bounds[i]))))
	}
	rows := html.Each(s.Rows, func(r panel.StripRow) html.Node {
		row := []html.Part{
			html.DataAttr("strip", r.Name),
			html.Th(html.Scope("row"), html.Class("fixed"), html.A(html.Href(q.to("/quality/trend").With(s.By, r.Name)), groupName(s.By, quality.Group{Name: r.Name, Label: r.Label})),
				html.Span(html.Class("caption"), html.T("ui.live.now"), html.Data(" "), html.Span(html.DataAttr("active", r.Name), html.Data(q.format.Number(int64(active[r.Name])))))),
		}
		for i := range r.Hour {
			row = append(row, html.Td(html.Class("number"), q.figure(&r.Hour[i]), html.Span(html.Class("caption"), html.Data(q.format.Number(r.Hour[i].Of)))))
		}
		for i := range r.Cells {
			row = append(row, q.stripCell(s, &r, i))
		}
		return html.Tr(row...)
	})
	return html.Div(
		html.Class("card"), html.ID("quality"), html.DataAttr("by", s.By),
		html.Header(html.H2(html.ID("quality-title"), title), html.A(html.Class("button"), html.Href(q.to("/quality").With("by", s.By).With("last", "12h")), html.T("ui.quality.map"))),
		html.P(html.Class("body secondary"), html.T("ui.live.quality.about")),
		html.P(html.ID("twice"), html.Class("body secondary"), html.If(!s.Twice, html.Hidden), html.T("ui.quality.twice")),
		html.Div(html.ID("no-quality"), html.Class("body"), html.If(s.Reason == nil, html.Hidden), html.P(html.Class("secondary"), html.T("ui.live.quality.reason"), html.Data(" "), html.Code(html.ID("quality-reason"), html.Data(deref(s.Reason))))),
		html.P(html.ID("no-strip"), html.Class("body"), html.If(len(s.Rows) > 0 || s.Reason != nil, html.Hidden), html.T("ui.live.quality.none")),
		html.Div(html.Class("scroll map strip"), html.If(len(s.Rows) == 0, html.Hidden), html.Role("region"), html.Reached(), html.Aria("labelledby", "quality-title"), html.Table(
			html.Aria("labelledby", "quality-title"), html.THead(html.Tr(append(head, html.ID("strip-head"))...)), html.TBody(html.ID("strip"), rows),
		)),
	)
}

func (q *request) stripCell(s *panel.Strip, r *panel.StripRow, i int) html.Node {
	c := &r.Cells[i]
	switch {
	case c.Observed == quality.ObservedNone:
		return html.Td(html.Class("number"), html.Span(html.Class("caption"), html.T("ui.quality.no_data")))
	case c.Calls == 0:
		return html.Td(html.Class("number"), html.Span(html.Class("caption"), html.T("ui.quality.no_calls")))
	}
	value := q.figure(&c.Figure)
	if r.Calls != nil && !c.Expired {
		value = html.A(html.Href(q.searched(*r.Calls, s.Bounds[i], s.Bounds[i+1])), value)
	}
	of := q.format.Number(c.Of)
	if c.Few {
		return html.Td(html.Class("number"), value, html.Span(html.Class("caption"), html.Data(of+" · "), html.T("ui.quality.few")))
	}
	return html.Td(html.Class("number"), value, html.Span(html.Class("caption"), html.Data(of)))
}

// series are those of the chart, from the bottom up. An outcome is searched
// with a query that finds its calls.
type series struct {
	class  string
	title  html.Text
	query  string
	values func(*panel.ByMinute) []uint64
}

func liveSeries() []series {
	return []series{
		{"answered", html.T("ui.live.answered"), "code:200", func(m *panel.ByMinute) []uint64 { return m.Answered }},
		{"failed", html.T("ui.live.failed"), "code:>=300 -code:487", func(m *panel.ByMinute) []uint64 { return m.Failed }},
		{"cancelled", html.T("ui.live.cancelled"), "code:487", func(m *panel.ByMinute) []uint64 { return m.Cancelled }},
		{"other", html.T("ui.live.other"), "", func(m *panel.ByMinute) []uint64 { return m.Other }},
		{"going", html.T("ui.live.going"), "", func(m *panel.ByMinute) []uint64 { return m.InProgress }},
	}
}

// Units of the chart. The script draws it with the same ones.
const (
	chartHeight = 100
	chartStep   = 10
	chartBar    = 8
)

func (q *request) liveChart(c *panel.Counts) html.Node {
	list := liveSeries()
	m := &panel.ByMinute{}
	var week []uint64
	if c != nil {
		m, week = &c.Minutes, c.LastWeek
	}
	most := uint64(0)
	total := make([]uint64, panel.Minutes)
	for i := range total {
		for _, s := range list {
			if v := s.values(m); v != nil {
				total[i] += v[i]
			}
		}
		most = max(most, total[i])
		if week != nil {
			most = max(most, week[i])
		}
	}
	at := func(i int) time.Time { return m.From.Add(time.Duration(i) * time.Minute) }
	height := func(n uint64) float64 { return chartHeight * float64(n) / float64(max(most, 1)) }
	drawing := []html.Part{html.ID("chart"), html.AriaLabel(html.T("ui.live.chart.label"))}
	rows := []html.Part{html.ID("minutes")}
	if c != nil {
		column := q.format.Over(m.From, at(panel.Minutes-1))
		for i := range total {
			top := float64(chartHeight)
			for _, s := range list {
				if v := s.values(m); v != nil && v[i] > 0 {
					h := height(v[i])
					top -= h
					drawing = append(drawing, html.Rect(float64(i*chartStep+1), top, chartBar, h, html.Class(s.class),
						html.Tip(html.T("ui.live.chart.tip", column.Cell(at(i)), s.title, q.format.Number(int64(v[i]))))))
				}
			}
			rows = append(rows, q.minuteRow(column.Cell(at(i)), at(i), list, m, week, i))
		}
	}
	if week != nil {
		points := make([][2]float64, 0, 2*len(week))
		for i, n := range week {
			y := chartHeight - height(n)
			points = append(points, [2]float64{float64(i * chartStep), y}, [2]float64{float64((i + 1) * chartStep), y})
		}
		drawing = append(drawing, html.Trace(points, html.Class("week")))
	}
	when := func(id string, i int) html.Node {
		if c == nil {
			return html.Span(html.ID(id))
		}
		return html.Span(html.ID(id), html.Data(q.format.Time(at(i))))
	}
	// What is not there says why.
	var why, noWeek html.Part = html.Hidden, html.Hidden
	reason := ""
	if c != nil && c.Reason != nil {
		why, reason = nil, *c.Reason
	} else if c != nil && week == nil {
		noWeek = nil
	}
	head := []html.Part{html.Th(html.Scope("col"), html.T("ui.live.minute"))}
	for _, s := range list {
		head = append(head, html.Th(html.Scope("col"), html.Class("number"), s.title))
	}
	head = append(head, html.Th(html.Scope("col"), html.Class("number"), html.T("ui.live.week")))
	return html.Div(
		html.Class("card"),
		html.Header(
			html.H2(html.T("ui.live.chart")),
			html.Ul(html.Class("key"), html.Each(list, func(s series) html.Node { return html.Li(html.Span(html.Class("swatch "+s.class)), s.title) }),
				html.Li(html.Span(html.Class("swatch week")), html.T("ui.live.week"))),
		),
		html.Div(
			html.Class("body form"),
			html.P(html.Class("secondary"), html.T("ui.live.chart.what")),
			html.P(html.ID("no-counts"), why, html.T("ui.live.no_counts"), html.Data(" "), html.Code(html.ID("reason"), html.Data(reason))),
			html.P(html.ID("no-week"), html.Class("secondary"), noWeek, html.T("ui.live.no_week")),
			html.Div(
				html.Class("plot stacked"),
				html.P(html.Class("caption"), html.T("ui.live.chart.most"), html.Data(" "), html.Span(html.ID("most"), html.Data(q.format.Number(int64(most))))),
				html.Plot(panel.Minutes*chartStep, chartHeight, drawing...),
				html.P(html.Class("caption ends"), when("first", 0), when("last", panel.Minutes-1)),
			),
			html.Details(html.Summary(html.T("ui.live.chart.table")), html.Div(html.Class("scroll"), html.Table(html.THead(html.Tr(head...)), html.TBody(rows...)))),
		),
	)
}

// minuteRow has a link for each outcome, which is how the keyboard opens a
// step of the chart.
func (q *request) minuteRow(when string, at time.Time, list []series, m *panel.ByMinute, week []uint64, i int) html.Node {
	to := at.Add(time.Minute)
	cells := []html.Part{html.Td(html.Class("time"), html.A(html.Href(q.searched("", at, to)), html.Data(when)))}
	number := func(v []uint64, text string) html.Node {
		if v == nil {
			return html.Td(html.Class("number"), absent())
		}
		n := html.Data(q.format.Number(int64(v[i])))
		if text == "" || v[i] == 0 {
			return html.Td(html.Class("number"), n)
		}
		return html.Td(html.Class("number"), html.A(html.Href(q.searched(text, at, to)), n))
	}
	for _, s := range list {
		cells = append(cells, number(s.values(m), s.query))
	}
	return html.Tr(append(cells, number(week, ""))...)
}

func liveState(s live.State) html.Text {
	switch s {
	case live.Trying:
		return html.T("ui.state.trying")
	case live.Early:
		return html.T("ui.state.early")
	case live.Confirmed:
		return html.T("ui.state.confirmed")
	case live.Terminating:
		return html.T("ui.state.terminating")
	case live.Failed:
		return html.T("ui.state.failed")
	}
	return html.T("ui.state.closed")
}

func (q *request) liveCalls(s *panel.Shot) html.Node {
	f, now := q.format, q.s.o.Clock.Now()
	heading := func(t html.Text, class string) html.Node {
		return html.Th(html.Scope("col"), html.If(class != "", html.Class(class)), t)
	}
	column := f.Over(now, now)
	if n := len(s.Rows); n > 0 {
		column = f.Over(s.Rows[n-1].FirstAt, now)
	}
	return html.Div(
		html.Class("card"),
		html.Header(
			html.H2(html.ID("list-title"), html.T("ui.live.calls")),
			html.Button(html.Type("button"), html.ID("show"), html.Hidden),
			html.Span(html.Class("caption"), html.ID("shown"), html.T("ui.live.shown", f.Number(int64(len(s.Rows))), f.Number(int64(s.Total)))),
		),
		html.Div(html.Class("empty"), html.ID("none"), html.If(len(s.Rows) > 0, html.Hidden), html.P(html.T("ui.live.none"))),
		html.Div(html.Class("scroll"), html.ID("calls"), html.If(len(s.Rows) == 0, html.Hidden), html.Table(
			html.Aria("labelledby", "list-title"),
			html.THead(html.Tr(
				html.Th(html.Scope("col"), html.ID("start"), html.T("ui.call.start", column.Heading())), heading(html.T("ui.call.caller"), ""), heading(html.T("ui.call.callee"), ""),
				heading(html.T("ui.detail.state"), ""), heading(html.T("ui.live.elapsed"), "number"), heading(html.T("ui.live.media.caller"), ""), heading(html.T("ui.live.media.callee"), ""),
				heading(html.T("ui.live.messages"), "number"), heading(html.T("ui.call.nodes"), ""), html.If(q.showsTrunks(), heading(html.T("ui.call.trunks"), "")),
				html.If(q.shows(definitions.LevelFindings), heading(html.T("ui.live.findings"), "")),
			)),
			html.TBody(html.ID("rows"), html.Each(s.Rows, func(r *live.IndexRow) html.Node {
				most := uint64(1)
				for _, t := range []*live.Totals{r.Media.FromCaller, r.Media.FromCallee} {
					if t != nil {
						most = max(most, t.Packets)
					}
				}
				return html.Tr(
					html.DataAttr("row", r.CallUUID),
					html.Td(html.A(html.Href(q.to("/calls/{uuid}", r.CallUUID)), html.Time(html.Class("time"), html.DateTime(r.FirstAt.UTC().Format(time.RFC3339Nano)), html.Data(column.Cell(r.FirstAt))))),
					html.Td(or(&r.Caller)), html.Td(or(&r.Callee)),
					html.Td(
						liveState(r.State), html.If(r.Partial, html.Group(html.Data(" "), html.Span(html.Class("badge"), html.T("ui.call.partial")))),
						html.If(s.Sizes[r.CallUUID].Legs > 0, html.Group(html.Data(" "), q.legsMark(r.CallUUID, s.Sizes[r.CallUUID].Legs, s.Sizes[r.CallUUID].More))),
					),
					html.Td(html.Class("number"), html.Data(f.Duration(now.Sub(r.FirstAt)))),
					html.Td(q.packets(r.Media.FromCaller, most)), html.Td(q.packets(r.Media.FromCallee, most)),
					html.Td(html.Class("number"), html.Data(f.Number(int64(r.Hops)))), html.Td(html.Data(strings.Join(r.NodeIDs, ", "))), html.If(q.showsTrunks(), html.Td(or(new(q.trunksOf(new(q.Whose(r.Places()))))))),
					html.If(q.shows(definitions.LevelFindings), q.liveFinding(r, now)),
				)
			})),
		)),
	)
}

// liveFinding is the highest severity of the findings so far of a call.
func (q *request) liveFinding(r *live.IndexRow, now time.Time) html.Node {
	short := func(t time.Time) string { return q.format.Over(t, now).Cell(t) }
	p := r.Highest()
	if p == nil {
		return html.Td()
	}
	color := "default"
	if p.Threshold.Set {
		color = p.Severity
	}
	when := html.T("ui.live.finding.since", short(p.Since))
	if p.Until != nil {
		when = html.T("ui.live.finding.until", short(*p.Until))
	}
	return html.Td(html.Span(html.Class("crossed "+color), html.Data("▲ "), severityName(p.Severity)), html.Data(" "), ruleName(p.Rule), html.Data(" "), html.Span(html.Class("caption"), when))
}

// packets are those of a direction, with a bar against the larger one of the
// call: an almost empty one beside a full one is media in one direction.
func (q *request) packets(t *live.Totals, most uint64) html.Node {
	const w, h = 120, 6
	bar := []html.Part{html.Aria("hidden", "true"), html.Rect(0, 0, w, h)}
	if t == nil {
		return html.Div(html.Class("bars"), html.Plot(w, h, bar...), html.Span(absent()))
	}
	return html.Div(
		html.Class("bars"), html.Plot(w, h, append(bar, html.Rect(0, 0, w*float64(t.Packets)/float64(most), h))...),
		html.Span(html.T("ui.live.packets", q.format.Number(int64(t.Packets)), q.format.Number(int64(t.Lost)))),
	)
}

// connection is the state of a node.
func connection(c nodes.Connection) html.Text {
	switch c {
	case nodes.Connected:
		return html.T("ui.node.connected")
	case nodes.Receiving:
		return html.T("ui.node.receiving")
	case nodes.Idle:
		return html.T("ui.node.idle")
	case nodes.Revoked:
		return html.T("ui.node.revoked")
	}
	return html.T("ui.node.disconnected")
}

// here tells whether a node sends data now.
func here(c nodes.Connection) bool { return c == nodes.Connected || c == nodes.Receiving }

func (q *request) nodeList(list []panel.Node) html.Part {
	return html.Div(
		html.Class("lists"), html.H2(html.ID("nodes-title"), html.T("ui.live.nodes")),
		html.P(html.ID("no-nodes"), html.Class("caption"), html.If(len(list) > 0, html.Hidden), html.T("ui.live.nodes.none")),
		html.Ul(html.ID("nodes"), html.Aria("labelledby", "nodes-title"), html.Each(list, func(n panel.Node) html.Node {
			offset := html.Node(html.T("ui.node.no_offset"))
			if n.OffsetNS != nil {
				offset = html.T("ui.node.offset", cmp.Or(q.shift(time.Duration(*n.OffsetNS)), "0 ms"))
			}
			dot := "dot"
			if !here(n.Connection) {
				dot = "dot off"
			}
			return html.Li(
				html.Span(html.Class(dot)), html.B(html.Data(n.ID)), html.Span(html.Class("caption"), connection(n.Connection)),
				html.Span(html.Class("caption"), html.T("ui.node.calls", q.format.Number(int64(n.Active)))), html.Span(html.Class("caption"), offset),
			)
		})),
	)
}
