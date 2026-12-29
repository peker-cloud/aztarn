// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"errors"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peker-cloud/aztarn/internal/alerts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The form of an alert rule. It has the fields that its type takes, so it
// works without a script, and every value that can be left empty says what is
// used then (009 FR-003, FR-014, FR-030).

var (
	// alertLists are the fields that can have several values.
	alertLists = append([]string{"tenant", "trunk", "node", "group", "leave_out", "destination"}, daysOf("day")...)
	// alertFields are all of them.
	alertFields = slices.Concat([]string{
		"version", "id", "type", "template", "name", "enabled", "note", "metric", "percentile", "direction", "codes", "share", "finding", "at_least", "weeks", "minimum_weeks", "usual", "attempts",
		"limit", "by", "query", "window", "hold", "recover", "warning", "critical", "severity", "calls", "reminder", "last",
	}, alertLists, daysOf("from"), daysOf("to"), daysOf("zone"))
)

// daysOf names a field of each part of a schedule.
func daysOf(field string) (out []string) {
	for i := range definitions.MaxAlertSchedule {
		out = append(out, field+strconv.Itoa(i))
	}
	return out
}

var dayNames = map[string]string{
	"mon": i18n.Key("ui.alerts.day.mon"), "tue": i18n.Key("ui.alerts.day.tue"), "wed": i18n.Key("ui.alerts.day.wed"), "thu": i18n.Key("ui.alerts.day.thu"),
	"fri": i18n.Key("ui.alerts.day.fri"), "sat": i18n.Key("ui.alerts.day.sat"), "sun": i18n.Key("ui.alerts.day.sun"),
}

var weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// A rule is in seconds, and a form in the unit that people use.
const (
	perMinute = 60
	perHour   = 3600
	perDay    = 86_400
)

// limitUnit is how a form writes the limit of a type.
func limitUnit(t *definitions.AlertType) (scale float64, unit string) {
	switch t.Limit {
	case "after":
		return perMinute, i18n.Key("ui.alerts.unit.minutes")
	case "within":
		return perDay, i18n.Key("ui.alerts.unit.days")
	}
	return 1, map[string]string{definitions.UnitPercent: i18n.Key("ui.alerts.unit.percent"), definitions.UnitMilliseconds: i18n.Key("ui.alerts.unit.ms")}[t.Unit]
}

// formOf writes a rule as its form has it.
func formOf(r *definitions.AlertRule) url.Values {
	v, p := url.Values{}, &r.Parameters
	set := func(name, value string) {
		if value != "" {
			v.Set(name, value)
		}
	}
	whole := func(name string, n int) {
		if n != 0 {
			v.Set(name, strconv.Itoa(n))
		}
	}
	real := func(name string, x *float64, scale float64) {
		if x != nil {
			v.Set(name, number(*x/scale))
		}
	}
	span := func(name string, n *int, scale float64) {
		if n != nil {
			v.Set(name, number(float64(*n)/scale))
		}
	}
	flag := func(name string, on bool) {
		if on {
			v.Set(name, "1")
		}
	}
	set("name", r.Name)
	set("note", r.Note)
	flag("enabled", r.Enabled)
	set("metric", p.Metric)
	whole("percentile", p.Percentile)
	set("direction", p.Direction)
	set("codes", strings.Join(p.Codes, " "))
	flag("share", p.Share)
	set("finding", p.Finding)
	set("at_least", p.AtLeast)
	whole("weeks", p.Weeks)
	whole("minimum_weeks", p.MinimumWeeks)
	whole("usual", p.Usual)
	whole("attempts", p.Attempts)
	if t := definitions.TypeOf(r.Type); t != nil && t.Limit != "" {
		scale, _ := limitUnit(t)
		real("limit", *limitField(p, t.Limit), scale)
	}
	set("by", r.By)
	v["tenant"], v["trunk"], v["node"], v["group"], v["leave_out"], v["destination"] = r.Limits.Tenants, r.Limits.Trunks, r.Limits.Nodes, r.Limits.Destinations, p.LeaveOut, r.Destinations
	set("query", r.Limits.Query)
	if r.Window != 0 {
		span("window", &r.Window, perMinute)
	}
	span("hold", r.For, perMinute)
	span("recover", r.RecoverAfter, perMinute)
	real("warning", r.Warning, 1)
	real("critical", r.Critical, 1)
	set("severity", r.Severity)
	whole("calls", r.MinimumCalls)
	if r.Reminder != 0 {
		span("reminder", &r.Reminder, perHour)
	}
	for i, s := range r.Schedule {
		n := strconv.Itoa(i)
		v["day"+n] = s.Days
		set("from"+n, s.From)
		set("to"+n, s.To)
		set("zone"+n, s.Zone)
	}
	return v
}

