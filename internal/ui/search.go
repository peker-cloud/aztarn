// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The search (R-10). The address of a page with results always has an
// absolute range, written in one way; every other one is answered with a
// redirection to it, before anything is read or recorded.

// searchParams are those of the address. The last three are the fields of
// the assisted filter, which end up in q.
// saved is a saved search: alone it leads to its query and range.
var searchParams = []string{"q", "from", "to", "last", "cursor", "saved", "field", "op", "value"}

func searchPage(q *request) error {
	if len(q.params) == 0 {
		return q.searchView(http.StatusOK, "", query.RangeText{}, nil, q.savedTable(), q.examples())
	}
	if len(q.params) == 1 && q.params.Has("saved") {
		return q.openSaved(q.params.Get("saved"))
	}
	text, rng, to := q.asked()
	if to != nil {
		return q.redirect(*to)
	}
	found, err := q.s.search(q.Caller, api.SearchRequest{Query: text, Range: rng, Limit: q.choice.PageSize, Cursor: q.params.Get("cursor")})
	if err != nil {
		x := q.refusal(err)
		return q.searchView(x.Status, text, rng, &x, q.notSearched(text, rng, &x)...)
	}
	return q.searchView(http.StatusOK, text, rng, nil, q.results(text, found)...)
}

// asked reads the address: what to search, or the address to go to instead.
// A range with a mistake is searched as it is, so that the answer and the
// record are those of the API.
func (q *request) asked() (text string, rng query.RangeText, to *html.Address) {
	p := q.params
	text = query.Plain(p.Get("q"))
	if x := query.Compose(p.Get("field"), query.Operator(p.Get("op")), p.Get("value")); x != "" {
		if slices.ContainsFunc(query.Parts(text), func(p query.Part) bool { return text[p.Position:p.Position+p.Length] == "OR" }) {
			text = "(" + text + ")"
		}
		text = strings.TrimSpace(text + " " + x)
	}
	rng = query.RangeText{From: p.Get("from"), To: p.Get("to")}
	filter := p.Has("field") || p.Has("op") || p.Has("value") || p.Has("last")
	if !filter && text == p.Get("q") && canonical(rng.From) && canonical(rng.To) {
		return text, rng, nil
	}
	rng.Zone = q.zone()
	if last := p.Get("last"); last != "" { // a form sends the other two as well
		rng = query.RangeText{Last: last}
	}
	without, _ := q.SearchRanges()
	r, err := rng.Parse(q.s.o.Clock.Now().Truncate(time.Second), without)
	if err != nil {
		return text, rng, nil
	}
	return "", rng, new(q.searched(text, r.From, r.To))
}

// searched is the address of a search.
func (q *request) searched(text string, from, to time.Time) html.Address {
	return q.withSaved(q.to("/search").With("q", text).With("from", from.UTC().Format(time.RFC3339Nano)).With("to", to.UTC().Format(time.RFC3339Nano)))
}

// again is the address of the same search over the latest time.
func (q *request) again(text string, length time.Duration) html.Address {
	return q.withSaved(q.to("/search").With("q", text).With("last", query.LastText(length)))
}

func canonical(s string) bool {
	t, err := time.Parse(time.RFC3339Nano, s)
	return err == nil && t.UTC().Format(time.RFC3339Nano) == s
}

func (q *request) searchView(status int, text string, rng query.RangeText, x *api.Refusal, more ...html.Part) error {
	return q.show(status, view{title: html.T("ui.search.title"), body: append([]html.Part{q.searchForm(text, rng, x), q.savedCard(text, rng)}, more...), script: "search.js"})
}

// ranges are the common choices.
var ranges = []recentRange{
	{15 * time.Minute, i18n.Key("ui.search.last.15m")},
	{time.Hour, i18n.Key("ui.search.last.1h")},
	{6 * time.Hour, i18n.Key("ui.search.last.6h")},
	{24 * time.Hour, i18n.Key("ui.search.last.24h")},
	{7 * 24 * time.Hour, i18n.Key("ui.search.last.7d")},
}

