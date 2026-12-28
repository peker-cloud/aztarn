// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ladder"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The legs of a call: which other calls belong to it, and how that is known
// (007 FR-016, FR-024). The script of a call in progress draws the same from
// the same values.

var methodNames = map[string]string{
	string(correlation.ByHeader): i18n.Key("ui.method.header"), string(correlation.ByReplaces): i18n.Key("ui.method.replaces"),
	string(correlation.ByPlatform): i18n.Key("ui.method.platform"), string(correlation.ByExternal): i18n.Key("ui.method.external"),
	string(correlation.ByFingerprint): i18n.Key("ui.method.media_fingerprint"), string(correlation.BySimilarity): i18n.Key("ui.method.similarity"),
}

// notEvaluated says why a method did not compare a leg.
var notEvaluated = map[string]string{
	string(correlation.Disabled): i18n.Key("ui.legs.reason.disabled"), string(correlation.Encrypted): i18n.Key("ui.legs.reason.encrypted"),
	string(correlation.Transcoded): i18n.Key("ui.legs.reason.transcoded"), string(correlation.NoMedia): i18n.Key("ui.legs.reason.no_media"),
	string(correlation.Silence): i18n.Key("ui.legs.reason.silence"), string(correlation.NoCommonNode): i18n.Key("ui.legs.reason.no_common_node"),
	string(correlation.Clock): i18n.Key("ui.legs.reason.clock"), string(correlation.Limit): i18n.Key("ui.legs.reason.limit"),
	string(correlation.Ambiguous): i18n.Key("ui.legs.reason.ambiguous"), string(correlation.SharedValue): i18n.Key("ui.legs.reason.shared_value"),
	string(correlation.SourceDown): i18n.Key("ui.legs.reason.source_down"), string(correlation.NotEnough): i18n.Key("ui.legs.reason.not_enough_signals"),
	string(correlation.Pressure): i18n.Key("ui.legs.reason.pressure"),
}

// shownLegs is what a page says of a whole call.
type shownLegs struct {
	Whole   string       `json:"whole"` // address of its page; empty without links
	Rows    []shownLeg   `json:"rows"`
	Notes   []string     `json:"notes"` // legs that are not in the rows
	Links   []shownLink  `json:"links"`
	Methods []shownValue `json:"methods"` // what each method said of this call

	// others are the links that were rejected or withdrawn. The script does
	// not need them: only stored calls have a review.
	others []shownLink
}

type shownLeg struct {
	UUID  string `json:"uuid"`
	Href  string `json:"href"`
	Open  bool   `json:"open"` // it is the call of the page
	Cells []cell `json:"cells"`

	to html.Address
}

// shownLink has a line for each method that found the link.
type shownLink struct {
	Title string      `json:"title"`
	Lines []shownLine `json:"lines"`

	link   *api.Link
	stored bool // both of its legs are
}

type shownLine struct {
	Text     string         `json:"text"`
	Messages []shownMessage `json:"messages,omitempty"` // that it is based on
}

type shownMessage struct {
	Text string `json:"text"`
	Href string `json:"href"`

	to html.Address
}

type shownValue struct {
	Term  string `json:"term"`
	Value string `json:"value"`
}

// legColumns are those of the table of legs.
func legColumns() []html.Text {
	return []html.Text{
		html.T("ui.legs.number"), html.T("ui.legs.start"), html.T("ui.call.caller"), html.T("ui.call.callee"), html.T("ui.media.addresses"), html.T("ui.call.nodes"),
		html.T("ui.call.duration"), html.T("ui.call.outcome"), html.T("ui.legs.link"),
	}
}

func (q *request) method(name string) string {
	if key, ok := methodNames[name]; ok {
		return q.in(html.T(key))
	}
	return name // of a newer version
}

// sure writes how certain a link is, without color.
func (q *request) sure(kind string, confidence *int) string {
	if kind == correlation.Probable && confidence != nil {
		return q.in(html.T("ui.legs.probable", q.format.Percent(float64(*confidence))))
	}
	return q.in(html.T("ui.legs.deterministic"))
}

