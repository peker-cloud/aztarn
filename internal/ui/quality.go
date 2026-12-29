// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/quality"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/ui/html"
	"github.com/peker-cloud/aztarn/internal/ui/panel"
)

// The quality views (006 R-18). Both are tables that work without the script:
// each value leads to the calls that it counts, as a search that can be
// changed.

const (
	// mapRange is the time of a view when nobody chooses one.
	mapRange = 24 * time.Hour
	// comparedWeeks are those that a view compares with by default.
	comparedWeeks = 4
	// maxColumns and mapCells bound what a browser has to draw.
	maxColumns = 400
	mapCells   = 8000
	dayEvery   = 8                // columns, so that the day of what is seen is seen too
	longest    = 1490 * query.Day // of a range, by day
)

var (
	mapParams   = []string{"metric", "by", "last", "from", "to", "step", "compare", "cursor"}
	trendParams = []string{quality.ByTrunk, quality.ByNode, quality.ByDestination, quality.ByTenant, "last", "from", "to", "step", "compare"}

	qualityRanges = []recentRange{
		{time.Hour, i18n.Key("ui.search.last.1h")},
		{6 * time.Hour, i18n.Key("ui.search.last.6h")},
		{12 * time.Hour, i18n.Key("ui.quality.last.12h")},
		{24 * time.Hour, i18n.Key("ui.search.last.24h")},
		{7 * query.Day, i18n.Key("ui.search.last.7d")},
		{30 * query.Day, i18n.Key("ui.quality.last.30d")},
	}

	stepNames = map[string]string{
		"1m": i18n.Key("ui.quality.step.1m"), "15m": i18n.Key("ui.quality.step.15m"), "30m": i18n.Key("ui.quality.step.30m"), "1h": i18n.Key("ui.quality.step.1h"), "1d": i18n.Key("ui.quality.step.1d"),
	}

	// shareNames say what a metric is a share of, or what it is measured in.
	shareNames = map[string]string{
		"ner": i18n.Key("ui.quality.of.attempts"), "asr": i18n.Key("ui.quality.of.attempts"), "ineffective": i18n.Key("ui.quality.of.attempts"),
		"ser": i18n.Key("ui.quality.of.ser"), "seer": i18n.Key("ui.quality.of.seer"), "attempts": i18n.Key("ui.quality.of.count"),
		"acd": i18n.Key("ui.quality.of.answered"), "srd_p95": i18n.Key("ui.quality.of.setup"),
		"one_way": i18n.Key("ui.quality.of.media"), "no_media": i18n.Key("ui.quality.of.media"),
		"loss": i18n.Key("ui.quality.of.packets"), "jitter_p95": i18n.Key("ui.quality.of.jitter"), "mos_p50": i18n.Key("ui.quality.of.mos"),
	}
)

// qualityAsked is what an address of the views says.
type qualityAsked struct {
	quality.Request
	metric string // of the map
	step   string
	weeks  string
}

// qualityAsked reads the address of a view that compares with some weeks
// before when nobody chooses.
func (q *request) qualityAsked(weeks, maxWeeks int) (*qualityAsked, error) {
	p := q.params
	a := &qualityAsked{metric: cmp.Or(p.Get("metric"), "ner"), step: p.Get("step"), weeks: cmp.Or(p.Get("compare"), strconv.Itoa(weeks))}
	a.Range = query.RangeText{From: p.Get("from"), To: p.Get("to"), Zone: q.zone()}
	if last := p.Get("last"); last != "" || a.Range.From == "" && a.Range.To == "" { // a form sends the other two as well
		a.Range = query.RangeText{Last: cmp.Or(last, query.LastText(mapRange)), Zone: q.zone()}
	}
	if a.step != "" {
		var err error
		if a.Step, err = quality.ParseStep(a.step); err != nil {
			return a, err
		}
	}
	n, err := strconv.Atoi(a.weeks)
	if err != nil || n < 0 || n > maxWeeks {
		return a, errcode.New(errcode.APIRequestInvalid, "compare is not 0–"+strconv.Itoa(maxWeeks))
	}
	a.Weeks = n
	// A step with too many columns is a longer one.
	if r, err := a.Range.Parse(q.s.o.Clock.Now(), mapRange); err == nil && a.Step > 0 {
		for _, s := range quality.Steps {
			if a.Step < s && r.To.Sub(r.From)/a.Step > maxColumns {
				a.Step = s
			}
		}
	}
	return a, nil
}