func limitField(p *definitions.AlertParameters, name string) **float64 {
	switch name {
	case "after":
		return &p.After
	case "above":
		return &p.Above
	case "below":
		return &p.Below
	}
	return &p.Within
}

// readAlertRule reads the form. What is not a number is wrong already here.
func (q *request) readAlertRule() (*definitions.AlertRule, definitions.Errors) {
	f, wrong := q.form, definitions.Errors(nil)
	get := func(name string) string { return strings.TrimSpace(f.Get(name)) }
	real := func(name string, scale float64) *float64 {
		s := get(name)
		if s == "" {
			return nil
		}
		x, ok := numberOf(s)
		if !ok || math.IsInf(x, 0) || math.IsNaN(x) {
			wrong = append(wrong, definitions.Error{Path: name, Key: i18n.Key("definitions.error.number")})
			return nil
		}
		return new(x * scale)
	}
	whole := func(name string, scale float64) *int {
		x := real(name, scale)
		if x == nil {
			return nil
		}
		if n := math.Round(*x); math.Abs(n) < 1e9 && (scale != 1 || n == *x) {
			return new(int(n))
		}
		wrong = append(wrong, definitions.Error{Path: name, Key: i18n.Key("definitions.error.number")})
		return nil
	}
	some := func(n *int) int {
		if n == nil {
			return 0
		}
		return *n
	}
	r := &definitions.AlertRule{ID: get("id"), Type: get("type"), Template: get("template"), Name: get("name"), Enabled: f.Has("enabled"), Note: strings.ReplaceAll(strings.TrimSpace(f.Get("note")), "\r\n", "\n")}
	t := definitions.TypeOf(r.Type)
	if t == nil {
		return r, append(wrong, definitions.Error{Path: "type", Key: i18n.Key("definitions.error.alert_type")})
	}
	p := &r.Parameters
	p.Metric, p.Direction, p.Finding, p.AtLeast, p.LeaveOut = get("metric"), get("direction"), get("finding"), get("at_least"), f["leave_out"]
	p.Percentile, p.Weeks, p.MinimumWeeks, p.Usual, p.Attempts = some(whole("percentile", 1)), some(whole("weeks", 1)), some(whole("minimum_weeks", 1)), some(whole("usual", 1)), some(whole("attempts", 1))
	p.Codes = strings.FieldsFunc(f.Get("codes"), func(r rune) bool { return r == ' ' || r == ',' || r == ';' || r == '\n' || r == '\r' || r == '\t' })
	p.Share = f.Has("share")
	if t.Limit != "" {
		scale, _ := limitUnit(t)
		*limitField(p, t.Limit) = real("limit", scale)
	}
	r.By, r.Severity = get("by"), get("severity")
	r.Limits = definitions.AlertLimits{Tenants: f["tenant"], Trunks: f["trunk"], Nodes: f["node"], Destinations: f["group"], Query: get("query")}
	r.Window, r.For, r.RecoverAfter = some(whole("window", perMinute)), whole("hold", perMinute), whole("recover", perMinute)
	r.Warning, r.Critical, r.MinimumCalls, r.Reminder = real("warning", 1), real("critical", 1), some(whole("calls", 1)), some(whole("reminder", perHour))
	r.Destinations = f["destination"]
	for i := range definitions.MaxAlertSchedule {
		n := strconv.Itoa(i)
		s := definitions.AlertSchedule{Days: f["day"+n], From: get("from" + n), To: get("to" + n), Zone: get("zone" + n)}
		if len(s.Days) > 0 || s.From != "" || s.To != "" { // the zone comes filled in
			r.Schedule = append(r.Schedule, s)
		}
	}
	// A value that this kind of measurement does not use was left from another
	// one, because without a script the form shows them all.
	if m, ok := r.Measured(); ok {
		if !m.Percentile {
			p.Percentile = 0
		}
		if t.Compares() && p.Metric != definitions.AlertCodes {
			p.Codes, p.Share = nil, false
		}
		if !r.NeedsCalls() {
			r.MinimumCalls = 0
		}
	}
	return r, wrong
}

