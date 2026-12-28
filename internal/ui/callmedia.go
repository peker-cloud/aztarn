// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/peker-cloud/aztarn/internal/analysis/rules"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The media path of a call: what each node measured of a stream and, beside
// it, what the ends reported (006 FR-007).

// analyzed returns the analysis of a call. One that fails, which the log
// has, does not take the rest of the page with it.
func (q *request) analyzed(c *api.Opened) (*api.Analysis, error) {
	a, err := q.Analysis(c, "")
	if errcode.Is(err, errcode.APIInternal) {
		return &api.Analysis{State: c.State, DetailState: c.DetailState}, nil
	}
	return a, err
}

// shows tells whether this person reads the calls at a level, or at one over
// it.
func (q *request) shows(level string) bool {
	return slices.Index(definitions.Levels, q.assistance()) >= slices.Index(definitions.Levels, level)
}

// mediaColumns are the table of the media path. The first ones are what the
// nodes measured, the last ones what the ends reported.
func mediaColumns() []struct {
	title  html.Text
	number bool
} {
	return []struct {
		title  html.Text
		number bool
	}{
		{html.T("ui.media.direction"), false},
		{html.T("ui.media.node"), false},
		{html.T("ui.media.addresses"), false},
		{html.T("ui.media.packets"), true},
		{html.T("ui.media.loss"), true},
		{html.T("ui.media.jitter"), true},
		{html.T("ui.media.silence"), true},
		{html.T("ui.media.mos"), true},
		{html.T("ui.media.rtcp.lost"), true},
		{html.T("ui.media.rtcp.jitter"), true},
		{html.T("ui.media.rtcp.round_trip"), true},
		{html.T("ui.media.rtcp.mos"), true},
	}
}

// stream is a row of the table.
type stream struct {
	Flow  int    `json:"flow"` // position in the flows of the call; -1 when only its reports tell of it
	Cells []cell `json:"cells"`
}

// cell is a value, with what has to be known to read it.
type cell struct {
	Value *string  `json:"value"`
	Notes []string `json:"notes,omitempty"`
	// Crossed is set when the value crosses its threshold: the severity whose
	// color it has or, with a default threshold, "default".
	Crossed string `json:"crossed,omitempty"`
}

// draw writes the cell. The script writes the same for a call in progress.
func (c *cell) draw() html.Node {
	value := or(c.Value)
	if c.Crossed != "" && c.Value != nil {
		value = crossed(c.Crossed, html.Data(*c.Value))
	}
	return html.Group(value, html.Each(c.Notes, func(n string) html.Node { return html.Span(html.Class("note"), html.Data(n)) }))
}

// crossed marks a value beyond its threshold. Only one that an administrator
// set or confirmed gives color (006 FR-034).
func crossed(severity string, value html.Text) html.Node {
	return html.Span(html.Class("crossed "+severity), html.Title(html.T("ui.crossed")), html.Data("▲ "), value)
}

// severityOf is the color of what crossed a threshold.
func severityOf(origin, severity string) string {
	if origin == "set" {
		return severity
	}
	return "default"
}

func (q *request) in(t html.Text) string { return t.In(q.loc) }

// quantity writes a value with its unit. What is measured has more digits
// than a person reads.
func (q *request) quantity(v float64, unit string) string {
	short := func(digits int) string {
		if v == math.Trunc(v) {
			digits = 0
		}
		return q.format.Decimal(v, digits)
	}
	switch unit {
	case definitions.UnitPercent:
		return q.format.Percent(v)
	case "":
		return short(2)
	}
	return short(1) + " " + unit
}

func (q *request) mediaCard(c *api.Opened, a *api.Analysis) html.Node {
	return q.mediaTable(c, a, "", html.T("ui.media"))
}

// legMedia is the media of one leg of a whole call.
func (q *request) legMedia(c *api.Opened, a *api.Analysis, leg int) html.Node {
	n := strconv.Itoa(leg)
	return q.mediaTable(c, a, "leg-"+n+"-", html.T("ui.whole.media", n))
}

