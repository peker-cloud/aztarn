// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The detail of a call (R-09). The server writes all of it, with the
// messages as a list in pages; the script puts the ladder in the place of
// the list, and follows a call in progress.

// messagesPerPage is for the list, not for the ladder.
const messagesPerPage = 200

func callPage(q *request) error {
	page, err := q.positive("page", 1)
	if err != nil {
		return err
	}
	chosen, err := q.positive("m", 0)
	if err != nil {
		return err
	}
	c, err := q.s.open(q.Caller, q.vars["uuid"])
	if err != nil {
		return err
	}
	if chosen > 0 && chosen <= c.Count && !q.params.Has("page") {
		page = (chosen-1)/messagesPerPage + 1
	}
	raw := q.Who.Can(access.ViewRaw)
	uuid := c.Call.CallUUID
	data := []html.Part{
		html.ID("call"), html.Class("card"), html.DataAttr("uuid", uuid), html.DataAttr("zone", q.location().String()),
		html.DataAttr("state", c.State), html.DataAttr("m", strconv.Itoa(chosen)), html.DataAttr("refresh", q.to("/calls/{uuid}/state", uuid).String()),
	}
	if raw {
		data = append(data, html.DataAttr("raw", q.to("/calls/{uuid}/raw", uuid).With("visit", newVisit()).String()))
	}
	body := []html.Part{
		html.Div(append(data,
			html.Header(
				html.H2(html.Class("parties"), or(c.Call.Caller), html.Data(" → "), or(c.Call.Callee)),
				html.A(html.Class("button"), html.ID("back"), html.Href(q.to("/search")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.detail.back")),
				html.Button(html.Type("button"), html.Hidden, html.ID("copy-link"), html.Icon("link"), html.T("ui.detail.copy_link")),
				html.Button(html.Type("button"), html.DataAttr("copy", "call-id"), html.Icon("copy"), html.T("ui.detail.copy_call_id")),
			),
			html.Dl(html.Class("body pairs facts"), html.Each(q.summary(c), func(p fact) html.Node {
				id := html.If(p.name == "call_id", html.ID("call-id"))
				return html.Div(html.Dt(p.term), html.Dd(id, html.DataAttr("value", p.name), html.If(p.name == "outcome" || p.name == "release_status", errorCode(deref(p.value))), or(p.value)))
			})),
		)...),
		html.Div(html.ID("notices"), html.Each(q.remarks(c), func(r remark) html.Node { return notice(r.Class, r.Class, html.P(html.Data(r.Text))) })),
	}
	if c.DetailState == string(storage.StateFound) {
		body = append(body, q.messageCard(c, page, chosen, raw), q.mediaCard(c), q.clockCard(c))
	}
	return q.show(http.StatusOK, view{title: html.T("ui.detail.title"), body: body, script: "call.js"})
}

// positive reads a whole number from 1 on.
func (q *request) positive(name string, without int) (int, error) {
	if !q.params.Has(name) {
		return without, nil
	}
	n, err := strconv.Atoi(q.params.Get(name))
	if err != nil || n < 1 || n > 1_000_000 {
		return 0, invalid(name + " is not a number from 1 on")
	}
	return n, nil
}

// callState answers the script of a call in progress with what the page
// shows about it, except its messages: the same texts, made by the same
// code.
func callState(q *request) error {
	c, err := q.s.open(q.Caller, q.vars["uuid"])
	if err != nil {
		return err
	}
	out := struct {
		State   string             `json:"state"`
		Values  map[string]*string `json:"values"`
		Remarks []remark           `json:"remarks"`
		Media   [][]*string        `json:"media"`
	}{c.State, map[string]*string{}, q.remarks(c), q.media(c)}
	for _, f := range q.summary(c) {
		out.Values[f.name] = f.value
	}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return q.Send(http.StatusOK, "application/json; charset=utf-8", b)
}

func or(s *string) html.Node {
	if s == nil || *s == "" {
		return absent()
	}
	return html.Data(*s)
}

// fact is a value of the summary: nil when it is not known.
type fact struct {
	name  string
	term  html.Text
	value *string
}

func (q *request) summary(o *api.Opened) []fact {
	c, f := &o.Call, q.format
	when := func(t *time.Time) *string {
		if t == nil {
			return nil
		}
		return new(f.Time(*t))
	}
	list := func(l []string) *string {
		if len(l) == 0 {
			return nil
		}
		return new(strings.Join(l, ", "))
	}
	number := func(n *int) *string {
		if n == nil {
			return nil
		}
		return new(strconv.Itoa(*n))
	}
	millis := func(ms *int64, write func(time.Duration) string) *string {
		if ms == nil {
			return nil
		}
		return new(write(time.Duration(*ms) * time.Millisecond))
	}
	say := func(t html.Text) *string { return new(t.In(q.loc)) }
	result := c.Outcome
	if result != nil && *result == "answered" {
		result = say(html.T("ui.outcome.answered"))
	}
	state := html.T("ui.detail.state.live")
	if o.State != search.CallLive {
		state = html.T("ui.detail.state.ended")
	}
	var by *string
	switch deref(c.ReleasedBy) {
	case "caller":
		by = say(html.T("ui.ended_by.caller"))
	case "callee":
		by = say(html.T("ui.ended_by.callee"))
	case "network":
		by = say(html.T("ui.ended_by.network"))
	}
	sent := html.T("ui.detail.messages.count", f.Number(int64(c.Messages)), f.Number(int64(c.Retransmissions)))
	return []fact{
		{"state", html.T("ui.detail.state"), say(state)},
		{"outcome", html.T("ui.call.outcome"), result},
		{"released_by", html.T("ui.call.ended_by"), by},
		{"close_reason", html.T("ui.detail.closed"), q.closed(c.CloseReason)},
		{"release_status", html.T("ui.detail.release_status"), number(c.ReleaseStatus)},
		{"release_reason", html.T("ui.detail.release_reason"), c.ReleaseReason},
		{"q850_cause", html.T("ui.detail.q850"), number(c.Q850Cause)},
		{"first_at", html.T("ui.detail.first"), when(&c.FirstAt)},
		{"answered_at", html.T("ui.detail.answered"), when(c.AnsweredAt)},
		{"ended_at", html.T("ui.detail.ended"), when(c.EndedAt)},
		{"srd", html.T("ui.call.srd"), millis(c.SRDMS, f.Millis)},
		{"duration", html.T("ui.call.duration"), millis(c.DurationMS, f.Duration)},
		{"from_uri", html.T("ui.detail.from"), c.FromURI},
		{"to_uri", html.T("ui.detail.to"), c.ToURI},
		{"src", html.T("ui.call.src"), c.Src},
		{"dst", html.T("ui.call.dst"), c.Dst},
		{"nodes", html.T("ui.call.nodes"), list(c.NodeIDs)},
		{"codecs", html.T("ui.call.codecs"), list(c.Codecs)},
		{"user_agents", html.T("ui.detail.agents"), list(c.UserAgents)},
		{"messages", html.T("ui.detail.messages"), say(sent)},
		{"call_id", html.T("ui.detail.call_id"), &c.CallID},
	}
}

// closed says why the collector took the call for ended.
func (q *request) closed(reason *string) *string {
	if reason == nil {
		return nil
	}
	var t html.Text
	switch *reason {
	case "bye":
		t = html.T("ui.detail.closed.bye")
	case "cancel":
		t = html.T("ui.detail.closed.cancel")
	case "failure_response":
		t = html.T("ui.detail.closed.failure_response")
	case "no_media":
		t = html.T("ui.detail.closed.no_media")
	case "session_timer":
		t = html.T("ui.detail.closed.session_timer")
	case "max_duration":
		t = html.T("ui.detail.closed.max_duration")
	case "unanswered":
		t = html.T("ui.detail.closed.unanswered")
	case "evicted":
		t = html.T("ui.detail.closed.evicted")
	case "collector_shutdown":
		t = html.T("ui.detail.closed.collector_shutdown")
	default:
		return reason // of a newer version
	}
	return new(t.In(q.loc))
}

// remark is what has to be known to read the page.
type remark struct {
	Class string `json:"class"` // of a notice, and its icon
	Text  string `json:"text"`
}

func (q *request) remarks(c *api.Opened) []remark {
	out := []remark{}
	add := func(class string, t html.Text) { out = append(out, remark{class, t.In(q.loc)}) }
	switch storage.State(c.DetailState) {
	case storage.StateDetailExpired:
		if c.Archived {
			add("warning", html.T("ui.detail.expired.archived", c.Call.FirstAt.UTC().Format(time.DateOnly)))
		} else {
			add("warning", html.T("ui.detail.expired"))
		}
	case storage.StateDetailUnreadable:
		add("warning", html.T("ui.detail.unreadable"))
	case storage.StateDetailTooLarge:
		add("warning", html.T("ui.detail.too_large"))
	}
	if c.Rehydrated {
		add("about", html.T("ui.detail.rehydrated"))
	}
	if c.Call.Partial {
		add("about", html.T("ui.detail.partial"))
	}
	if c.OrderConflict {
		add("warning", html.T("ui.detail.order_conflict"))
	}
	over := c.Overflow
	if len(over) == 0 {
		over = c.Call.Overflow
	}
	if len(over) > 0 {
		var n uint64
		for _, x := range over {
			n += x
		}
		add("warning", html.T("ui.detail.overflow", q.format.Number(int64(n))))
	}
	return out
}

// what names a message: the method of a request, or the status of an answer
// with the method that it answers.
func what(m *api.Message) string {
	switch {
	case m.Method != nil:
		return *m.Method
	case m.Status != nil:
		return fmt.Sprintf("%d (%s)", *m.Status, m.CSeqMethod)
	}
	return m.CSeqMethod
}

// shift writes how much the clock correction moved a time: +4 ms. Without
// one that can be seen it is empty.
func (q *request) shift(d time.Duration) string {
	ms := math.Abs(float64(d) / float64(time.Millisecond))
	if ms < 0.05 {
		return ""
	}
	digits, sign := 0, "+"
	if ms < 9.95 {
		digits = 1
	}
	if d < 0 {
		sign = "-"
	}
	return sign + strings.TrimSuffix(strings.TrimSuffix(q.format.Decimal(ms, digits), ".0"), ",0") + " ms"
}

// correction marks a time that was corrected, with its source and size.
func (q *request) correction(c *api.Opened, o *api.Observation) html.Node {
	by := q.shift(o.CorrectedAt.Sub(o.CapturedAt))
	if by == "" {
		return html.Group()
	}
	i := slices.IndexFunc(c.Corrections, func(x api.Correction) bool { return x.Node == o.Node })
	if i >= 0 && deref(c.Corrections[i].Source) == "estimated" {
		sure := q.format.Percent(math.Round(100 * c.Corrections[i].Confidence))
		return html.Span(html.Class("badge"), html.Title(html.T("ui.detail.clock.estimated_of", o.Node, sure)), html.T("ui.detail.clock.estimated_by", by, sure))
	}
	return html.Span(html.Class("badge"), html.Title(html.T("ui.detail.clock.offset_of", o.Node)), html.Data(by))
}

func (q *request) messageCard(c *api.Opened, page, chosen int, raw bool) html.Node {
	uuid, first := c.Call.CallUUID, (page-1)*messagesPerPage
	var rows []html.Part
	for m := range c.Messages {
		if m.Seq <= first {
			continue
		}
		if m.Seq > first+messagesPerPage {
			break
		}
		rows = append(rows, q.messageRow(c, &m, chosen, raw))
	}
	head := html.Header(
		html.H2(html.ID("messages"), html.T("ui.detail.messages")),
		html.Span(html.ID("live"), html.Class("caption"), html.Hidden),
		html.If(raw, html.Button(html.Type("button"), html.Hidden, html.ID("raw-button"), html.DataAttr("key", "r"), html.Aria("expanded", "false"), html.Aria("controls", "raw"), html.T("ui.detail.raw"))),
	)
	if len(rows) == 0 {
		return html.Div(html.Class("card"), html.ID("flow"), head, html.Div(html.Class("empty"), html.P(html.T("ui.detail.messages.none"))))
	}
	at := func(n int) html.Address { return q.to("/calls/{uuid}", uuid).With("page", strconv.Itoa(n)) }
	last := (c.Count + messagesPerPage - 1) / messagesPerPage
	columns := []html.Part{
		html.Th(html.Scope("col"), html.T("ui.detail.time", q.format.Date(c.Call.FirstAt), q.format.Zone(c.Call.FirstAt))), html.Th(html.Scope("col"), html.T("ui.detail.message")),
		html.Th(html.Scope("col"), html.T("ui.detail.sender")), html.Th(html.Scope("col"), html.T("ui.detail.receiver")), html.Th(html.Scope("col"), html.T("ui.call.nodes")), html.Th(html.Scope("col"), html.T("ui.call.marks")),
	}
	return html.Div(
		html.Class("card"), html.ID("flow"), head,
		html.If(!raw, html.P(html.Class("body secondary"), html.T("ui.detail.raw.permission"))),
		html.If(c.State == search.CallLive, html.NoScript(html.P(html.Class("body secondary"), html.T("ui.detail.live.noscript")))),
		html.Div(
			html.Class("columns"),
			html.Div(
				html.ID("list"),
				html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "messages"), html.Table(html.Aria("labelledby", "messages"), html.THead(html.Tr(columns...)), html.TBody(rows...))),
				html.If(last > 1, html.P(
					html.Class("body actions"),
					html.If(page > 1, html.A(html.Class("button"), html.Href(at(page-1)), html.Icon("left"), html.T("ui.detail.page.previous"))),
					html.Span(html.Class("caption"), html.T("ui.detail.page", q.format.Number(int64(page)), q.format.Number(int64(last)))),
					html.If(page < last, html.A(html.Class("button"), html.Href(at(page+1)), html.T("ui.detail.page.next"), html.Icon("right"))),
				)),
			),
			html.If(raw, html.Section(html.ID("raw"), html.Class("reader"), html.Hidden, html.AriaLabel(html.T("ui.detail.raw")))),
		),
	)
}