var (
	alertPath = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`^(?:parameters\.|limits\.)?([a-z_]+)(?:\[(\d+)\](?:\.([a-z]+))?)?`)
	})
	alertPlaces = map[string]string{
		"limits.tenants": "tenant", "limits.trunks": "trunk", "limits.nodes": "node", "limits.destinations": "group", "destinations": "destination", "for": "hold", "recover_after": "recover", "minimum_calls": "calls",
		"parameters.after": "limit", "parameters.above": "limit", "parameters.below": "limit", "parameters.within": "limit",
	}
)

// inAlertForm says where in the form each error of a rule is.
func inAlertForm(err error) error {
	list, ok := errors.AsType[definitions.Errors](err)
	if !ok {
		return err
	}
	out := slices.Clone(list)
	for i := range out {
		m := alertPath().FindStringSubmatch(out[i].Path)
		if m == nil {
			continue
		}
		base, _, _ := strings.Cut(out[i].Path, "[")
		name := cmp.Or(alertPlaces[base], m[1])
		if base == "schedule" && m[3] != "" {
			name = strings.TrimSuffix(m[3], "s") + m[2]
		}
		out[i].Path = name
	}
	return out.Err()
}

// rulePreview is what a rule would have done.
type rulePreview struct {
	*alerts.Preview
	span query.Range
}

// previewRanges are the times over which a rule can be tried.
var previewRanges = []option{{"24h", html.T(i18n.Key("ui.search.last.24h"))}, {"7d", html.T(i18n.Key("ui.search.last.7d"))}, {"30d", html.T(i18n.Key("ui.quality.last.30d"))}}

func rangeOfPreview(last string) query.RangeText { return query.RangeText{Last: cmp.Or(last, "7d")} }

// alertForm writes the fields of a rule.
type alertForm struct {
	q         *request
	r         *definitions.AlertRule
	t         *definitions.AlertType
	have, was url.Values // what it shows, and what is saved
	sent      *typed
}

// about is what a field says below it: what it is for, and what is used when
// it is empty.
func (x *alertForm) field(id string, label, about html.Text, control html.Node, saved string) html.Node {
	return x.q.inputField(id, label, control, about, saved, x.sent)
}

func (x *alertForm) number(id string, label, about html.Text) html.Node {
	return x.field(id, label, about, html.Input(html.ID(id), html.Name(id), html.Type("text"), html.InputMode("decimal"), html.AutoComplete("off"), html.Value(x.have.Get(id)), html.Aria("describedby", id+"-about"), x.sent.wrong(id)), x.was.Get(id))
}

func (x *alertForm) choose(id string, label, about html.Text, list []option) html.Node {
	saved := x.was.Get(id)
	for _, o := range list {
		if o.value == saved && saved != "" {
			saved = o.text.In(x.q.loc)
		}
	}
	return x.field(id, label, about, options(id, x.have.Get(id), list, x.sent.wrong(id)), saved)
}

func (x *alertForm) check(id string, label html.Text) html.Node {
	return html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.ID(id), html.Name(id), html.Value("1"), html.If(x.have.Has(id), html.Checked)), label)
}