// mediaTable has the table of the media. prefix goes before each ID.
func (q *request) mediaTable(c *api.Opened, a *api.Analysis, prefix string, title html.Text) html.Node {
	rows, columns := q.media(c, a), mediaColumns()
	class := func(i int) html.Part { return html.If(columns[i].number, html.Class("number")) }
	head := make([]html.Part, len(columns))
	for i, x := range columns {
		head[i] = html.Th(html.Scope("col"), class(i), x.title)
	}
	encrypted := slices.ContainsFunc(c.RTCP, func(r api.RTCP) bool { return r.Encrypted })
	return html.Div(
		html.Class("card"), html.Header(html.H2(html.ID(prefix+"media"), title)),
		html.If(encrypted, html.P(html.Class("body secondary"), html.T("ui.media.encrypted"))),
		html.Div(html.ID(prefix+"no-media"), html.Class("empty"), html.If(len(rows) > 0, html.Hidden), html.P(html.T("ui.media.none"))),
		html.Ul(html.ID(prefix+"path"), html.Class("body said-of"), html.Each(q.path(a), func(s string) html.Node { return html.Li(html.Data(s)) })),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", prefix+"media"), html.If(len(rows) == 0, html.Hidden), html.Table(
			html.Class("streams"), html.Aria("labelledby", prefix+"media"), html.THead(html.Tr(head...)),
			html.TBody(html.ID(prefix+"streams"), html.Each(rows, func(r stream) html.Node {
				cells := []html.Part{html.If(r.Flow >= 0, html.ID(prefix+streamID(r.Flow)))}
				for i := range r.Cells {
					cells = append(cells, html.Td(class(i), r.Cells[i].draw()))
				}
				return html.Tr(cells...)
			})),
		)),
	)
}

func streamID(flow int) string { return "stream-" + strconv.Itoa(flow) }

// reported is the newest that RTCP said about a source.
type reported struct {
	sent, cname *string
	block       *api.RTCPReport
	end         *api.EndReport // over the whole call
}

// media returns a row for each stream and node that measured it, with the
// reports about the stream beside it. A stream that only its reports tell
// of has a row too.
func (q *request) media(c *api.Opened, a *api.Analysis) []stream {
	f := q.format
	said, sources := map[uint32]*reported{}, []uint32{}
	about := func(ssrc uint32) *reported {
		if said[ssrc] == nil {
			said[ssrc] = &reported{}
			sources = append(sources, ssrc)
		}
		return said[ssrc]
	}
	reports := slices.Clone(c.RTCP)
	slices.SortStableFunc(reports, func(a, b api.RTCP) int {
		if a.At == nil || b.At == nil {
			return 0
		}
		return a.At.Compare(*b.At)
	})
	for i := range reports {
		for j := range reports[i].Packets {
			p := &reports[i].Packets[j]
			if p.Sender != nil {
				about(p.SSRC).sent = new(f.Number(int64(p.Sender.Packets)))
			}
			if deref(p.CNAME) != "" {
				about(p.SSRC).cname = p.CNAME
			}
			for k := range p.Reports {
				about(p.Reports[k].SSRC).block = &p.Reports[k]
			}
		}
	}
	for i := range a.Reports {
		x := &a.Reports[i]
		if r := about(x.SSRC); r.end == nil || r.end.VoIP == nil && x.VoIP != nil || r.end.LossPercent == nil && x.LossPercent != nil {
			r.end = x
		}
	}
	measured := map[int]*api.MeasuredStream{}
	for i := range a.Streams {
		measured[a.Streams[i].Flow] = &a.Streams[i]
	}
	order := make([]int, len(c.Flows))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int {
		a, b := &c.Flows[i], &c.Flows[j]
		return cmp.Or(-cmp.Compare(deref(a.Direction), deref(b.Direction)), cmp.Compare(a.MediaIndex, b.MediaIndex), cmp.Compare(a.SSRC, b.SSRC), cmp.Compare(a.Node, b.Node))
	})
	out, shown := []stream{}, map[uint32]bool{}
	for _, i := range order {
		x, m := &c.Flows[i], measured[i]
		if m == nil {
			m = &api.MeasuredStream{}
		}
		row := []cell{
			{Value: q.way(m, x)},
			{Value: &x.Node},
			q.addresses(x),
			{Value: new(f.Number(int64(x.Packets)))},
			q.loss(m),
			q.jitter(m),
			{},
			q.mos(m),
		}
		if m.Total.LossPercent != nil && x.MaxBurstLoss > 0 {
			row[4].Notes = append(row[4].Notes, q.in(html.T("ui.media.burst", f.Number(int64(x.MaxBurstLoss)))))
		}
		if x.Packets > 0 {
			row[6].Value = new(f.Millis(time.Duration(x.SilenceLongestMS * float64(time.Millisecond))))
		}
		of := []uint32{}
		for _, s := range x.SSRCs {
			of = append(of, s.SSRC)
		}
		if !slices.Contains(of, x.SSRC) {
			of = append(of, x.SSRC)
		}
		var r reported
		for _, s := range of { // the newest source last
			shown[s] = true
			if y := said[s]; y != nil {
				r = reported{cmp.Or(y.sent, r.sent), cmp.Or(y.cname, r.cname), cmp.Or(y.block, r.block), cmp.Or(y.end, r.end)}
			}
		}
		row[0].Notes = q.sender(x.SSRC, &r)
		out = append(out, stream{i, append(row, q.beside(&r, x.ClockRate, m)...)})
	}
	for _, s := range sources {
		if !shown[s] {
			row := make([]cell, 8)
			row[0].Notes = q.sender(s, said[s])
			out = append(out, stream{-1, append(row, q.beside(said[s], nil, &api.MeasuredStream{})...)})
		}
	}
	return out
}