// with adds the time and the comparison to an address.
func (a *qualityAsked) with(to html.Address) html.Address {
	if r := a.Range; r.Last != "" {
		to = to.With("last", r.Last)
	} else {
		to = to.With("from", r.From).With("to", r.To)
	}
	if a.step != "" {
		to = to.With("step", a.step)
	}
	return to.With("compare", a.weeks)
}

func (q *request) mapAddress(a *qualityAsked, by string) html.Address {
	return a.with(q.to("/quality").With("metric", a.metric).With("by", by))
}

func (q *request) trendAddress(a *qualityAsked, by, name string) html.Address {
	to := q.to("/quality/trend")
	if by != "" {
		to = to.With(by, name)
	}
	return a.with(to)
}

func qualityPage(q *request) error {
	a, err := q.qualityAsked(comparedWeeks, quality.MaxWeeks)
	a.By = cmp.Or(q.params.Get("by"), quality.ByTrunk)
	if !q.params.Has("by") {
		a.By = q.usualGroups()
	}
	var v *quality.View
	if err == nil {
		a.Metrics, err = api.Metrics([]string{a.metric})
	}
	if err == nil && q.params.Get("cursor") != "" {
		err = api.OpenGroups(q.params.Get("cursor"), &a.Request)
	}
	if err == nil {
		a.Cells = mapCells
		v, err = q.Quality(a.Request)
	}
	body := []html.Part{q.qualityForm(a, q.to("/quality"), []int{0, 1, comparedWeeks}, chooseMetric(a.metric), hidden("by", a.By))}
	if err != nil {
		x := q.refusal(err)
		return q.show(x.Status, view{title: html.T("ui.quality.title"), body: append(body, html.Div(html.ID("why"), html.Role("alert"), q.why(&x)))})
	}
	if !q.hasTrunks() {
		define := html.Node(html.Group())
		if q.may(manageSettings) {
			define = html.Group(html.Data(" "), html.A(html.Href(q.to("/trunks")), html.T("ui.quality.define")))
		}
		body = append(body, notice("", "about", html.P(html.ID("no-trunks"), html.T("ui.quality.no_trunks"), define)))
	}
	return q.show(http.StatusOK, view{title: html.T("ui.quality.title"), body: append(append(body, q.partly(v)...), q.qualityMap(a, v)), script: "quality.js"})
}

// usualGroups are the trunks, or the nodes while there is none.
func (q *request) usualGroups() string {
	if q.hasTrunks() && quality.Divides(q.Who.Scope, quality.ByTrunk) || !quality.Divides(q.Who.Scope, quality.ByNode) {
		return quality.ByTrunk
	}
	return quality.ByNode
}

type division struct{ by, key string }

// dividedBy are what a view can be divided by for who looks at it. The
// tenants are there for who knows them all: to the people of one, nothing
// says that there are others.
func (q *request) dividedBy(l ...division) []division {
	if q.hasTenants() && q.SeesAllNames() {
		l = append(l, division{quality.ByTenant, i18n.Key("ui.tenants.title")})
	}
	return slices.DeleteFunc(l, func(x division) bool { return !quality.Divides(q.Who.Scope, x.by) })
}

// countedTwice says that a number can be over the calls there were.
func countedTwice(v *quality.View) html.Node {
	return html.P(html.If(!v.Twice, html.Hidden), html.Class("secondary"), html.ID("twice"), html.T("ui.quality.twice"))
}

func (q *request) partly(v *quality.View) []html.Part {
	if !v.Partial {
		return nil
	}
	return []html.Part{notice("warning", "warning", html.P(html.T("ui.quality.partial")))}
}

func chooseMetric(chosen string) html.Node {
	metrics := []html.Part{html.ID("metric"), html.Name("metric")}
	for i := range definitions.ViewMetrics {
		name := definitions.ViewMetrics[i].Name
		metrics = append(metrics, html.Option(html.Value(name), html.If(name == chosen, html.Selected), html.T(viewMetricNames[name])))
	}
	return html.Div(html.Class("field"), html.Label(html.For("metric"), html.T("ui.rules.metric")), html.Select(metrics...))
}

// kept sends some parameters of the address again.
func (q *request) kept(names ...string) html.Node {
	var list []html.Node
	for _, name := range names {
		if q.params.Has(name) {
			list = append(list, hidden(name, q.params.Get(name)))
		}
	}
	return html.Group(list...)
}