// operators are those that the assisted filter offers. A block of addresses
// and a range are written as a value.
var operators = []struct {
	op  query.Operator
	key string
}{
	{query.OpEqual, i18n.Key("ui.search.op.equal")},
	{query.OpContains, i18n.Key("ui.search.op.contains")},
	{query.OpPrefix, i18n.Key("ui.search.op.prefix")},
	{query.OpSuffix, i18n.Key("ui.search.op.suffix")},
	{query.OpGreater, i18n.Key("ui.search.op.greater")},
	{query.OpGreaterEqual, i18n.Key("ui.search.op.greater_equal")},
	{query.OpLess, i18n.Key("ui.search.op.less")},
	{query.OpLessEqual, i18n.Key("ui.search.op.less_equal")},
	{query.OpNone, i18n.Key("ui.search.op.none")},
}

func (q *request) searchForm(text string, rng query.RangeText, x *api.Refusal) html.Node {
	field := []html.Part{
		html.ID("q"), html.Name("q"), html.Type("text"), html.Value(text), html.AutoComplete("off"), html.DataAttr("key", "/"),
		html.Placeholder(html.T("ui.search.placeholder")), html.If(len(q.params) == 0, html.AutoFocus),
	}
	chips := query.Parts(text)
	if x != nil {
		field = append(field, html.Aria("invalid", "true"), html.Aria("describedby", "why"))
		chips = nil // what has a mistake stays as it was typed
	}
	without, most := q.SearchRanges()
	return html.Form(
		html.Class("card query"), html.Role("search"), html.Method("get"), html.Action(q.to("/search")),
		html.Div(
			html.Class("line"),
			html.Div(
				html.Class("search grow"), html.DataAttr("tokens", ""), html.Label(html.For("q"), html.Icon("search"), html.Span(html.Class("unseen"), html.T("ui.search.query"))),
				html.If(len(chips) > 0, html.Span(html.Class("chips"), html.Each(chips, func(p query.Part) html.Node {
					return html.Span(html.Class("chip"), html.Data(text[p.Position:p.Position+p.Length]))
				}))),
				html.Input(field...),
			),
			html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.search.submit")),
		),
		html.Div(
			html.Class("line"),
			html.Div(html.Class("field"), html.Label(html.For("last"), html.T("ui.search.range")), q.lastChoice(rng, without, most)),
			q.momentField("from", html.T("ui.search.from"), rng.From),
			q.momentField("to", html.T("ui.search.to"), rng.To),
			html.P(html.Class("caption"), html.T("ui.search.zone", cmp.Or(q.zone(), "UTC"))),
		),
		q.assisted(),
		html.If(q.params.Has("saved"), html.Input(html.Type("hidden"), html.Name("saved"), html.Value(q.params.Get("saved")))),
	)
}

func (q *request) lastChoice(rng query.RangeText, without, most time.Duration) html.Node {
	return lastOf(ranges, rng, without, most)
}

// recentRange is a common choice.
type recentRange struct {
	last time.Duration
	key  string
}

func lastOf(ranges []recentRange, rng query.RangeText, without, most time.Duration) html.Node {
	absolute := rng.From != "" || rng.To != ""
	chosen := without
	if d, ok := query.Last(rng.Last); ok {
		chosen = d
	}
	list, listed := []html.Part{html.ID("last"), html.Name("last")}, false
	option := func(d time.Duration, text html.Text) {
		listed = listed || d == chosen
		list = append(list, html.Option(html.Value(query.LastText(d)), html.If(!absolute && d == chosen, html.Selected), text))
	}
	for _, r := range ranges {
		if r.last <= most {
			option(r.last, html.T(r.key))
		}
	}
	if !listed {
		option(chosen, html.T("ui.search.last.other", query.LastText(chosen)))
	}
	return html.Select(append(list, html.Option(html.Value(""), html.If(absolute, html.Selected), html.T("ui.search.last.none")))...)
}

// momentField is a time in the zone of the person. A clock that is moved
// back shows an hour twice: a time of the second one is written with its
// offset, because the field of a browser has none.
func (q *request) momentField(name string, label html.Text, value string) html.Node {
	kind := "datetime-local"
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		const face = "2006-01-02T15:04:05"
		t = t.In(q.location())
		value = t.Format(face)
		if r, err := (query.RangeText{From: value, Zone: q.zone()}).Parse(t.Add(24*time.Hour), 0); err != nil || r.From.Unix() != t.Unix() {
			kind, value = "text", t.Format(time.RFC3339)
		}
	} else if value != "" {
		kind = "text" // what was typed is kept
	}
	return html.Div(html.Class("field"), html.Label(html.For(name), label),
		html.Input(html.ID(name), html.Name(name), html.Type(kind), html.If(kind != "text", html.Step("1")), html.Value(value)))
}