// legs returns what the pages say of the whole call of c.
func (q *request) legs(c *api.CallGroup, uuid string) *shownLegs {
	out := &shownLegs{Rows: []shownLeg{}, Notes: []string{}, Links: []shownLink{}, Methods: []shownValue{}}
	for _, m := range c.Methods {
		value := html.T("ui.legs.method.none")
		switch m.Result {
		case correlation.Linked:
			value = html.T("ui.legs.method.linked")
		case correlation.NotEvaluated:
			why := html.Data(deref(m.Reason))
			if key, ok := notEvaluated[deref(m.Reason)]; ok {
				why = html.T(key)
			}
			value = html.T("ui.legs.method.not_evaluated", why.In(q.loc))
		}
		out.Methods = append(out.Methods, shownValue{q.method(m.Method), value.In(q.loc)})
	}
	g := c.Group
	if g == nil {
		return out
	}
	if len(g.Legs) > 0 {
		out.Whole = q.to("/calls/{uuid}/whole", uuid).String()
	}
	number := map[string]int{}
	stored := map[string]bool{}
	for i := range g.Legs {
		stored[g.Legs[i].CallUUID] = g.Legs[i].State == search.CallStored
		number[g.Legs[i].CallUUID] = i + 1
	}
	for i := range g.Legs {
		out.Rows = append(out.Rows, q.leg(g, i, number))
	}
	note := func(n int, one, many string) {
		switch {
		case n == 1:
			out.Notes = append(out.Notes, q.in(html.T(one)))
		case n > 1:
			out.Notes = append(out.Notes, q.in(html.T(many, q.format.Number(int64(n)))))
		}
	}
	note(g.LegsHidden, i18n.Key("ui.legs.hidden.one"), i18n.Key("ui.legs.hidden"))
	note(g.LegsExpired, i18n.Key("ui.legs.expired.one"), i18n.Key("ui.legs.expired"))
	if g.More {
		out.Notes = append(out.Notes, q.in(html.T("ui.legs.more", strconv.Itoa(correlation.MaxGroup))))
	}
	for i := range g.Links {
		k := &g.Links[i]
		if correlation.State(k.State).Joins() {
			x := q.link(k, number)
			x.stored = stored[k.Legs[0]] && stored[k.Legs[1]]
			out.Links = append(out.Links, x)
		} else {
			out.others = append(out.others, q.link(k, firstAndSecond(k)))
		}
	}
	return out
}

func (q *request) leg(g *api.Group, i int, number map[string]int) shownLeg {
	l, f := &g.Legs[i], q.format
	to := q.to("/calls/{uuid}", l.CallUUID)
	out := shownLeg{UUID: l.CallUUID, Href: to.String(), Open: l.Open, to: to}
	addresses := cell{Value: l.Src}
	if l.Dst != nil {
		addresses.Notes = []string{"→ " + *l.Dst}
	}
	var duration *string
	if l.DurationMS != nil {
		duration = new(f.Duration(time.Duration(*l.DurationMS) * time.Millisecond))
	}
	result := cell{Value: l.Outcome}
	switch {
	case l.State == search.CallLive:
		result.Value = new(q.in(html.T("ui.detail.state.live")))
	case deref(l.Outcome) == "answered":
		result.Value = new(q.in(html.T("ui.outcome.answered")))
	}
	how := cell{Value: new(q.in(html.T("ui.legs.this")))}
	if !l.Open {
		how.Value = new(q.sure(deref(l.Kind), l.Confidence))
		how.Notes = append(how.Notes, q.foundBy(g, l.CallUUID, number)...)
	}
	if l.Transfer {
		how.Notes = append(how.Notes, q.in(html.T("ui.legs.transfer")))
	}
	out.Cells = []cell{
		{Value: new(strconv.Itoa(i + 1))},
		{Value: new(f.Exact(l.StartedAt)), Notes: []string{f.Date(l.StartedAt)}},
		{Value: l.Caller},
		{Value: l.Callee},
		addresses,
		{Value: new(strings.Join(l.NodeIDs, ", "))},
		{Value: duration},
		result, how,
	}
	return out
}

// foundBy names the methods of the link that brings a leg to the call of the
// page: that with it, or with another leg.
func (q *request) foundBy(g *api.Group, uuid string, number map[string]int) []string {
	var with *api.Link
	other := ""
	for i := range g.Links {
		k := &g.Links[i]
		if !slices.Contains(k.Legs, uuid) {
			continue
		}
		o := k.Legs[0]
		if o == uuid {
			o = k.Legs[1]
		}
		if number[o] == 0 {
			continue
		}
		open := g.Legs[number[o]-1].Open
		if with == nil || open {
			with, other = k, o
		}
		if open {
			break
		}
	}
	if with == nil {
		return nil // through a leg that is out of reach
	}
	out := []string{q.method(with.Method)}
	if !g.Legs[number[other]-1].Open {
		out = append(out, q.in(html.T("ui.legs.with", strconv.Itoa(number[other]))))
	}
	return out
}

// firstAndSecond numbers the legs of a link that has no group.
func firstAndSecond(k *api.Link) map[string]int { return map[string]int{k.Legs[0]: 1, k.Legs[1]: 2} }