func (q *request) messageRow(c *api.Opened, m *api.Message, chosen int, raw bool) html.Node {
	if len(m.Observations) == 0 {
		return html.Group()
	}
	o := &m.Observations[0]
	var name html.Node = html.Data(what(m))
	if m.Status != nil {
		name = html.Span(errorCode(strconv.Itoa(*m.Status)), name)
	}
	if raw {
		name = html.A(html.Href(q.to("/calls/{uuid}/messages/{seq}", c.Call.CallUUID, strconv.Itoa(m.Seq))), name)
	}
	nodes := make([]string, len(m.Observations))
	for i := range m.Observations {
		nodes[i] = m.Observations[i].Node
	}
	badge := func(t html.Text) html.Node { return html.Group(html.Span(html.Class("badge"), t), html.Data(" ")) }
	return html.Tr(
		html.If(m.Seq == chosen, html.Aria("current", "true")),
		html.Td(html.Class("time"), html.Time(html.DateTime(o.CorrectedAt.Format(time.RFC3339Nano)), html.Data(q.format.Exact(o.CorrectedAt)))),
		html.Td(name), html.Td(or(o.Src)), html.Td(or(o.Dst)), html.Td(html.Data(strings.Join(nodes, ", "))),
		html.Td(
			html.If(m.Retransmission, badge(html.T("ui.detail.retransmission"))),
			html.If(m.Late, badge(html.T("ui.detail.late"))),
			q.correction(c, o),
		),
	)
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
		{html.T("ui.media.ssrc"), false},
		{html.T("ui.media.node"), false},
		{html.T("ui.media.src"), false},
		{html.T("ui.media.dst"), false},
		{html.T("ui.media.announced"), false},
		{html.T("ui.media.packets"), true},
		{html.T("ui.media.loss"), true},
		{html.T("ui.media.burst"), true},
		{html.T("ui.media.jitter"), true},
		{html.T("ui.media.silence"), true},
		{html.T("ui.media.rtcp.sent"), true},
		{html.T("ui.media.rtcp.lost"), true},
		{html.T("ui.media.rtcp.jitter"), true},
		{html.T("ui.media.rtcp.cname"), false},
	}
}