// qualityForm chooses the time that a view shows, and with how many weeks it
// compares. What the view adds goes first.
func (q *request) qualityForm(a *qualityAsked, to html.Address, compared []int, first ...html.Part) html.Node {
	parts := append([]html.Part{html.Class("line")}, first...)
	steps := []html.Part{html.ID("step"), html.Name("step"), html.Option(html.Value(""), html.T("ui.quality.step.auto"))}
	for _, d := range quality.Steps {
		s := quality.StepText(d)
		steps = append(steps, html.Option(html.Value(s), html.If(s == a.step, html.Selected), html.T(stepNames[s])))
	}
	weeks := []html.Part{html.ID("compare"), html.Name("compare")}
	for _, n := range compared {
		text := html.T("ui.quality.compare.weeks", n)
		switch n {
		case 0:
			text = html.T("ui.quality.compare.none")
		case 1:
			text = html.T("ui.quality.compare.week")
		}
		weeks = append(weeks, html.Option(html.Value(strconv.Itoa(n)), html.If(strconv.Itoa(n) == a.weeks, html.Selected), text))
	}
	from, end := a.Range.From, a.Range.To
	parts = append(parts,
		html.Div(html.Class("field"), html.Label(html.For("last"), html.T("ui.search.range")), lastOf(qualityRanges, a.Range, mapRange, longest)),
		q.momentField("from", html.T("ui.search.from"), from), q.momentField("to", html.T("ui.search.to"), end),
		html.Div(html.Class("field"), html.Label(html.For("step"), html.T("ui.quality.step")), html.Select(steps...)),
		html.Div(html.Class("field"), html.Label(html.For("compare"), html.T("ui.quality.compare")), html.Select(weeks...)),
		html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.quality.show")),
	)
	return html.Form(html.Class("card query"), html.ID("choose"), html.Method("get"), html.Action(to), html.Div(parts...),
		html.P(html.Class("caption"), html.T("ui.search.zone", cmp.Or(q.zone(), "UTC"))))
}

// groupName is how a trunk, node, destination or tenant is shown.
func groupName(by string, g quality.Group) html.Text {
	switch {
	case g.Name == quality.None && by == quality.ByTrunk:
		return html.T("ui.trunks.without")
	case g.Name == quality.None && by == quality.ByDestination:
		return html.T("ui.quality.without.destination")
	case g.Name == quality.None:
		return html.T("ui.quality.without.node")
	case g.Name == quality.Other && by != quality.ByNode:
		return html.T("ui.quality.other")
	}
	return html.Data(cmp.Or(g.Label, g.Name))
}

// inStep returns the time of a step until now, and whether its calls are
// stored.
func (q *request) inStep(v *quality.View, i int) (from, to time.Time, stored bool) {
	from, to = v.Bounds[i], v.Bounds[i+1]
	if now := q.s.o.Clock.Now().UTC().Truncate(time.Second); to.After(now) {
		to = now
	}
	return from, to, from.Before(to) && !v.Expired(from)
}

// metricValue writes a value of a view with its unit, and its sign when it
// crosses a threshold.
func (q *request) metricValue(metric int, x *quality.Value) html.Node {
	if x.Of == 0 {
		return html.Data("–")
	}
	m := &definitions.ViewMetrics[metric]
	text := html.Data(q.quantity(x.Value, m.Unit))
	if x.Crossed == nil {
		return text
	}
	return crossed(panel.CrossedAs(x.Crossed), text)
}

