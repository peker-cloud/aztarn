// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The streams of a call over time (006 FR-024). The script draws them; the
// table has the same values, and each of its moments leads to the message
// nearest to it.

type spoken struct {
	at  time.Time
	seq int
}

// nearest is the message next to a moment, or 0 without messages. list is in
// the order of time.
func nearest(list []spoken, at time.Time) int {
	i, _ := slices.BinarySearchFunc(list, at, func(s spoken, t time.Time) int { return s.at.Compare(t) })
	switch {
	case len(list) == 0:
		return 0
	case i == len(list) || i > 0 && at.Sub(list[i-1].at) <= list[i].at.Sub(at):
		return list[i-1].seq
	}
	return list[i].seq
}

func (q *request) seriesCard(c *api.Opened, a *api.Analysis) html.Node {
	if len(c.Flows) == 0 && c.State != search.CallLive {
		return html.Group()
	}
	var list []spoken
	for m := range c.Messages {
		if len(m.Observations) > 0 {
			list = append(list, spoken{m.Observations[0].CorrectedAt, m.Seq})
		}
	}
	slices.SortStableFunc(list, func(a, b spoken) int { return a.at.Compare(b.at) })
	streams := map[int]*api.MeasuredStream{}
	for i := range a.Streams {
		streams[a.Streams[i].Flow] = &a.Streams[i]
	}
	return html.Div(
		html.Class("card"), html.Header(html.H2(html.ID("over-time"), html.T("ui.series"))),
		html.If(len(a.Series) == 0, html.P(html.ID("no-series"), html.Class("body secondary"), html.T("ui.series.none"))),
		html.Div(html.ID("series"), html.Class("body series"), html.Hidden, html.If(q.shows(definitions.LevelMetrics), html.DataAttr("thresholds", "shown"))),
		html.If(len(a.Series) > 0, html.Details(
			html.Class("body"), html.ID("series-table"), html.Summary(html.Class("button"), html.T("ui.series.table")),
			html.If(c.State == search.CallLive, html.P(html.Class("caption"), html.T("ui.series.until", q.format.Time(q.s.o.Clock.Now())))),
			html.Each(a.Series, func(s api.Series) html.Node { return q.seriesTable(c, &s, streams[s.Flow], list) }),
		)),
	)
}

func (q *request) seriesTable(c *api.Opened, s *api.Series, m *api.MeasuredStream, list []spoken) html.Node {
	if m == nil {
		return html.Group()
	}
	id := "series-" + strconv.Itoa(s.Flow)
	step := time.Duration(s.StepMS) * time.Millisecond
	number := func(p ...html.Part) html.Node { return html.Td(append([]html.Part{html.Class("number")}, p...)...) }
	head := func(t html.Text) html.Node { return html.Th(html.Scope("col"), html.Class("number"), t) }
	rows := make([]html.Part, len(s.Packets))
	for i := range s.Packets {
		at := s.StartAt.Add(time.Duration(i) * step)
		var when html.Node = html.Time(html.DateTime(at.Format(time.RFC3339Nano)), html.Data(q.format.Exact(at)))
		if seq := nearest(list, at.Add(step/2)); seq > 0 {
			when = html.A(html.Href(q.to("/calls/{uuid}", c.Call.CallUUID).With("m", strconv.Itoa(seq))), html.DataAttr("message", strconv.Itoa(seq)), when)
		}
		lost, jitter := absent(), absent()
		if all := float64(s.Packets[i]) + float64(max(s.Lost[i], 0)); all > 0 {
			lost = html.Data(q.format.Percent(100 * float64(max(s.Lost[i], 0)) / all))
		}
		if v := s.JitterMS[i]; v != nil {
			jitter = html.Data(q.quantity(*v, definitions.UnitMilliseconds))
		}
		jump := slices.Contains(s.Gaps, uint32(i))
		rows[i] = html.Tr(
			html.Td(html.Class("time"), when), number(html.Data(q.format.Decimal(float64(s.Packets[i])/step.Seconds(), 1))),
			number(lost), number(html.Data(q.format.Number(int64(s.Lost[i])))), number(jitter),
			html.Td(html.If(jump, html.Span(html.Class("caption"), html.T("ui.series.jump")))),
		)
	}
	name := q.sideOf(deref(m.Direction))
	if name == "" {
		name = "–"
	}
	return html.Group(
		html.H3(html.ID(id), html.T("ui.series.of", name, m.Node, ssrc(m.SSRC))),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", id), html.Table(
			html.Aria("labelledby", id),
			html.THead(html.Tr(
				html.Th(html.Scope("col"), html.T("ui.series.from", q.format.Number(int64(step.Seconds())))), head(html.T("ui.series.packets")), head(html.T("ui.media.loss")),
				head(html.T("ui.series.lost")), head(html.T("ui.series.jitter")), html.Th(html.Scope("col"), html.T("ui.call.marks")),
			)),
			html.TBody(rows...),
		)),
	)
}