// sender names who sends a stream: its SSRC and, when the reports have it,
// its CNAME.
func (q *request) sender(id uint32, r *reported) []string {
	out := []string{"SSRC " + ssrc(id)}
	if r.cname != nil {
		out = append(out, "CNAME "+*r.cname)
	}
	return out
}

// addresses are from where to where a stream went, and what the SDP said.
func (q *request) addresses(x *api.Flow) cell {
	out := cell{Value: x.Src}
	if x.Dst != nil {
		out.Notes = append(out.Notes, "→ "+*x.Dst)
	}
	if s := q.announced(x); s != nil {
		out.Notes = append(out.Notes, *s)
	}
	return out
}

// against compares a value with a threshold of its stream, and writes the
// threshold beside it.
func (q *request) against(to *cell, m *api.MeasuredStream, metric string, v *float64) {
	i := slices.IndexFunc(m.Thresholds, func(t api.Threshold) bool { return t.Metric == metric && t.Active })
	if i < 0 || !q.shows(definitions.LevelMetrics) || v == nil {
		return
	}
	t := &m.Thresholds[i]
	to.Notes = append(to.Notes, q.in(html.T("ui.threshold", q.quantity(t.Value, t.Unit))))
	if metric == "mos" && *v < t.Value || metric != "mos" && *v > t.Value {
		to.Crossed = severityOf(t.Origin, t.Severity)
	}
}

// loss is that of the whole stream. The threshold looks at what came after
// the answer, which is written when it is not the same.
func (q *request) loss(m *api.MeasuredStream) (out cell) {
	if m.Total.LossPercent == nil {
		return out
	}
	out.Value = new(q.format.Percent(*m.Total.LossPercent))
	v := m.Total.LossPercent
	if m.Answered != nil && m.Answered.LossPercent != nil {
		if v = m.Answered.LossPercent; q.format.Percent(*v) != *out.Value {
			out.Notes = append(out.Notes, q.in(html.T("ui.media.after_answer", q.format.Percent(*v))))
		}
	}
	q.against(&out, m, "loss", v)
	return out
}

// jitter is that at the end of the stream, with the mean, which is what the
// threshold looks at.
func (q *request) jitter(m *api.MeasuredStream) (out cell) {
	if m.Total.JitterMS == nil {
		return out
	}
	out.Value = new(q.format.Decimal(*m.Total.JitterMS, 1) + " ms")
	p := &m.Total
	if m.Answered != nil {
		p = m.Answered
	}
	v := p.JitterMeanMS
	if v != nil {
		out.Notes = append(out.Notes, q.in(html.T("ui.media.mean", q.format.Decimal(*v, 1)+" ms")))
	}
	q.against(&out, m, "jitter", v)
	return out
}

func (q *request) mos(m *api.MeasuredStream) (out cell) {
	if m.Kind != "audio" {
		return out
	}
	if m.MOS.MOS == nil {
		out.Value = new(q.in(html.T("ui.mos.not_estimated")))
		out.Notes = append(out.Notes, q.reason(deref(m.MOS.Reason)))
	} else {
		out.Value = new(q.format.Decimal(*m.MOS.MOS, 1))
		out.Notes = append(out.Notes, q.estimated(&m.MOS))
	}
	if m.Codec != nil {
		out.Notes = append(out.Notes, *m.Codec)
	}
	q.against(&out, m, "mos", m.MOS.MOS)
	return out
}

// estimated says that a value is an estimate, and with which delay.
func (q *request) estimated(e *api.Estimate) string {
	if e.DelayMS == nil {
		return q.in(html.T("ui.mos.estimated"))
	}
	delay := q.format.Decimal(*e.DelayMS, 0) + " ms"
	switch deref(e.Delay) {
	case "measured":
		return q.in(html.T("ui.mos.estimated.measured", delay))
	case "partial":
		return q.in(html.T("ui.mos.estimated.partial", delay))
	}
	return q.in(html.T("ui.mos.estimated.assumed", delay))
}

// reason says why something was not measured or evaluated.
func (q *request) reason(name string) string {
	if name == "order_unknown" {
		return q.in(html.T("ui.segment.order_unknown"))
	}
	if key, ok := rules.Reasons[name]; ok {
		return q.in(html.T(key))
	}
	return name // of a newer version
}