func (q *request) mediaCard(c *api.Opened) html.Node {
	rows, columns := q.media(c), mediaColumns()
	class := func(i int) html.Part { return html.If(columns[i].number, html.Class("number")) }
	head := make([]html.Part, len(columns))
	for i, x := range columns {
		head[i] = html.Th(html.Scope("col"), class(i), x.title)
	}
	encrypted := slices.ContainsFunc(c.RTCP, func(r api.RTCP) bool { return r.Encrypted })
	return html.Div(
		html.Class("card"), html.Header(html.H2(html.ID("media"), html.T("ui.media"))),
		html.If(encrypted, html.P(html.Class("body secondary"), html.T("ui.media.encrypted"))),
		html.Div(html.ID("no-media"), html.Class("empty"), html.If(len(rows) > 0, html.Hidden), html.P(html.T("ui.media.none"))),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "media"), html.If(len(rows) == 0, html.Hidden), html.Table(
			html.Aria("labelledby", "media"), html.THead(html.Tr(head...)),
			html.TBody(html.ID("streams"), html.Each(rows, func(r []*string) html.Node {
				cells := make([]html.Part, len(r))
				for i, v := range r {
					cells[i] = html.Td(class(i), or(v))
				}
				return html.Tr(cells...)
			})),
		)),
	)
}