func (q *request) qualityMap(a *qualityAsked, v *quality.View) html.Node {
	f := q.format
	metric := definitions.ViewMetrics[a.Metrics[0]]
	byNames := q.dividedBy([]division{{quality.ByTrunk, i18n.Key("ui.trunks.title")}, {quality.ByDestination, i18n.Key("ui.quality.destinations")}, {quality.ByNode, i18n.Key("ui.nodes.title")}}...)
	head := html.Header(
		html.H2(html.ID("map-title"), html.T(viewMetricNames[metric.Name])),
		html.Div(html.Class("segmented"), html.Role("group"), html.AriaLabel(html.T("ui.quality.by")), html.Each(byNames, func(x division) html.Node {
			return html.A(html.Href(q.mapAddress(a, x.by)), html.If(x.by == v.By, html.Aria("current", "true")), html.T(x.key))
		})),
		html.If(v.By != quality.ByDestination, html.A(html.Class("button"), html.ID("concurrency"), html.Href(q.concurrencyAddress(a, v.By, "", "")), html.T("ui.concurrency.title"))),
	)
	about := []html.Part{html.Class("body form"), html.P(html.Class("secondary"), html.T(shareNames[metric.Name]), html.Data(" "), html.T("ui.quality.map.about", html.T(stepNames[quality.StepText(v.Step)]).In(q.loc)))}
	if v.Exceeds {
		exceeds := html.T("ui.quality.exceeds")
		if v.By == quality.ByTenant {
			exceeds = html.T("ui.quality.exceeds.tenants")
		}
		about = append(about, html.P(html.Class("secondary"), html.ID("exceeds"), exceeds))
	}
	about = append(about, countedTwice(v))
	if len(v.Groups) == 0 {
		return html.Div(html.Class("card"), head, html.Div(about...), html.P(html.Class("empty"), html.T("ui.quality.none")))
	}
	columns := []html.Part{html.Th(html.Scope("col"), html.Class("fixed"), html.Data(f.Over(v.Range.From, v.Range.To).Heading()))}
	for i := range len(v.Bounds) - 1 {
		at := v.Bounds[i]
		day := html.Node(html.Data("\u00a0"))
		if i%dayEvery == 0 || f.Day(at) != f.Day(v.Bounds[i-1]) {
			day = html.B(html.Data(f.Day(at)))
		}
		clock := f.Clock(at)
		if v.Step == query.Day {
			clock = ""
		}
		columns = append(columns, html.Th(html.Scope("col"), html.Class("number"), html.Title(html.Data(f.Time(at))), html.Span(html.Class("caption"), day), html.Data(clock)))
	}
	expired := false
	rows := make([]html.Part, len(v.Groups))
	for g := range v.Groups {
		name := v.Groups[g].Name
		calls, found := panel.CallsOf(q.Who.Scope, v.By, name)
		row := []html.Part{html.DataAttr("group", name), html.Th(html.Scope("row"), html.Class("fixed"), html.A(html.Href(q.trendAddress(a, v.By, name)), groupName(v.By, v.Groups[g])))}
		for i := range v.Cells[g] {
			from, to, stored := q.inStep(v, i)
			c := &v.Cells[g][i]
			expired = expired || c.Calls > 0 && v.Expired(from)
			var link *html.Address
			if found && stored {
				link = new(q.searched(calls, from, to))
			}
			row = append(row, q.mapCell(v, c, link, stored))
		}
		rows[g] = html.Tr(row...)
	}
	foot := []html.Part{html.Class("body form"), html.Ul(html.Class("key"), html.ID("map-key"),
		html.Li(html.B(html.Data("▲")), html.T("ui.crossed")),
		html.Li(html.B(html.T("ui.quality.few")), html.T("ui.quality.few.about", strconv.Itoa(q.InUse().Metric(a.Metrics[0], "").MinimumCalls))),
		html.If(v.Weeks > 0, html.Li(html.B(html.Data("∆")), html.T("ui.quality.delta.about", v.Weeks))),
		html.Li(html.B(html.Data("–")), html.T("ui.quality.unknown")),
		html.Li(html.B(html.T("ui.quality.no_data")), html.T("ui.quality.no_data.about")),
		html.Li(html.B(html.Data("◐")), html.T("ui.quality.part")),
	)}
	if expired {
		foot = append(foot, html.P(html.Class("secondary"), html.ID("expired"), html.T("ui.quality.expired", f.Time(v.CallsFrom))))
	}
	if v.Next != "" {
		foot = append(foot, html.P(html.A(html.Class("button"), html.ID("next"), html.Href(q.mapAddress(a, v.By).With("cursor", api.NextGroups(v))), html.T("ui.quality.next"))))
	}
	return html.Div(html.Class("card"), head, html.Div(about...),
		html.Div(html.Class("scroll map"), html.Role("region"), html.Reached(), html.Aria("labelledby", "map-title"), html.Table(
			html.ID("map"), html.Aria("labelledby", "map-title"), html.THead(html.Tr(columns...)), html.TBody(rows...),
		)), html.Div(foot...))
}

// difference writes how much a value moved. That of two percentages is in
// points: 80 % is 10 points less than 90 %, and 11 % less.
func (q *request) difference(d float64, unit string) html.Node {
	sign := "+"
	switch {
	case d < 0:
		sign, d = "−", -d
	case d == 0:
		sign = "±"
	}
	if unit == definitions.UnitPercent {
		return html.T("ui.quality.points", sign+q.format.Decimal(d, 1))
	}
	return html.Data(sign + q.quantity(d, unit))
}