func (x *alertForm) takes(param string) bool { return slices.Contains(x.t.Params, param) }

func section(id string, title html.Text, about html.Part, parts ...html.Part) html.Node {
	return html.FieldSet(append([]html.Part{html.ID(id), html.Class("form"), html.Legend(title), about}, parts...)...)
}

func secondary(t html.Text) html.Node { return html.P(html.Class("secondary"), t) }

// measured are the fields of what the rule looks at.
func (x *alertForm) measured() html.Node {
	q, t := x.q, x.q.alertTexts()
	line := []html.Part{html.Class("line top")}
	add := func(n html.Node) { line = append(line, n) }
	if x.takes("metric") {
		list := []option{}
		for _, v := range definitions.AlertValues {
			list = append(list, option{v.Name, html.Data(t.Name(v.Name))})
		}
		if x.t.Compares() {
			list = append(list, option{definitions.AlertAttempts, html.Data(t.Name(definitions.AlertAttempts))}, option{definitions.AlertCodes, html.Data(t.Name(definitions.AlertCodes))})
		}
		add(x.choose("metric", html.T("ui.alerts.form.metric"), html.T("ui.alerts.form.metric.about"), list))
	}
	if x.takes("percentile") {
		add(x.number("percentile", html.T("ui.alerts.form.percentile"), html.T("ui.alerts.form.percentile.about", "95")))
	}
	if x.takes("direction") {
		about := html.T("ui.alerts.form.direction.about")
		if x.t.Compares() {
			about = html.T("ui.alerts.form.direction.change")
		}
		add(x.choose("direction", html.T("ui.alerts.form.direction"), about, []option{{definitions.AlertAbove, html.T("ui.alerts.form.above")}, {definitions.AlertBelow, html.T("ui.alerts.form.below")}}))
	}
	if x.takes("codes") {
		about := html.T("ui.alerts.form.codes.about")
		if x.t.Compares() {
			about = html.T("ui.alerts.form.codes.change")
		}
		add(x.field("codes", html.T("ui.alerts.form.codes"), about, html.Input(html.ID("codes"), html.Name("codes"), html.Type("text"), html.AutoComplete("off"), html.Value(x.have.Get("codes")), html.Aria("describedby", "codes-about"), x.sent.wrong("codes")), x.was.Get("codes")))
	}
	if x.takes("finding") {
		add(x.choose("finding", html.T("ui.finding.rule"), html.T("ui.alerts.form.finding.about"), append([]option{{"", html.T("ui.findings.rule.any")}}, ruleOptions()...)))
		add(x.choose("at_least", html.T("ui.alerts.form.at_least"), html.T("ui.alerts.form.at_least.about"), append([]option{{"", html.T("ui.findings.severity.any")}}, severityOptions()...)))
	}
	if x.takes("weeks") {
		add(x.number("weeks", html.T("ui.alerts.form.weeks"), html.T("ui.alerts.form.weeks.about", "4")))
		add(x.number("minimum_weeks", html.T("ui.alerts.form.minimum_weeks"), html.T("ui.alerts.form.minimum_weeks.about", "2")))
	}
	if x.takes("usual") {
		add(x.number("usual", html.T("ui.alerts.form.usual"), html.T("ui.alerts.form.usual.about", strconv.Itoa((&definitions.AlertParameters{}).UsualInUse()))))
	}
	if x.takes("attempts") {
		add(x.number("attempts", html.T("ui.alerts.form.attempts"), html.T("ui.alerts.form.attempts.about", strconv.Itoa((&definitions.AlertParameters{}).AttemptsInUse()))))
	}
	if x.t.Limit != "" {
		scale, unit := limitUnit(x.t)
		add(x.number("limit", html.T("ui.alerts.form.limit"), html.T("ui.alerts.form.limit.about", html.T(unit).In(q.loc), number(x.t.Default/scale), number(x.t.Min/scale), number(x.t.Max/scale))))
	}
	if len(x.t.By) > 0 {
		var list []option
		for _, by := range x.t.By {
			list = append(list, option{by, named(alertDivisions, by)})
		}
		if !x.have.Has("by") {
			x.have.Set("by", x.t.By[0])
		}
		add(x.choose("by", html.T("ui.alerts.form.by"), html.T("ui.alerts.form.by.about"), list))
	}
	var more html.Part
	if x.takes("share") {
		more = x.check("share", html.T("ui.alerts.form.share"))
	}
	return section("measured", html.T("ui.alerts.form.measured"), secondary(html.Data(t.Type(x.r.Type)+" · "+named(alertBases, string(x.r.Basis())).In(q.loc))), html.If(len(line) > 1, html.Div(line...)), more)
}