// reported is the newest that RTCP said about a source.
type reported struct {
	sent, cname *string
	block       *api.RTCPReport
}

// media returns a row for each stream and node that measured it, with the
// reports about the stream beside it. A stream that only its reports tell
// of has a row too.
func (q *request) media(c *api.Opened) [][]*string {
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
	flows := slices.Clone(c.Flows)
	slices.SortStableFunc(flows, func(a, b api.Flow) int {
		return cmp.Or(-cmp.Compare(deref(a.Direction), deref(b.Direction)), cmp.Compare(a.MediaIndex, b.MediaIndex), cmp.Compare(a.SSRC, b.SSRC), cmp.Compare(a.Node, b.Node))
	})
	out := [][]*string{}
	shown := map[uint32]bool{}
	beside := func(ssrcs []uint32, clock *uint32) []*string {
		r := make([]*string, 4)
		for _, s := range ssrcs { // the newest source last
			shown[s] = true
			x := said[s]
			if x == nil {
				continue
			}
			r[0], r[3] = cmp.Or(x.sent, r[0]), cmp.Or(x.cname, r[3])
			if x.block != nil {
				r[1] = new(f.Number(int64(x.block.CumulativeLost)))
				if clock != nil {
					r[2] = new(f.Decimal(1000*float64(x.block.Jitter)/float64(*clock), 1) + " ms")
				}
			}
		}
		return r
	}
	for i := range flows {
		x := &flows[i]
		row := []*string{q.direction(x.Direction), new(ssrc(x.SSRC)), &x.Node, x.Src, x.Dst, q.announced(x), new(f.Number(int64(x.Packets))), nil, nil, nil, nil}
		if l := query.Loss(x.Packets, x.Lost); l != nil {
			row[7], row[8] = new(f.Percent(*l)), new(f.Number(int64(x.MaxBurstLoss)))
		}
		if x.JitterMS != nil {
			row[9] = new(f.Decimal(*x.JitterMS, 1) + " ms")
		}
		if x.Packets > 0 {
			row[10] = new(f.Millis(time.Duration(x.SilenceLongestMS * float64(time.Millisecond))))
		}
		of := []uint32{}
		for _, s := range x.SSRCs {
			of = append(of, s.SSRC)
		}
		if !slices.Contains(of, x.SSRC) {
			of = append(of, x.SSRC)
		}
		out = append(out, append(row, beside(of, x.ClockRate)...))
	}
	for _, s := range sources {
		if !shown[s] {
			out = append(out, append([]*string{nil, new(ssrc(s)), nil, nil, nil, nil, nil, nil, nil, nil, nil}, beside([]uint32{s}, nil)...))
		}
	}
	return out
}