// beside are the cells of what the ends reported. What they did not is
// written so, never as 0.
func (q *request) beside(r *reported, clock *uint32, m *api.MeasuredStream) []cell {
	f := q.format
	out := make([]cell, 4)
	if r.block != nil {
		out[0].Value = new(f.Number(int64(r.block.CumulativeLost)))
		if clock != nil {
			out[1].Value = new(f.Decimal(1000*float64(r.block.Jitter)/float64(*clock), 1) + " ms")
		}
	}
	if e := r.end; e != nil {
		if e.LossPercent != nil && out[0].Value != nil {
			out[0].Notes = append(out[0].Notes, f.Percent(*e.LossPercent))
			q.against(&out[0], m, "loss", e.LossPercent)
		}
		if e.JitterMeanMS != nil && out[1].Value != nil {
			out[1].Notes = append(out[1].Notes, q.in(html.T("ui.media.mean", f.Decimal(*e.JitterMeanMS, 1)+" ms")))
			q.against(&out[1], m, "jitter", e.JitterMeanMS)
		}
		if v := e.VoIP; v != nil {
			if v.RoundTripMS != nil {
				out[2].Value = new(f.Number(int64(*v.RoundTripMS)) + " ms")
			}
			if x := cmp.Or(v.MOSListening, v.MOSTalking); x != nil {
				out[3].Value = new(f.Decimal(*x, 1))
				q.against(&out[3], m, "mos", x)
			}
		}
	}
	for i := range out {
		if out[i].Value == nil {
			out[i].Value = new(q.in(html.T("ui.media.not_reported")))
		}
	}
	if r.sent != nil {
		out[0].Notes = append(out[0].Notes, q.in(html.T("ui.media.rtcp.sent", *r.sent)))
	}
	return out
}

var metricNames = map[string]string{"loss": i18n.Key("ui.media.loss"), "jitter": i18n.Key("ui.media.jitter")}

// path are the sentences over the table: what each side heard and, with
// findings, the first segment where something crossed a threshold.
func (q *request) path(a *api.Analysis) []string {
	out := []string{}
	for i := range a.Scores {
		s := &a.Scores[i]
		who := html.T("ui.heard.callee")
		if s.Direction == "from_callee" {
			who = html.T("ui.heard.caller")
		}
		var value string
		switch {
		case s.Reported != nil && s.Reported.MOS != nil:
			value = q.in(html.T("ui.mos.reported", q.format.Decimal(*s.Reported.MOS, 1)))
			if s.Own.MOS != nil {
				value += "; " + q.format.Decimal(*s.Own.MOS, 1) + " " + q.estimated(&s.Own)
			}
		case s.Own.MOS != nil:
			value = q.format.Decimal(*s.Own.MOS, 1) + " " + q.estimated(&s.Own)
		default:
			value = q.in(html.T("ui.mos.not_estimated")) + ": " + q.reason(deref(s.Own.Reason))
		}
		out = append(out, q.in(who)+": "+value)
	}
	if !q.shows(definitions.LevelFindings) {
		return out
	}
	for i := range a.Segments {
		s := &a.Segments[i]
		if s.Reason != nil {
			out = append(out, q.in(html.T("ui.segment.none", q.sideOf(s.Direction), q.reason(*s.Reason))))
			continue
		}
		place := html.T("ui.segment.between", deref(s.After), deref(s.Before))
		switch {
		case s.After == nil:
			place = html.T("ui.segment.before", deref(s.Before))
		case s.Before == nil:
			place = html.T("ui.segment.after", deref(s.After))
		}
		text := q.in(html.T(
			"ui.segment.found", q.sideOf(s.Direction), q.in(html.T(metricNames[deref(s.Metric)])), q.in(place),
			q.quantity(*s.Measured, deref(s.Unit)), q.quantity(*s.Threshold, deref(s.Unit)),
		))
		if s.Previous != nil {
			text += " " + q.in(html.T("ui.segment.previous", q.quantity(*s.Previous, deref(s.Unit))))
		}
		out = append(out, text)
	}
	return out
}

// sideOf names a direction by who sends.
// way says who sent a stream. Without knowing which side is the caller, it
// is who made the offer of the SDP or who answered it.
func (q *request) way(m *api.MeasuredStream, f *api.Flow) *string {
	if m.Direction != nil {
		return new(q.sideOf(*m.Direction))
	}
	return q.direction(f.Direction)
}

func (q *request) sideOf(direction string) string {
	switch direction {
	case "from_caller":
		return q.in(html.T("ui.side.caller"))
	case "from_callee":
		return q.in(html.T("ui.side.callee"))
	}
	return direction
}