// begins are the thresholds, and how long they have to be crossed.
func (x *alertForm) begins() html.Node {
	first, second := []html.Part{html.Class("line top")}, []html.Part{html.Class("line top")}
	if x.t.Value {
		about := html.T("ui.alerts.form.threshold.about")
		if x.t.Compares() {
			about = html.T("ui.alerts.form.threshold.change")
		} else if x.r.Type == definitions.AlertDestinationSpike {
			about = html.T("ui.alerts.form.threshold.times")
		}
		first = append(first, x.number("warning", severityName("warning"), about), x.number("critical", severityName("critical"), html.T("ui.alerts.form.critical.about")))
	} else {
		first = append(first, x.choose("severity", html.T("ui.rules.severity"), html.T("ui.alerts.form.severity.about", severityName("warning").In(x.q.loc)), append([]option{{"", html.T("ui.alerts.form.default", severityName("warning").In(x.q.loc))}}, severityOptions()...)))
	}
	minutes := func(d time.Duration) string { return number(d.Minutes()) }
	basis := x.r.Basis()
	if basis == definitions.BasisEnded || basis == definitions.BasisStarted || x.t.Window {
		second = append(second, x.number("window", html.T("ui.alerts.form.window"), html.T("ui.alerts.form.window.about", minutes((&definitions.AlertRule{Type: x.r.Type}).WindowTime()))))
	}
	second = append(second, x.number("hold", html.T("ui.alerts.form.hold"), html.T("ui.alerts.form.hold.about", minutes((&definitions.AlertRule{}).ForTime()))), x.number("recover", html.T("ui.alerts.form.recover"), html.T("ui.alerts.form.recover.about", minutes((&definitions.AlertRule{}).RecoverTime()))))
	if x.t.Value && (x.t.Compares() || x.r.NeedsCalls()) {
		second = append(second, x.number("calls", html.T("ui.alerts.form.calls"), html.T("ui.alerts.form.calls.about", strconv.Itoa(definitions.DefaultMinimumCalls))))
	}
	return section("begins", html.T("ui.alerts.form.begins"), nil, html.Div(first...), html.Div(second...))
}

func (x *alertForm) names(id string, title html.Text, all []option) html.Part {
	if len(all) == 0 && len(x.have[id]) == 0 {
		return nil
	}
	text, values := map[string]html.Text{}, make([]string, len(all))
	for i, o := range all {
		text[o.value], values[i] = o.text, o.value
	}
	return x.q.checks(id, title, html.T("ui.alerts.none.here"), values, x.have[id], func(s string) html.Node {
		if t, ok := text[s]; ok {
			return html.Span(t)
		}
		return html.Span(html.Data(s), html.Span(html.Class("caption block"), html.T("ui.alerts.form.gone")))
	}, false)
}