// assisted makes a condition without the language. It has every field that
// this version measures.
func (q *request) assisted() html.Node {
	fields := []html.Part{html.ID("field"), html.Name("field"), html.Option(html.Value(""), html.T("ui.search.filter.choose"))}
	nodes := q.nodeNames()
	var trunks []string
	for _, t := range q.InUse().Document().Trunks {
		if q.SeesTrunk(t.Name) {
			trunks = append(trunks, t.Name)
		}
	}
	tenants := q.tenantNames()
	for i := range query.Fields() {
		f := &query.Fields()[i]
		if !f.Measured || !f.In(query.Calls) {
			continue
		}
		ops, values := make([]string, len(f.Operators)), f.Values
		for i, o := range f.Operators {
			ops[i] = string(o)
		}
		switch f.Name {
		case "node", "node.first":
			values = nodes
		case "trunk", "trunk.in", "trunk.out":
			values = trunks
		case "tenant":
			if len(tenants) == 0 || !q.SeesAllNames() {
				continue // who is limited does not need to know of them
			}
			values = tenants
		}
		fields = append(fields, html.Option(
			html.Value(f.Name), html.DataAttr("ops", strings.Join(ops, " ")), html.DataAttr("values", strings.Join(values, " ")),
			html.DataAttr("names", strings.Join(append([]string{f.Name}, f.Aliases...), " ")), html.T("ui.search.filter.field", f.Name, html.T(f.Description)),
		))
	}
	ops := []html.Part{html.ID("op"), html.Name("op")}
	for _, o := range operators {
		ops = append(ops, html.Option(html.Value(string(o.op)), html.T(o.key)))
	}
	return html.Details(
		html.Class("filters"), html.Summary(html.Class("button"), html.Icon("plus"), html.T("ui.search.filter")),
		html.Div(
			html.Class("line"),
			html.Div(html.Class("field"), html.Label(html.For("field"), html.T("ui.search.filter.what")), html.Select(fields...)),
			html.Div(html.Class("field"), html.Label(html.For("op"), html.T("ui.search.filter.how")), html.Select(ops...)),
			html.Div(html.Class("field"), html.Label(html.For("value"), html.T("ui.search.filter.value")), html.Input(html.ID("value"), html.Name("value"), html.Type("text"), html.AutoComplete("off"))),
			html.Button(html.Type("submit"), html.T("ui.search.filter.add")),
		),
	)
}

// examples are for who opens the search without anything to search.
func (q *request) examples() html.Node {
	row := func(what html.Text, text string) html.Node {
		return html.Tr(html.Td(what), html.Td(html.Code(html.Data(text))))
	}
	return html.Div(
		html.Class("card"), html.Header(html.H2(html.T("ui.search.examples"))),
		html.Div(html.Class("body"), html.P(html.T("ui.search.examples.plain"))),
		html.Table(
			html.Class("wrap"),
			html.THead(html.Tr(html.Th(html.Scope("col"), html.T("ui.search.examples.what")), html.Th(html.Scope("col"), html.T("ui.search.examples.write")))),
			html.TBody(
				row(html.T("ui.search.example.ending"), "to:*0142"),
				row(html.T("ui.search.example.code"), "code:>=500"),
				row(html.T("ui.search.example.network"), "src:192.0.2.0/24"),
				row(html.T("ui.search.example.short"), "duration:<5s"),
				row(html.T("ui.search.example.both"), "from:1155* code:486 OR code:603"),
				row(html.T("ui.search.example.not"), "to:*0142 -code:200"),
			),
		),
	)
}

// mistake shows what was typed with its mistake marked, and what could be
// meant.
func (q *request) mistake(text string, x *api.Refusal, where query.Place, to func(string) html.Address) html.Node {
	out := []html.Node{marked(text, x)}
	if meant := query.Meant(text, where); len(meant) > 0 {
		out = append(out, html.P(html.T("ui.search.meant")), html.Ul(html.Class("actions"), html.Each(meant, func(s string) html.Node {
			return html.Li(html.A(html.Class("button"), html.Href(to(s)), html.Code(html.Data(s))))
		})))
	}
	return html.Group(out...)
}