// mapCell has the value, what it is a share of, and the weeks before.
func (q *request) mapCell(v *quality.View, c *quality.Cell, link *html.Address, stored bool) html.Node {
	f := q.format
	caption := func(p ...html.Part) html.Node { return html.Span(append([]html.Part{html.Class("caption")}, p...)...) }
	if c.Observed == quality.ObservedNone {
		return html.Td(html.Class("number"), caption(html.T("ui.quality.no_data")))
	}
	x := &c.Values[0]
	value := q.metricValue(v.Metrics[0], x)
	if link != nil && c.Calls > 0 {
		value = html.A(html.Href(*link), value)
	}
	of := []html.Part{html.Data(f.Number(x.Of))}
	switch {
	case c.Calls == 0:
		of = []html.Part{html.T("ui.quality.no_calls")}
	case x.Few:
		of = append(of, html.Data(" · "), html.T("ui.quality.few"))
	}
	if c.Observed == quality.ObservedPart {
		of = append(of, html.Data(" ◐"), html.Span(html.Class("unseen"), html.T("ui.quality.part")))
	}
	if !stored && c.Calls > 0 {
		of = append(of, html.Data(" · "), html.T("ui.quality.expired.cell"))
	}
	parts := []html.Part{html.Class("number"), html.DataAttr("calls", strconv.FormatInt(c.Calls, 10)), value, caption(of...)}
	if b := x.Base; b != nil && b.Of > 0 {
		unit := definitions.ViewMetrics[v.Metrics[0]].Unit
		if x.Of > 0 {
			parts = append(parts, caption(html.Data("∆ "), q.difference(x.Value-b.Value, unit)))
		}
		parts = append(parts, caption(html.T("ui.quality.base", q.quantity(b.Value, unit), b.Weeks)))
	}
	return html.Td(parts...)
}

// trendPage shows every metric of one trunk, node, destination or tenant, or of all
// the calls.
func trendPage(q *request) error {
	a, err := q.qualityAsked(comparedWeeks, quality.MaxWeeks)
	name := ""
	for _, by := range trendParams[:4] {
		if !q.params.Has(by) {
			continue
		}
		if name = q.params.Get(by); err == nil && (a.By != "" || name == "") {
			err = errcode.New(errcode.APIRequestInvalid, "it needs one trunk, node, destination or tenant, or none")
		}
		a.By = by
	}
	one := []string{name}
	filter := func(r *quality.Request, by string) {
		switch by {
		case quality.ByTrunk:
			r.Trunks = one
		case quality.ByNode:
			r.Nodes = one
		case quality.ByDestination:
			r.Destinations = one
		case quality.ByTenant:
			r.Tenants = one
		}
	}
	by := a.By
	a.ByMinute = time.Hour
	a.Metrics, _ = api.Metrics(nil)
	filter(&a.Request, by)
	a.Request.By = ""
	var v, whole *quality.View
	var all *quality.Values
	if err == nil {
		v, err = q.Quality(a.Request)
	}
	if err == nil {
		r := quality.Request{Range: query.RangeText{From: v.Range.From.Format(time.RFC3339Nano), To: v.Range.To.Format(time.RFC3339Nano)}}
		filter(&r, by)
		whole, all, err = q.QualityBreakdown(r)
	}
	body := []html.Part{q.qualityForm(a, q.to("/quality/trend"), []int{0, 1, comparedWeeks}, q.kept(trendParams[:4]...))}
	if err != nil {
		x := q.refusal(err)
		return q.show(x.Status, view{title: html.T("ui.quality.trend"), body: append(body, html.Div(html.ID("why"), html.Role("alert"), q.why(&x)))})
	}
	g := quality.Group{Name: name}
	switch by {
	case quality.ByTrunk:
		g.Label = q.trunkName(name)
	case quality.ByTenant:
		if q.SeesTenant(name) {
			g.Label = q.tenantName(name)
		}
	}
	title := html.T("ui.quality.all")
	if by != "" {
		title = groupName(by, g)
	}
	t := &trend{q: q, v: v, all: all, by: by, name: name}
	t.calls, t.found = panel.CallsOf(q.Who.Scope, by, name)
	from, to := whole.Range.From, whole.Range.To
	if now := q.s.o.Clock.Now().UTC().Truncate(time.Second); to.After(now) {
		to = now
	}
	t.from, t.to = from, to
	body = append(body, q.partly(v)...)
	body = append(body,
		html.Div(html.Class("card"), html.Header(
			html.H2(html.ID("trend-title"), title), html.A(html.Class("button"), html.Href(q.mapAddress(a, cmp.Or(by, q.usualGroups()))), html.T("ui.quality.map")),
			html.If(by != quality.ByDestination, html.A(html.Class("button"), html.ID("concurrency"), html.Href(q.concurrencyAddress(a, "", by, name)), html.T("ui.concurrency.title"))),
			html.If(t.found, html.A(html.Class("button"), html.ID("calls"), html.Href(q.searched(t.calls, from, to)), html.T("ui.quality.calls", q.format.Number(max(all.Counts[quality.Calls], 0))))),
		), html.Div(html.Class("body form"), html.P(html.Class("secondary"), html.T("ui.quality.trend.about", q.format.Time(from), q.format.Time(to), html.T(stepNames[quality.StepText(v.Step)]).In(q.loc))), countedTwice(whole), t.key())),
		t.charts(), t.table(), t.breakdown(),
	)
	return q.show(http.StatusOK, view{title: html.T("ui.quality.trend"), body: body, script: "quality.js"})
}