func (q *request) link(k *api.Link, number map[string]int) shownLink {
	a, b := strconv.Itoa(number[k.Legs[0]]), strconv.Itoa(number[k.Legs[1]])
	title := q.in(html.T("ui.legs.between", a, b)) + ": " + q.sure(k.Kind, k.Confidence)
	switch k.State {
	case string(correlation.Confirmed):
		title += ", " + q.in(html.T("ui.link.confirmed"))
	case string(correlation.Rejected):
		title += ", " + q.in(html.T("ui.link.rejected"))
	case string(correlation.Withdrawn):
		title += ", " + q.in(html.T("ui.link.withdrawn"))
		if len(k.Evidence) > 0 {
			if why, ok := withdrawnFor[correlation.Reason(deref(k.Evidence[0].Withdrawn))]; ok {
				title += ": " + q.in(html.T(why))
			}
		}
	}
	out := shownLink{Title: title, Lines: []shownLine{}, link: k}
	for i := range k.Evidence {
		out.Lines = append(out.Lines, q.saw(&k.Evidence[i], k, number))
	}
	return out
}

// withdrawnFor says why a link was withdrawn.
var withdrawnFor = map[correlation.Reason]string{
	correlation.SharedValue: i18n.Key("ui.link.withdrawn.shared_value"), correlation.Ambiguous: i18n.Key("ui.link.withdrawn.ambiguous"),
	correlation.LowerScore: i18n.Key("ui.link.withdrawn.lower_score"), correlation.NotEnough: i18n.Key("ui.link.withdrawn.not_enough_signals"),
}

var signalNames = map[string]string{
	"numbers": i18n.Key("ui.signal.numbers"), "start": i18n.Key("ui.signal.start"), "ringing": i18n.Key("ui.signal.ringing"), "answer": i18n.Key("ui.signal.answer"),
	"end": i18n.Key("ui.signal.end"), "ports": i18n.Key("ui.signal.ports"), "silences": i18n.Key("ui.signal.silences"),
}

// saw writes what a method saw, with links to the messages.
func (q *request) saw(e *api.LinkEvidence, k *api.Link, number map[string]int) shownLine {
	f := q.format
	at := func(leg int, seq uint32) shownMessage {
		to := q.to("/calls/{uuid}", k.Legs[leg]).With("m", strconv.Itoa(int(seq)))
		return shownMessage{Text: q.in(html.T("ui.legs.message", strconv.Itoa(number[k.Legs[leg]]), strconv.Itoa(int(seq)))), Href: to.String(), to: to}
	}
	when := func() string {
		if e.At == nil {
			return "–"
		}
		return f.Time(*e.At)
	}
	line := shownLine{Text: q.method(e.Method) + ". "}
	switch e.Method {
	case string(correlation.ByHeader):
		if e.CallID != nil {
			line.Text += q.in(html.T("ui.legs.saw.header_call_id", deref(e.Header), deref(e.Value)))
		} else {
			line.Text += q.in(html.T("ui.legs.saw.header", deref(e.Header), deref(e.Value)))
		}
		for i, seq := range e.Messages {
			if seq > 0 && i < len(k.Legs) {
				line.Messages = append(line.Messages, at(i, seq))
			}
		}
	case string(correlation.ByReplaces):
		line.Text += q.in(html.T("ui.legs.saw.replaces", deref(e.CallID)))
		if e.Message != nil {
			line.Messages = append(line.Messages, at(1, *e.Message))
		}
	case string(correlation.ByPlatform):
		basis := html.T("ui.legs.saw.platform.linkedid", deref(e.Source), when())
		if deref(e.Basis) == "bridge" {
			basis = html.T("ui.legs.saw.platform.bridge", deref(e.Source), when())
		}
		line.Text += q.in(basis)
	case string(correlation.ByExternal):
		line.Text += q.in(html.T("ui.legs.saw.external", deref(e.Source), when()))
	case string(correlation.ByFingerprint):
		delay := "–"
		if e.DelayMS != nil {
			delay = f.Number(*e.DelayMS) + " ms"
		}
		line.Text += q.in(html.T("ui.legs.saw.media", number64(f.Number, e.Equal), number64(f.Number, e.Compared), deref(e.Host), strings.Join(e.Nodes, ", "), delay))
		if e.InProgress != nil && *e.InProgress {
			line.Text += " " + q.in(html.T("ui.legs.saw.in_progress"))
		}
	case string(correlation.BySimilarity):
		next := "–"
		if e.NextBest != nil {
			next = f.Percent(float64(*e.NextBest))
		}
		score := "–"
		if e.Score != nil {
			score = f.Percent(float64(*e.Score))
		}
		line.Text += q.in(html.T("ui.legs.saw.similarity", score, next))
		var parts []string
		for _, s := range e.Signals {
			name := s.Name
			if key, ok := signalNames[name]; ok {
				name = q.in(html.T(key))
			}
			value := q.in(html.T("ui.signal.not_observed"))
			if s.Value != nil {
				value = f.Decimal(*s.Value, 2)
			}
			parts = append(parts, name+" "+value)
		}
		if len(parts) > 0 {
			line.Text += " " + strings.Join(parts, " · ")
		}
	}
	return line
}