// limits are what the rule looks at: everything when nothing is chosen.
func (x *alertForm) limits() html.Part {
	basis, q := x.r.Basis(), x.q
	parts := []html.Part{}
	add := func(p html.Part) {
		if p != nil {
			parts = append(parts, p)
		}
	}
	if basis != definitions.BasisState {
		add(x.names("trunk", html.T("ui.trunks.title"), q.shownTrunks()))
		add(x.names("tenant", html.T("ui.tenants.title"), q.shownTenants()))
	}
	if basis != definitions.BasisState || x.t.Nodes {
		add(x.names("node", html.T("ui.nodes.title"), q.shownNodes()))
	}
	if x.takes("leave_out") {
		add(x.names("leave_out", html.T("ui.alerts.form.leave_out"), q.shownNodes()))
	}
	if basis == definitions.BasisEnded || basis == definitions.BasisStarted {
		var groups []option
		for _, d := range q.InUse().Document().Destinations {
			if !slices.ContainsFunc(groups, func(o option) bool { return o.value == d.Name }) {
				groups = append(groups, option{d.Name, html.Data(d.Name)})
			}
		}
		add(x.names("group", html.T("ui.numbers.destinations"), groups))
	}
	if basis == definitions.BasisEnded && !x.t.Weeks {
		add(x.field("query", html.T("ui.alerts.form.query"), html.T("ui.alerts.form.query.about"), html.Input(html.ID("query"), html.Name("query"), html.Type("text"), html.AutoComplete("off"), html.MaxLength(definitions.MaxAlertQuery), html.Value(x.have.Get("query")), html.Aria("describedby", "query-about"), x.sent.wrong("query")), x.was.Get("query")))
	}
	if len(parts) == 0 {
		return nil
	}
	return section("limits", html.T("ui.alerts.form.limits"), secondary(html.T("ui.alerts.form.limits.about")), parts...)
}

// destinations are where its alerts are sent. One that is reserved for some
// tenants cannot get what a search finds, because nothing shows in advance
// whose it is.
func (x *alertForm) destinations() html.Node {
	q, have := x.q, x.have["destination"]
	all := q.AlertDestinations()
	var rows []html.Part
	for _, d := range all {
		chosen := slices.Contains(have, d.Name)
		if d.State == api.DestinationMissing && !chosen {
			continue
		}
		about, off := []html.Part{html.Class("caption block")}, false
		switch {
		case d.State == api.DestinationMissing:
			about = append(about, html.T("ui.alerts.destination.missing"))
		case len(d.Tenants) > 0 && x.have.Get("query") != "":
			off = !chosen
			about = append(about, html.T("ui.alerts.form.reserved.query"))
		case len(d.Tenants) > 0:
			names := make([]string, len(d.Tenants))
			for i, n := range d.Tenants {
				names[i] = q.tenantName(n)
			}
			about = append(about, html.T("ui.alerts.form.reserved", strings.Join(names, ", ")))
		case d.Kind != nil:
			about = append(about, html.Data(*d.Kind))
		}
		rows = append(rows, html.Li(html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("destination"), html.Value(d.Name), html.If(chosen, html.Checked), html.If(off, html.Disabled)), html.Span(html.Data(d.Name), html.Span(about...)))))
	}
	body := html.Node(html.P(html.Class("caption"), html.T("ui.alerts.form.destinations.none"), html.Data(" "), html.A(html.Href(q.to("/alerts/destinations")), html.T("ui.alerts.destinations"))))
	if len(rows) > 0 {
		body = html.Ul(append([]html.Part{html.Class("checks")}, rows...)...)
	}
	return section("destinations", html.T("ui.alerts.destinations"), secondary(html.T("ui.alerts.form.destinations.about")), body,
		html.Div(html.Class("line top"), x.number("reminder", html.T("ui.alerts.form.reminder"), html.T("ui.alerts.form.reminder.about"))))
}