// marked shows a text with its mistake marked.
func marked(text string, x *api.Refusal) html.Node {
	at, end := x.Details.Position, x.Details.Position+x.Details.Length
	mark := html.Data(text[at:end])
	if at == end {
		mark = html.Data("…")
	}
	return html.P(html.Class("typed"), html.Code(html.Data(text[:at]), html.B(html.Class("mistake"), html.ID("mistake"), mark), html.Data(text[end:])))
}

// notSearched says why there are no results, and what can be done.
func (q *request) notSearched(text string, rng query.RangeText, x *api.Refusal) []html.Part {
	why := []html.Part{html.ID("why"), html.Role("alert"), q.why(x)}
	body := []html.Part{html.Class("card body")}
	from, to, absolute := moments(rng)
	c := x.Error.Code
	switch {
	case x.Details != nil && slices.Contains([]errcode.Code{errcode.QueryInvalid, errcode.QueryUnknownField, errcode.QueryFieldNotHere, errcode.QueryLimit}, c):
		body = append(body, q.mistake(text, x, query.Calls, func(s string) html.Address {
			if absolute {
				return q.searched(s, from, to)
			}
			return q.withSaved(q.to("/search").With("q", s))
		}), q.inside(text, rng))
	case c == errcode.SearchRangeTooLong && absolute:
		_, most := q.SearchRanges()
		body = append(body, html.P(html.A(html.Class("button"), html.Href(q.searched(text, to.Add(-most), to)), html.T("ui.search.shorter", q.format.Time(to.Add(-most))))))
		return append([]html.Part{html.Div(why...), html.Div(body...)}, q.counts(text, rng, from, to))
	case c == errcode.SearchCursorInvalid && absolute:
		body = append(body, html.P(html.A(html.Class("button"), html.Href(q.searched(text, from, to)), html.T("ui.search.first"))))
	case x.Status >= http.StatusInternalServerError || x.Wait > 0:
		body = append(body, html.P(html.A(html.Class("button"), html.Href(q.here()), html.Icon("refresh"), html.T("ui.search.retry"))))
	default:
		return []html.Part{html.Div(why...)}
	}
	return []html.Part{html.Div(why...), html.Div(body...)}
}

func moments(rng query.RangeText) (from, to time.Time, ok bool) {
	if !canonical(rng.From) || !canonical(rng.To) {
		return from, to, false
	}
	from, _ = time.Parse(time.RFC3339Nano, rng.From)
	to, _ = time.Parse(time.RFC3339Nano, rng.To)
	return from, to, true
}

// results shows a page of calls, with what it does not cover.
func (q *request) results(text string, c *api.Calls) []html.Part {
	from, to := c.Range.From, c.Range.To
	first := q.params.Get("cursor") == ""
	next := html.Address{}
	if c.Next != nil {
		next = q.searched(text, from, to).With("cursor", *c.Next)
	}
	out := q.gaps(&c.PageInfo, next)
	count := q.countOf(len(c.Calls), first, &c.PageInfo)
	head := html.Header(
		html.H2(html.ID("count"), count),
		html.Span(html.Class("caption"), html.T("ui.search.covers", q.format.Time(from), q.format.Time(to))),
		html.Button(html.Type("button"), html.Hidden, html.DataAttr("link", ""), html.Icon("link"), html.T("ui.search.copy")),
		html.Button(html.Type("button"), html.Hidden, html.DataAttr("link", "again"), html.Icon("clock"), html.T("ui.search.copy_relative")),
		html.A(html.Class("button"), html.ID("again"), html.Href(q.again(text, to.Sub(from))), html.Icon("refresh"), html.T("ui.search.again")),
		html.If(len(c.Calls) > 1, html.Button(html.Type("submit"), html.ID("compare-button"), html.Of("compare"), html.Title(html.T("ui.search.compare.about")), html.Icon("compare"), html.T("ui.search.compare"))),
		q.saveThis(text, query.RangeText{From: q.params.Get("from"), To: q.params.Get("to")}),
	)
	var body html.Node = html.Div(html.Class("empty"), html.P(html.T("ui.search.none")))
	if len(c.Calls) > 0 {
		body = q.callTable(c)
	}
	foot := html.Div(html.Class("body actions"),
		html.If(!first, html.A(html.Class("button"), html.Href(q.searched(text, from, to)), html.T("ui.search.first"))),
		html.If(c.Next != nil && !c.Partial, html.A(html.Class("button"), html.ID("next"), html.Href(next), html.T("ui.search.next"), html.Icon("right"))))
	if len(c.Calls) > 1 {
		out = append(out, html.Form(html.ID("compare"), html.Hidden, html.Method("get"), html.Action(q.to("/compare"))))
	}
	return append(out, html.Div(html.Class("card"), head, body, html.If(!first || c.Next != nil && !c.Partial, foot)))
}