type trend struct {
	q        *request
	v        *quality.View
	all      *quality.Values // of the whole range
	by, name string
	calls    string // the search
	found    bool
	from, to time.Time
}

func (t *trend) trunk() string {
	if t.by == quality.ByTrunk {
		return t.name
	}
	return ""
}

func (t *trend) key() html.Node {
	swatch := func(class string) html.Node { return html.Span(html.Class("swatch " + class)) }
	return html.Ul(html.Class("key"),
		html.Li(swatch("value"), html.T("ui.quality.key.value")),
		html.If(t.v.Weeks > 0, html.Li(swatch("week"), html.T("ui.quality.base.about", t.v.Weeks))),
		html.Li(swatch("limit"), html.T("ui.quality.key.limit")),
		html.Li(swatch("unobserved"), html.T("ui.quality.no_data.about")),
	)
}

// Sizes of a chart, in its units: a step is one wide.
const trendHeight = 100.0

func (t *trend) charts() html.Node {
	return html.Div(html.Class("charts"), html.ID("charts"), html.Each(t.v.Metrics, t.chart))
}

func (t *trend) chart(metric int) html.Node {
	q, m := t.q, &definitions.ViewMetrics[metric]
	at := slices.Index(t.v.Metrics, metric)
	cells := t.v.Cells[0]
	limits := q.InUse().Metric(metric, t.trunk())
	low, high := t.scale(at, m, limits)
	y := func(v float64) float64 {
		return math.Round((trendHeight-(min(max(v, low), high)-low)/(high-low)*(trendHeight-4)-2)*100) / 100
	}
	parts := []html.Part{html.AriaLabel(html.T("ui.quality.chart", html.T(viewMetricNames[m.Name]).In(q.loc)))}
	parts = append(parts, unobserved(len(cells), func(i int) bool { return cells[i].Observed == quality.ObservedNone })...)
	for _, l := range []definitions.Threshold{limits.Warning, limits.Critical} {
		if l.Value != nil && *l.Value >= low && *l.Value <= high {
			parts = append(parts, html.Trace([][2]float64{{0, y(*l.Value)}, {float64(len(cells)), y(*l.Value)}}, html.Class("limit")))
		}
	}
	line := func(class string, get func(*quality.Value) (float64, bool)) {
		for _, points := range stepped(len(cells), func(i int) (float64, bool) {
			if cells[i].Values == nil {
				return 0, false
			}
			v, ok := get(&cells[i].Values[at])
			return y(v), ok
		}) {
			parts = append(parts, html.Trace(points, html.Class(class)))
		}
	}
	line("week", func(x *quality.Value) (float64, bool) {
		if x.Base == nil || x.Base.Of == 0 {
			return 0, false
		}
		return x.Base.Value, true
	})
	line("value", func(x *quality.Value) (float64, bool) { return x.Value, x.Of > 0 || m.Name == "attempts" })
	whole := quality.Evaluate(q.InUse(), metric, t.trunk(), t.all)
	return html.Section(html.Class("card chart"), html.DataAttr("metric", m.Name), html.Aria("labelledby", "chart-"+m.Name),
		html.H3(html.ID("chart-"+m.Name), html.T(viewMetricNames[m.Name])),
		html.P(html.Class("whole"), html.B(q.metricValue(metric, &whole)), html.Data(" "), html.Span(html.Class("caption"), html.T(shareNames[m.Name]))),
		html.Div(html.Class("plot trend"), html.P(html.Class("caption"), html.Data(q.quantity(high, m.Unit))), html.Plot(float64(len(cells)), trendHeight, parts...),
			html.P(html.Class("caption"), html.Data(q.quantity(low, m.Unit)))),
	)
}

// unobserved marks the steps of a chart without data.
func unobserved(steps int, without func(i int) bool) (parts []html.Part) {
	for i := range steps {
		if without(i) {
			parts = append(parts, html.Rect(float64(i), 0, 1, trendHeight, html.Class("unobserved")))
		}
	}
	return parts
}