// schedule are the parts of the week in which the rule is evaluated. There is
// always an empty one for another part.
func (x *alertForm) schedule() html.Node {
	n := 0
	for i := range definitions.MaxAlertSchedule {
		s := strconv.Itoa(i)
		if len(x.have["day"+s]) > 0 || x.have.Get("from"+s) != "" || x.have.Get("to"+s) != "" {
			n = i + 1
		}
	}
	var parts []html.Part
	for i := range min(n+1, definitions.MaxAlertSchedule) {
		s := strconv.Itoa(i)
		days := []html.Part{html.Class("days"), html.Role("group"), html.AriaLabel(html.T("ui.alerts.form.days"))}
		for _, d := range weekdays {
			days = append(days, html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("day"+s), html.Value(d), html.If(slices.Contains(x.have["day"+s], d), html.Checked), x.sent.wrong("day"+s)), html.T(dayNames[d])))
		}
		text := func(id string, label html.Text, value, example string) html.Node {
			return html.Div(html.Class("field"), html.Label(html.For(id), label), html.Input(html.ID(id), html.Name(id), html.Type("text"), html.AutoComplete("off"), html.Placeholder(html.Data(example)), html.Value(value), x.sent.wrong(id)))
		}
		zone := x.have.Get("zone" + s)
		if !x.have.Has("zone" + s) {
			zone = cmp.Or(x.q.zone(), "UTC")
		}
		parts = append(parts, html.Div(html.Class("line part"), html.DataAttr("part", s), html.Div(days...),
			text("from"+s, html.T("ui.search.from"), x.have.Get("from"+s), "08:30"), text("to"+s, html.T("ui.search.to"), x.have.Get("to"+s), "18:00"), text("zone"+s, html.T("ui.preferences.zone"), zone, "Europe/Madrid")))
	}
	return html.Details(html.ID("schedule"), html.If(n > 0, html.Open), html.Summary(html.T("ui.alerts.form.schedule")), html.Div(append([]html.Part{html.Class("form"), secondary(html.T("ui.alerts.form.schedule.about"))}, parts...)...))
}