// gaps says what a page of calls does not have.
func (q *request) gaps(c *api.PageInfo, next html.Address) (out []html.Part) {
	if len(c.NotMeasured) > 0 {
		out = append(out, notice("warning", "warning", html.P(html.T("ui.search.not_measured", strings.Join(c.NotMeasured, ", ")))))
	}
	if c.Partial {
		why := html.T("ui.search.partial.timeout")
		if c.Reason != nil && *c.Reason == search.ReasonDayDropped {
			why = html.T("ui.search.partial.day_dropped")
		}
		out = append(out, notice("warning", "warning",
			html.P(html.B(why)), html.P(html.T("ui.search.partial.covered", q.format.Time(c.CompleteFrom), q.format.Time(c.Range.To))),
			html.If(c.Next != nil, html.P(html.A(html.ID("continue"), html.Href(next), html.T("ui.search.continue"))))))
	}
	if c.OldestStored != nil {
		out = append(out, notice("", "about", html.P(html.T("ui.search.oldest", q.format.Time(*c.OldestStored)))))
	}
	if c.DataSince != nil {
		out = append(out, html.Div(html.ID("data-since"), notice("", "about", html.P(html.T("ui.search.data_since", q.format.Time(*c.DataSince))))))
	}
	return out
}

func (q *request) countOf(calls int, first bool, c *api.PageInfo) html.Text {
	// The total is known only when this is everything.
	n := q.format.Number(int64(calls))
	switch {
	case c.Next != nil:
		return html.T("ui.search.count.more", n)
	case first && !c.Partial && calls == 1:
		return html.T("ui.search.count.one")
	case first && !c.Partial:
		return html.T("ui.search.count.all", n)
	}
	return html.T("ui.search.count.last", n)
}

// column is one of a table of calls.
type column struct {
	title  html.Text
	number bool
	cell   func(*api.FoundCall) html.Node
}

func (q *request) callTable(c *api.Calls) html.Node {
	f := q.format
	newest, oldest := c.Calls[0].FirstAt, c.Calls[len(c.Calls)-1].FirstAt
	times, several := f.Over(oldest, newest), len(c.Calls) > 1
	data := func(s string) html.Node { return html.Data(s) }
	list := func(s []string) html.Node {
		if len(s) == 0 {
			return absent()
		}
		return html.Data(strings.Join(s, ", "))
	}
	columns := []column{
		{html.T("ui.call.start", times.Heading()), false, func(c *api.FoundCall) html.Node {
			at := times.Cell(c.FirstAt)
			return html.Group(
				choice(several, c, at),
				html.A(html.Href(q.to("/calls/{uuid}", c.CallUUID)), html.Time(html.Class("time"), html.DateTime(c.FirstAt.UTC().Format(time.RFC3339Nano)), html.Data(at))),
			)
		}},
		{html.T("ui.call.caller"), false, func(c *api.FoundCall) html.Node { return or(c.Caller) }},
		{html.T("ui.call.callee"), false, func(c *api.FoundCall) html.Node { return or(c.Callee) }},
		{html.T("ui.call.outcome"), false, func(c *api.FoundCall) html.Node {
			if c.Legs != nil {
				return html.Group(outcome(&c.Call), data(" "), q.legsMark(c.CallUUID, *c.Legs, c.LegsMore))
			}
			return outcome(&c.Call)
		}},
		{html.T("ui.call.duration"), true, func(c *api.FoundCall) html.Node {
			return known(c.DurationMS, func(ms int64) string { return f.Duration(time.Duration(ms) * time.Millisecond) })
		}},
		{html.T("ui.call.srd"), true, func(c *api.FoundCall) html.Node {
			return known(c.SRDMS, func(ms int64) string { return f.Millis(time.Duration(ms) * time.Millisecond) })
		}},
		{html.T("ui.call.loss"), true, func(c *api.FoundCall) html.Node {
			return known(c.RTPFromCaller, func(t api.RTPTotals) string { return loss(q, t) })
		}},
		{html.T("ui.call.loss_back"), true, func(c *api.FoundCall) html.Node {
			return known(c.RTPFromCallee, func(t api.RTPTotals) string { return loss(q, t) })
		}},
		{html.T("ui.call.ended_by"), false, func(c *api.FoundCall) html.Node { return endedBy(c.ReleasedBy) }},
		{html.T("ui.call.src"), false, func(c *api.FoundCall) html.Node { return or(c.Src) }},
		{html.T("ui.call.dst"), false, func(c *api.FoundCall) html.Node { return or(c.Dst) }},
		{html.T("ui.call.nodes"), false, func(c *api.FoundCall) html.Node { return list(c.NodeIDs) }},
		{html.T("ui.call.codecs"), false, func(c *api.FoundCall) html.Node { return list(c.Codecs) }},
	}
	if q.showsTrunks() || slices.ContainsFunc(c.Calls, func(c api.FoundCall) bool { return c.TrunkIn != nil || c.TrunkOut != nil || c.TrunkHidden }) {
		columns = append(columns, column{html.T("ui.call.trunks"), false, func(c *api.FoundCall) html.Node { return or(new(q.trunksOf(&c.Whose))) }})
	}
	if slices.ContainsFunc(c.Calls, func(c api.FoundCall) bool { return len(marks(&c)) > 0 }) {
		columns = append(columns, column{html.T("ui.call.marks"), false, func(c *api.FoundCall) html.Node {
			return html.Each(marks(c), func(t html.Text) html.Node { return html.Group(html.Span(html.Class("badge"), t), data(" ")) })
		}})
	}
	class := func(c column) html.Part { return html.If(c.number, html.Class("number")) }
	return html.Div(html.Class("scroll"), html.Table(
		html.Aria("labelledby", "count"),
		html.THead(html.Tr(html.Each(columns, func(x column) html.Node { return html.Th(html.Scope("col"), class(x), x.title) }))),
		html.TBody(html.DataAttr("list", ""), html.Each(c.Calls, func(c api.FoundCall) html.Node {
			return html.Tr(html.DataAttr("row", c.CallUUID), html.Each(columns, func(x column) html.Node { return html.Td(class(x), x.cell(&c)) }))
		})),
	))
}