func number64(write func(int64) string, n *int) string {
	if n == nil {
		return "–"
	}
	return write(int64(*n))
}

// legsCard is the section of a call. Without links it is one closed line.
func (q *request) legsCard(v *shownLegs) html.Node {
	return html.Div(html.ID("legs"), html.Class("card"), q.legsInside(v), q.rejectedLinks(v))
}

func (q *request) legsInside(v *shownLegs) html.Node {
	if len(v.Rows) == 0 {
		if len(v.Methods) == 0 {
			return html.P(html.Class("body secondary"), html.T("ui.legs.none"), html.Data(" "), html.T("ui.legs.none.expired"))
		}
		return html.Details(html.Class("body"), html.Summary(html.T("ui.legs.none")), q.methodList(v))
	}
	return html.Group(
		html.Header(html.H2(html.ID("legs-title"), html.T("ui.legs")), html.A(html.Class("button"), html.ID("whole"), html.Href(q.to("/calls/{uuid}/whole", q.vars["uuid"])), html.T("ui.legs.whole"))),
		q.legTable(v, nil, nil),
		q.legsMore(v),
	)
}

// legTable has a row for each leg. chosen is nil, or has a box for each one
// that is marked when it is in the flow. data goes with the row of a leg.
func (q *request) legTable(v *shownLegs, chosen map[string]bool, data func(string) []html.Part) html.Node {
	head := []html.Part{}
	if chosen != nil {
		head = append(head, html.Th(html.Scope("col"), html.T("ui.legs.shown")))
	}
	for _, t := range legColumns() {
		head = append(head, html.Th(html.Scope("col"), t))
	}
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "legs-title"), html.Table(
		html.Class("legs"), html.Aria("labelledby", "legs-title"), html.THead(html.Tr(head...)),
		html.TBody(html.Each(v.Rows, func(r shownLeg) html.Node {
			cells := []html.Part{html.If(r.Open, html.Aria("current", "true"))}
			if data != nil {
				cells = append(cells, data(r.UUID)...)
			}
			if chosen != nil {
				cells = append(cells, html.Td(html.Input(html.Type("checkbox"), html.Name("leg"), html.Value(r.UUID), html.If(chosen[r.UUID], html.Checked), html.AriaLabel(html.T("ui.legs.show_leg", *r.Cells[0].Value)))))
			}
			for i := range r.Cells {
				value := r.Cells[i].draw()
				if i == 0 {
					value = html.A(html.Href(r.to), html.AriaLabel(html.T("ui.legs.open", *r.Cells[0].Value)), html.Data(*r.Cells[0].Value))
				}
				cells = append(cells, html.Td(errorCode(deref(r.Cells[i].Value)), value))
			}
			return html.Tr(cells...)
		})),
	))
}

func (q *request) methodList(v *shownLegs) html.Node {
	return html.Group(html.P(html.Class("caption"), html.T("ui.legs.methods.about")), html.Dl(html.Class("pairs"), html.Each(v.Methods, func(m shownValue) html.Node {
		return html.Group(html.Dt(html.Data(m.Term)), html.Dd(html.Data(m.Value)))
	})))
}

// legsMore is what goes under the table: the legs that it does not have, how
// each link is known, and what each method said.
func (q *request) legsMore(v *shownLegs) html.Node {
	out := []html.Node{html.Each(v.Notes, func(n string) html.Node { return html.P(html.Class("body secondary"), html.Data(n)) })}
	if len(v.Links) > 0 {
		out = append(out, html.Details(
			html.Class("body"), html.ID("evidence"), html.Summary(html.T("ui.legs.evidence", q.format.Number(int64(len(v.Links))))),
			html.Ul(html.Class("links"), html.Each(v.Links, func(k shownLink) html.Node {
				return html.Li(html.H3(html.Data(k.Title)), drawEvidence(k.Lines), q.reviewLink(k.link, k.stored, q.to("/calls/{uuid}", q.vars["uuid"]).At("legs")))
			})),
		))
	}
	if len(v.Methods) > 0 {
		out = append(out, html.Details(html.Class("body"), html.ID("methods"), html.Summary(html.T("ui.legs.methods")), q.methodList(v)))
	}
	return html.Group(out...)
}

func drawEvidence(lines []shownLine) html.Node {
	return html.Each(lines, func(l shownLine) html.Node {
		return html.P(html.Data(l.Text), html.Each(l.Messages, func(m shownMessage) html.Node {
			return html.Group(html.Data(" "), html.A(html.Href(m.to), html.Data(m.Text)))
		}))
	})
}

// overLimit tells whether a whole call has more legs than one flow.
func overLimit(g *api.Group) bool { return len(g.Legs) > ladder.MaxLegs }