// stepped returns the lines of a value. It belongs to its whole step, and
// where there is none the line has a gap.
func stepped(steps int, get func(i int) (y float64, ok bool)) (lines [][][2]float64) {
	open := false
	for i := range steps {
		y, ok := get(i)
		if ok && !open {
			lines = append(lines, nil)
		}
		if open = ok; ok {
			last := &lines[len(lines)-1]
			*last = append(*last, [2]float64{float64(i), y}, [2]float64{float64(i + 1), y})
		}
	}
	return lines
}

// scale returns the values between which a chart is drawn. It always has the
// thresholds, so that the distance to them can be seen.
func (t *trend) scale(at int, m *definitions.Metric, l definitions.Thresholds) (low, high float64) {
	switch {
	case m.Name == "mos_p50":
		return 1, 5
	case m.Unit == definitions.UnitPercent && m.Under:
		return 0, 100
	}
	for i := range t.v.Cells[0] {
		if c := &t.v.Cells[0][i]; c.Values != nil {
			x := &c.Values[at]
			if high = max(high, x.Value); x.Base != nil {
				high = max(high, x.Base.Value)
			}
		}
	}
	for _, x := range []definitions.Threshold{l.Warning, l.Critical} {
		if x.Value != nil {
			high = max(high, *x.Value)
		}
	}
	return 0, roundUp(high)
}

// roundUp returns the next one of 1, 2, 5, 10, 20…
func roundUp(v float64) float64 {
	if v <= 0 {
		return 1
	}
	unit := math.Pow(10, math.Floor(math.Log10(v)))
	for _, n := range []float64{1, 2, 5} {
		if v <= n*unit {
			return n * unit
		}
	}
	return 10 * unit
}

func (t *trend) table() html.Node {
	q, f := t.q, t.q.format
	times := f.Over(t.v.Range.From, t.v.Range.To)
	head := []html.Part{html.Th(html.Scope("col"), html.Class("fixed"), html.T("ui.call.start", times.Heading())), colNumber(html.T("ui.search.counts.calls"))}
	for _, m := range t.v.Metrics {
		head = append(head, colNumber(html.T(viewMetricNames[definitions.ViewMetrics[m].Name])))
	}
	rows := make([]html.Part, len(t.v.Cells[0]))
	for i := range rows {
		c := &t.v.Cells[0][i]
		from, to, stored := q.inStep(t.v, i)
		calls := html.Node(html.Data(f.Number(c.Calls)))
		switch {
		case c.Observed == quality.ObservedNone:
			calls = html.T("ui.quality.no_data")
		case t.found && stored && c.Calls > 0:
			calls = html.A(html.Href(q.searched(t.calls, from, to)), calls)
		case !stored && c.Calls > 0:
			calls = html.Group(calls, html.Data(" "), html.Span(html.Class("caption"), html.T("ui.quality.expired.cell")))
		}
		row := []html.Part{html.DataAttr("calls", strconv.FormatInt(c.Calls, 10)), html.Th(html.Scope("row"), html.Class("fixed time"), html.Data(times.Cell(from))), html.Td(html.Class("number"), calls)}
		for j := range t.v.Metrics {
			if c.Values == nil {
				row = append(row, html.Td())
				continue
			}
			x := &c.Values[j]
			cell := []html.Part{html.Class("number"), q.metricValue(t.v.Metrics[j], x)}
			if x.Few {
				cell = append(cell, html.Data(" "), html.Span(html.Class("caption"), html.T("ui.quality.few")))
			}
			row = append(row, html.Td(cell...))
		}
		rows[i] = html.Tr(row...)
	}
	return html.Div(html.Class("card"), html.Details(html.ID("steps"), html.Class("body"), html.Summary(html.T("ui.quality.table")),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.AriaLabel(html.T("ui.quality.table")), html.Table(html.ID("trend"), html.THead(html.Tr(head...)), html.TBody(rows...)))))
}

// more is the search with one more condition.
func (t *trend) more(condition string) (html.Address, bool) {
	return t.q.searched(strings.TrimSpace(t.calls+" "+condition), t.from, t.to), t.found && !t.v.Expired(t.from)
}

func (t *trend) count(n int64, condition string) html.Node {
	text := html.Data(t.q.format.Number(n))
	if to, ok := t.more(condition); ok && condition != "" && n > 0 {
		return html.Td(html.Class("number"), html.A(html.Href(to), text))
	}
	return html.Td(html.Class("number"), text)
}