// choice chooses a call of a list, to compare it with another one.
func choice(several bool, c *api.FoundCall, at string) html.Node {
	if !several {
		return html.Group()
	}
	return html.Input(html.Type("checkbox"), html.Class("choice"), html.Name("call"), html.Value(c.CallUUID), html.Of("compare"), html.AriaLabel(html.T("ui.search.choose", at, deref(c.Caller), deref(c.Callee))))
}

// absent is a value that was not observed or not measured, never a zero.
func absent() html.Node { return html.Span(html.Title(html.T("ui.absent")), html.Data("–")) }

func known[T any](v *T, write func(T) string) html.Node {
	if v == nil {
		return absent()
	}
	return html.Data(write(*v))
}

func loss(q *request, t api.RTPTotals) string {
	if t.LossPercent == nil {
		return "–"
	}
	return q.format.Percent(*t.LossPercent)
}

func outcome(c *api.Call) html.Node {
	switch {
	case c.Outcome == nil:
		return absent()
	case *c.Outcome == "answered":
		return html.T("ui.outcome.answered")
	}
	return html.Span(errorCode(*c.Outcome), html.Data(*c.Outcome))
}

// errorCode colors a SIP status from 400 to 699, whatever its cause: SIP
// calls all of them errors (docs/design/ui-reference.md).
func errorCode(status string) html.Part {
	return html.If(isErrorCode(status), html.Class("error-code"))
}

func isErrorCode(status string) bool {
	n, err := strconv.Atoi(status)
	return err == nil && n >= 400 && n < 700
}

func endedBy(who *string) html.Node {
	if who != nil {
		switch *who {
		case "caller":
			return html.T("ui.ended_by.caller")
		case "callee":
			return html.T("ui.ended_by.callee")
		case "network":
			return html.T("ui.ended_by.network")
		}
	}
	return absent()
}

// legsMark says how many legs the whole call of a row has, and opens it.
func (q *request) legsMark(uuid string, legs int, more bool) html.Node {
	n := q.format.Number(int64(legs))
	if more {
		n += "+"
	}
	return html.A(html.Class("badge legs"), html.Href(q.to("/calls/{uuid}/whole", uuid)), html.Title(html.T("ui.call.legs.about")), html.T("ui.call.legs", n))
}