// alertRuleView is the form of a rule, with what was typed when it was not
// accepted, and with its preview.
func (q *request) alertRuleView(status int, r *definitions.AlertRule, sent *typed, p *rulePreview) error {
	t := definitions.TypeOf(r.Type)
	if t == nil {
		return invalid("type is not one of the alert rules")
	}
	saved, title := r, html.T("ui.alerts.rules.new")
	active := 0
	if r.ID != "" {
		list, _ := q.AlertRules()
		for i := range list {
			if list[i].ID == r.ID {
				saved, active, title = &list[i].AlertRule, list[i].Now.Active, html.T("ui.rules.one", list[i].Name)
			}
		}
	}
	x := &alertForm{q: q, r: r, t: t, have: formOf(r), was: formOf(saved), sent: sent}
	if sent != nil {
		x.have = sent.values
	}
	last := cmp.Or(x.have.Get("last"), "7d")
	buttons := []html.Part{html.Class("line")}
	if alerts.CanPreview(r) {
		choices := []html.Part{html.ID("last"), html.Name("last")}
		for _, o := range previewRanges {
			choices = append(choices, html.Option(html.Value(o.value), html.If(o.value == last, html.Selected), o.text))
		}
		buttons = append(buttons, html.Div(html.Class("field"), html.Label(html.For("last"), html.T("ui.trunks.preview.last")), html.Select(choices...)),
			html.Button(html.Type("submit"), html.ID("see"), html.FormAction(q.to("/alerts/rules/preview")), html.T("ui.trunks.preview")))
	}
	buttons = append(buttons, html.Button(html.Type("submit"), html.ID("save"), html.Class("primary"), html.T("ui.preferences.save")), html.A(html.Class("button"), html.Href(q.to("/alerts/rules")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.alerts.rules.back")))
	about := html.Part(nil)
	if tmpl := definitions.AlertTemplateOf(r.Template); tmpl != nil {
		about = html.P(html.Class("secondary"), html.ID("about"), html.T(tmpl.Text()), html.If(!tmpl.System, html.Group(html.Data(" "), html.T("ui.alerts.templates.calls.about"))))
	}
	text := func(id string, label, note html.Text, most int, more ...html.Part) html.Node {
		return x.field(id, label, note, html.Input(append([]html.Part{html.ID(id), html.Name(id), html.Type("text"), html.AutoComplete("off"), html.MaxLength(most), html.Value(x.have.Get(id)), html.Aria("describedby", id+"-about"), x.sent.wrong(id)}, more...)...), x.was.Get(id))
	}
	form := html.Form(
		html.Class("card body form"), html.ID("alert-rule"), html.Method("post"), html.Action(q.to("/alerts/rules")),
		hidden("version", q.shownVersion(sent)), hidden("id", r.ID), hidden("type", r.Type), hidden("template", r.Template),
		about,
		html.Div(html.Class("line top"), text("name", html.T("ui.alerts.form.name"), html.T("ui.alerts.form.name.about"), definitions.MaxAlertName, html.Required), x.field("note", html.T("ui.alerts.note"), html.T("ui.alerts.form.note.about"), html.TextArea(html.ID("note"), html.Name("note"), html.Rows(2), html.MaxLength(definitions.MaxAlertNote), html.Aria("describedby", "note-about"), x.sent.wrong("note"), html.Data(x.have.Get("note"))), x.was.Get("note"))),
		x.check("enabled", html.T("ui.alerts.form.enabled")),
		x.measured(), x.begins(), x.limits(), x.destinations(), x.schedule(),
		html.If(active > 0, html.P(html.ID("ends"), html.Class("secondary"), html.T("ui.alerts.form.active", q.format.Number(int64(active))))),
		html.If(!alerts.CanPreview(r), html.P(html.Class("caption"), html.ID("no-preview"), html.T("ui.alerts.preview.cannot"))),
		html.Div(buttons...),
	)
	body := []html.Part{q.alertPages(), q.unsaved(sent, html.T("ui.alerts.rules.kept")), q.alertPreview(p), form}
	if r.ID != "" {
		body = append(body, html.Div(html.Class("card body form"), html.ID("remove"), html.P(html.Class("secondary"), html.T("ui.alerts.rules.delete.about")), q.ruleAction(r.ID, q.InUse().Document().Version, "delete", html.T("ui.alerts.rules.delete"), "")))
	}
	return q.show(status, view{title: title, body: body})
}

// alertPreview are the alerts that the rule would have had.
func (q *request) alertPreview(p *rulePreview) html.Part {
	if p == nil {
		return nil
	}
	f := q.format
	head := html.Header(html.H2(html.ID("preview-title"), html.T("ui.alerts.preview.title", f.Number(int64(len(p.Alerts)+p.More)))), html.Span(html.Class("caption"), html.T("ui.search.covers", f.Time(p.span.From), f.Time(p.span.To))))
	about := html.P(html.Class("body secondary"), html.T("ui.alerts.preview.about", q.seconds(p.Step)))
	if len(p.Alerts) == 0 {
		return html.Div(html.Class("card"), html.ID("preview"), html.Role("status"), head, about, html.Div(html.Class("empty"), html.P(html.T("ui.alerts.preview.none"))))
	}
	return html.Div(html.Class("card"), html.ID("preview"), html.Role("status"), head, about, html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "preview-title"), html.Table(
		html.Aria("labelledby", "preview-title"),
		html.THead(html.Tr(col(html.T("ui.rules.severity")), col(html.T("ui.alerts.object")), col(html.T("ui.alerts.highest")), col(html.T("ui.alerts.since")), col(html.T("ui.alerts.ended")))),
		html.TBody(html.Each(p.Alerts[:min(len(p.Alerts), shownPreview)], func(a alerts.Alert) html.Node {
			end := html.Node(html.T("ui.alerts.preview.still"))
			if a.EndedAt != nil {
				end = html.Data(f.Time(*a.EndedAt))
			}
			return html.Tr(html.Td(severity(cmp.Or(a.HighestSeverity, a.Severity))), html.Td(html.Data(q.alertObject(a.Object))), html.Td(q.alertValue(&a, a.Highest)...), html.Td(html.Class("time"), html.Data(f.Time(a.StartedAt))), html.Td(html.Class("time"), end))
		})),
	)), html.If(len(p.Alerts)+p.More > shownPreview, html.P(html.Class("body caption"), html.T("ui.alerts.preview.more", f.Number(int64(len(p.Alerts)+p.More-shownPreview))))))
}

// shownPreview is how many alerts of a preview the page has.
const shownPreview = 100