// breakdown says which failures and findings there were, and how long the
// calls took to be answered.
func (t *trend) breakdown() html.Node {
	card := func(id string, title, about html.Text, head []html.Part, rows []html.Part) html.Node {
		var list html.Node = html.P(html.Class("empty"), html.T("ui.quality.breakdown.none"))
		if len(rows) > 0 {
			list = html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", id+"-title"), html.Table(html.ID(id), html.Aria("labelledby", id+"-title"), html.THead(html.Tr(head...)), html.TBody(rows...)))
		}
		return html.Div(html.Class("card"), html.Header(html.H2(html.ID(id+"-title"), title)), html.P(html.Class("body secondary"), about), list)
	}
	calls := colNumber(html.T("ui.search.counts.calls"))
	var codes, found []html.Part
	list := slices.Clone(t.all.Codes)
	slices.SortStableFunc(list, func(a, b quality.Code) int { return cmp.Compare(a.Status, b.Status) })
	for _, c := range list {
		if c.N <= 0 {
			continue
		}
		name, condition := html.Node(html.T("ui.quality.code.none")), "code:none"
		if c.Status > 0 {
			code := strconv.Itoa(c.Status)
			class := "number"
			if c.Status >= 400 {
				class = "number error-code"
			}
			name, condition = html.Span(html.Class(class), html.Data(code)), "code:"+code
		}
		codes = append(codes, html.Tr(html.DataAttr("code", strconv.Itoa(c.Status)), html.Td(name), t.count(c.N, condition)))
	}
	for _, x := range t.all.Findings {
		if x.N <= 0 {
			continue
		}
		state := html.Node(html.Group())
		if x.Suppressed {
			state = html.T("ui.quality.suppressed")
		}
		found = append(found, html.Tr(html.DataAttr("finding", x.Rule), html.Td(ruleName(x.Rule)), html.Td(severityName(x.Severity.String())), html.Td(state), t.count(x.N, query.Compose("finding", query.OpEqual, x.Rule))))
	}
	return html.Div(html.Class("sides"),
		card("codes", html.T("ui.quality.codes"), html.T("ui.quality.codes.about"), []html.Part{col(html.T("ui.quality.code")), calls}, codes),
		card("found", html.T("ui.quality.findings"), html.T("ui.quality.findings.about"), []html.Part{col(html.T("ui.quality.rule")), col(html.T("ui.quality.severity")), html.Td(), calls}, found),
		card("setup", html.T("ui.quality.setup"), html.T("ui.quality.setup.about"), []html.Part{col(html.T("ui.quality.setup.time")), colNumber(html.T("ui.quality.setup.answered")), colNumber(html.T("ui.quality.setup.failed")), html.Td()}, t.setup()),
	)
}

func (t *trend) setup() (rows []html.Part) {
	counts := map[int][2]int64{}
	most := int64(1)
	for i, d := range []quality.Distribution{t.all.Setup, t.all.Failed} {
		for _, b := range d {
			x := counts[b.At]
			x[i] = max(b.N, 0)
			counts[b.At] = x
			most = max(most, x[0]+x[1])
		}
	}
	f := t.q.format
	seconds := func(ms float64) string { return f.Decimal(ms/1000, 2) }
	for at := range quality.SetupScale.Len() {
		x, ok := counts[at]
		if !ok || x == [2]int64{} {
			continue
		}
		from, to := quality.SetupScale.Range(at)
		from, to = math.Ceil(from), math.Ceil(to) // what is measured has whole milliseconds
		condition := "srd:>=" + strconv.FormatFloat(from/1000, 'f', -1, 64) + " srd:<" + strconv.FormatFloat(to/1000, 'f', -1, 64)
		switch at {
		case 0:
			condition = "srd:<" + strconv.FormatFloat(to/1000, 'f', -1, 64)
		case quality.SetupScale.Len() - 1:
			condition = "srd:>=" + strconv.FormatFloat(from/1000, 'f', -1, 64)
		}
		w := func(n int64) float64 { return 100 * float64(n) / float64(most) }
		rows = append(rows, html.Tr(html.Td(html.Class("number"), html.Data(seconds(from)+"–"+seconds(to))), t.count(x[0], condition+" code:200..299"), html.Td(html.Class("number"), html.Data(f.Number(x[1]))),
			html.Td(html.Class("wide"), html.Div(html.Class("bars"), html.Plot(100, 1, html.AriaLabel(html.T("ui.quality.setup")), html.Rect(0, 0, 0, 1), html.Rect(0, 0, w(x[0]), 1), html.Rect(w(x[0]), 0, w(x[1]), 1, html.Class("failed")))))))
	}
	return rows
}