// marks say what is not usual about the row of a call.
func marks(c *api.FoundCall) (out []html.Text) {
	if c.Partial {
		out = append(out, html.T("ui.call.partial"))
	}
	if c.Detail == "expired" {
		out = append(out, html.T("ui.call.expired"))
	}
	if c.Rehydrated {
		out = append(out, html.T("ui.call.rehydrated"))
	}
	return out
}

// maxBars is how many steps a chart of counts has at most, unless even days
// are more.
const maxBars = 200

// counts shows how many calls there were in a range that is too long to
// search, whatever the query says, with a way into each period.
func (q *request) counts(text string, rng query.RangeText, from, to time.Time) html.Node {
	steps := search.CountSteps
	i := slices.IndexFunc(steps, func(d time.Duration) bool { return to.Sub(from)/d < maxBars })
	if i < 0 {
		i = len(steps) - 1
	}
	rng.Zone = q.zone()
	n, err := q.Counts(search.CountRequest{Type: storage.TypeMinute, Range: rng, Step: steps[i]})
	if err != nil {
		return q.why(new(q.refusal(err)))
	}
	from, to = n.Range.From, n.Range.To // in whole minutes
	var most uint64
	for _, p := range n.Points {
		most = max(most, p.Count)
	}
	const w, h = 1000, 100
	at := func(t time.Time) float64 { return w * t.Sub(from).Seconds() / to.Sub(from).Seconds() }
	column := q.format.Over(from, to)
	bars := []html.Part{html.AriaLabel(html.T("ui.search.counts.label", q.format.Number(int64(most))))}
	rows := html.Each(n.Points, func(p search.Count) html.Node {
		end := q.stepEnd(p.At, n.Step, to)
		height, width := h*float64(p.Count)/float64(max(most, 1)), max((at(end)-at(p.At))*0.8, 2)
		bars = append(bars, html.Rect(min(at(p.At), w-width), h-height, width, height,
			html.Tip(html.T("ui.search.counts.tip", q.format.Time(p.At), q.format.Number(int64(p.Count))))))
		return html.Tr(
			html.Td(html.Class("time"), html.A(html.Href(q.searched(text, p.At, end)), html.Data(column.Cell(p.At)))),
			html.Td(html.Class("number"), html.Data(q.format.Number(int64(p.Count)))),
		)
	})
	var notes []html.Part
	if n.Partial {
		notes = append(notes, notice("warning", "warning", html.P(html.T("ui.search.counts.partial", q.format.Time(n.CompleteFrom)))))
	}
	if n.OldestStored != nil {
		notes = append(notes, notice("", "about", html.P(html.T("ui.search.oldest", q.format.Time(*n.OldestStored)))))
	}
	return html.Div(
		html.Class("card"), html.ID("counts"), html.Header(html.H2(html.T("ui.search.counts", search.StepText(n.Step)))),
		html.Div(append(append([]html.Part{html.Class("body form"), html.P(html.Class("secondary"), html.T("ui.search.counts.all"))}, notes...),
			html.Div(html.Class("plot"),
				html.P(html.Class("caption"), html.T("ui.search.counts.most", q.format.Number(int64(most)))),
				html.Plot(w, h, bars...),
				html.P(html.Class("caption ends"), html.Span(html.Data(q.format.Time(from))), html.Span(html.Data(q.format.Time(to))))),
			html.Details(html.Open, html.Summary(html.T("ui.search.counts.table")), html.Table(
				html.THead(html.Tr(html.Th(html.Scope("col"), html.T("ui.call.start", column.Heading())), html.Th(html.Scope("col"), html.Class("number"), html.T("ui.search.counts.calls")))),
				html.TBody(rows),
			)),
		)...),
	)
}

// stepEnd is where the step that has a moment ends. Steps are counted from
// the start of each day of the person.
func (q *request) stepEnd(t time.Time, step time.Duration, last time.Time) time.Time {
	t = t.In(q.location())
	y, m, d := t.Date()
	end := time.Date(y, m, d+1, 0, 0, 0, 0, t.Location())
	if step < 24*time.Hour {
		begin := time.Date(y, m, d, 0, 0, 0, 0, t.Location())
		if x := begin.Add(t.Sub(begin).Truncate(step) + step); x.Before(end) {
			end = x
		}
	}
	if end.After(last) {
		return last
	}
	return end
}