func ssrc(n uint32) string { return fmt.Sprintf("0x%08X", n) }

func (q *request) direction(d *string) *string {
	switch deref(d) {
	case "offerer_to_answerer":
		return new(html.T("ui.media.from_offerer").In(q.loc))
	case "answerer_to_offerer":
		return new(html.T("ui.media.from_answerer").In(q.loc))
	}
	return nil
}

// announced compares the addresses of a stream with those of the SDP.
func (q *request) announced(f *api.Flow) *string {
	switch {
	case f.AddressMismatch != nil && f.AddressMismatch.Announced != nil:
		return new(html.T("ui.media.announced.other", *f.AddressMismatch.Announced, cmp.Or(deref(f.AddressMismatch.Observed), "–")).In(q.loc))
	case f.SDPOrigin != nil:
		return new(html.T("ui.media.announced.same").In(q.loc))
	}
	return nil
}

// clockCard says how the times of each node were corrected.
func (q *request) clockCard(c *api.Opened) html.Node {
	if len(c.Corrections) == 0 {
		return html.Group()
	}
	return html.Div(
		html.Class("card"), html.Header(html.H2(html.ID("clocks"), html.T("ui.detail.clock"))),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "clocks"), html.Table(
			html.Aria("labelledby", "clocks"),
			html.THead(html.Tr(
				html.Th(html.Scope("col"), html.T("ui.media.node")), html.Th(html.Scope("col"), html.Class("number"), html.T("ui.detail.clock.added")),
				html.Th(html.Scope("col"), html.T("ui.detail.clock.source")), html.Th(html.Scope("col"), html.Class("number"), html.T("ui.detail.clock.confidence")),
			)),
			html.TBody(html.Each(c.Corrections, func(x api.Correction) html.Node {
				source, sure, by := html.T("ui.detail.clock.none"), absent(), absent()
				switch deref(x.Source) {
				case "measured":
					source = html.T("ui.detail.clock.measured")
				case "estimated":
					source = html.T("ui.detail.clock.estimated", cmp.Or(deref(x.EstimatedAgainst), "–"))
				}
				if s := deref(x.Source); s == "measured" || s == "estimated" {
					sure, by = html.Data(q.format.Percent(math.Round(100*x.Confidence))), html.Data(cmp.Or(q.shift(-time.Duration(x.OffsetNS)), "0 ms"))
				}
				return html.Tr(html.Td(html.Data(x.Node)), html.Td(html.Class("number"), by), html.Td(source), html.Td(html.Class("number"), sure))
			})),
		)),
	)
}
