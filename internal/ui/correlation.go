// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/statusview"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// How the legs of a call are found (007 FR-014, FR-015, FR-023): the methods
// with what each one needs, the values that they use, and what the
// correlation has now.

var manageCorrelation = access.Rule{Permission: access.ManageCorrelation, Whole: true}

// methodNeeds is what a method needs, and what it cannot join.
var methodNeeds = map[correlation.Method][2]string{
	correlation.ByHeader:      {i18n.Key("ui.correlation.header.needs"), i18n.Key("ui.correlation.header.cannot")},
	correlation.ByReplaces:    {i18n.Key("ui.correlation.replaces.needs"), i18n.Key("ui.correlation.replaces.cannot")},
	correlation.ByPlatform:    {i18n.Key("ui.correlation.platform.needs"), i18n.Key("ui.correlation.platform.cannot")},
	correlation.ByExternal:    {i18n.Key("ui.correlation.external.needs"), i18n.Key("ui.correlation.external.cannot")},
	correlation.ByFingerprint: {i18n.Key("ui.correlation.media_fingerprint.needs"), i18n.Key("ui.correlation.media_fingerprint.cannot")},
	correlation.BySimilarity:  {i18n.Key("ui.correlation.similarity.needs"), i18n.Key("ui.correlation.similarity.cannot")},
}

var asideReasons = map[string]string{
	correlation.TooMany: i18n.Key("ui.correlation.aside.many_legs"), correlation.Returned: i18n.Key("ui.correlation.aside.returned"),
}

var platformStates = map[string]string{
	"connected": i18n.Key("ui.correlation.source.connected"), "connecting": i18n.Key("ui.correlation.source.connecting"),
	"refused": i18n.Key("ui.correlation.source.refused"), "off": i18n.Key("ui.correlation.source.off"),
	"sends": i18n.Key("ui.correlation.source.sends"),
}

// correlationLimit is a number of the settings.
type correlationLimit struct {
	field     string // of the form
	path      string // in the section
	label     string
	about     string
	low, high int
	set       func(*definitions.Correlation) **int
	value     func(*correlation.Settings) int
}

var correlationLimits = []correlationLimit{
	{
		"fingerprint_threshold", "fingerprint.threshold", i18n.Key("ui.correlation.fingerprint.threshold"), i18n.Key("ui.correlation.fingerprint.threshold.about"), 50, 99,
		func(c *definitions.Correlation) **int { return &c.Fingerprint.Threshold }, func(s *correlation.Settings) int { return s.Fingerprint.Threshold },
	},
	{
		"fingerprint_minimum", "fingerprint.minimum", i18n.Key("ui.correlation.fingerprint.minimum"), i18n.Key("ui.correlation.fingerprint.minimum.about"), 4, 20,
		func(c *definitions.Correlation) **int { return &c.Fingerprint.Minimum }, func(s *correlation.Settings) int { return s.Fingerprint.Minimum },
	},
	{
		"fingerprint_margin", "fingerprint.margin", i18n.Key("ui.correlation.fingerprint.margin"), i18n.Key("ui.correlation.margin.about"), 0, 50,
		func(c *definitions.Correlation) **int { return &c.Fingerprint.Margin }, func(s *correlation.Settings) int { return s.Fingerprint.Margin },
	},
	{
		"similarity_threshold", "similarity.threshold", i18n.Key("ui.correlation.similarity.threshold"), i18n.Key("ui.correlation.similarity.threshold.about"), 50, 99,
		func(c *definitions.Correlation) **int { return &c.Similarity.Threshold }, func(s *correlation.Settings) int { return s.Similarity.Threshold },
	},
	{
		"similarity_margin", "similarity.margin", i18n.Key("ui.correlation.similarity.margin"), i18n.Key("ui.correlation.margin.about"), 0, 50,
		func(c *definitions.Correlation) **int { return &c.Similarity.Margin }, func(s *correlation.Settings) int { return s.Similarity.Margin },
	},
}

func methodField(m correlation.Method) string { return "method_" + string(m) }

var correlationFields = func() []string {
	out := []string{"version", "headers", "hosts"}
	for _, m := range correlation.Methods {
		out = append(out, methodField(m))
	}
	for i := range correlationLimits {
		out = append(out, correlationLimits[i].field)
	}
	return out
}()

// A header is a line such as "Session-ID compare=session_id
// ignore=carrier-a,carrier-b", and a host "pbx-a: 192.0.2.10, 198.51.100.10".

func readHeader(line string) (h definitions.IdentifierHeader, key string, args []any) {
	parts := strings.Fields(line)
	h.Name = parts[0]
	for _, p := range parts[1:] {
		name, value, _ := strings.Cut(p, "=")
		switch name {
		case "compare":
			h.Compare = value
		case "ignore":
			h.IgnoreTrunks = append(h.IgnoreTrunks, list(value)...)
		default:
			return h, i18n.Key("ui.trunks.error.part"), []any{p}
		}
	}
	return h, "", nil
}

func writeHeader(h definitions.IdentifierHeader) string {
	s := h.Name
	if h.Compare != "" && h.Compare != correlation.CompareText {
		s += " compare=" + h.Compare
	}
	if len(h.IgnoreTrunks) > 0 {
		s += " ignore=" + strings.Join(h.IgnoreTrunks, ",")
	}
	return s
}

func readHost(line string) (h definitions.Host, key string, args []any) {
	name, addresses, ok := strings.Cut(line, ":")
	if !ok {
		return h, i18n.Key("ui.correlation.error.host"), nil
	}
	return definitions.Host{Name: strings.TrimSpace(name), Addresses: list(addresses)}, "", nil
}

func writeHost(h definitions.Host) string { return h.Name + ": " + strings.Join(h.Addresses, ", ") }

// headersText are the headers in use, a line for each one.
func headersText(s *correlation.Settings) string {
	l := make([]definitions.IdentifierHeader, len(s.Headers))
	for i, h := range s.Headers {
		l[i] = definitions.IdentifierHeader{Name: h.Name, Compare: h.Compare, IgnoreTrunks: h.IgnoreTrunks}
	}
	return written(l, writeHeader)
}

func correlationSettings(q *request) error { return q.correlationView(http.StatusOK, nil) }

func (q *request) correlationView(status int, sent *typed) error {
	s := q.CorrelationStatus()
	body := []html.Part{q.unsaved(sent, html.T("ui.correlation.kept"))}
	if !s.Enabled {
		body = append(body, html.Div(html.ID("correlation-off"), notice("", "about", html.P(html.T("ui.correlation.off")))))
	}
	body = append(body,
		html.P(html.Class("secondary"), html.T("ui.correlation.about")),
		html.P(html.ID("advice"), html.T("ui.correlation.advice")),
		q.correlationForm(sent), q.factCard("correlation-now", html.T("ui.correlation.now"), html.Group(), q.correlationFacts(&s.CorrelationStatus)),
		q.sources(s.Sources), q.valuesSetAside(s.ValuesSetAside),
	)
	return q.show(status, view{title: html.T("ui.correlation.settings"), body: body})
}

func (q *request) correlationForm(sent *typed) html.Node {
	d, use, first := q.InUse().Document(), q.InUse().Correlation(), correlation.Defaults()
	rows := make([]html.Part, 0, len(correlation.Methods))
	for _, m := range correlation.Methods {
		id, on := methodField(m), !use.Off[m]
		if sent != nil {
			on = sent.values.Has(id)
		}
		sure := html.T("ui.legs.deterministic")
		if !m.Deterministic() {
			sure = html.T("ui.correlation.probable")
		}
		needs := methodNeeds[m]
		rows = append(rows, html.Tr(
			html.DataAttr("method", string(m)),
			html.Td(html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.ID(id), html.Name(id), html.Value("on"), html.If(on, html.Checked)), html.T(methodNames[string(m)])),
				html.If(first.Off[m], html.Span(html.Class("caption block"), html.T("ui.correlation.off_at_first")))),
			html.Td(sure), html.Td(html.T(needs[0])), html.Td(html.T(needs[1])),
		))
	}
	numbers := make([]html.Part, 0, len(correlationLimits)+1)
	numbers = append(numbers, html.Class("line top"))
	for i := range correlationLimits {
		l := &correlationLimits[i]
		saved := ""
		if n := *l.set(&d.Correlation); n != nil {
			saved = strconv.Itoa(*n)
		}
		numbers = append(numbers, q.inputField(l.field, html.T(l.label),
			html.Input(html.ID(l.field), html.Name(l.field), html.Type("text"), html.InputMode("numeric"), html.AutoComplete("off"), html.Value(sent.text(l.field, saved)), html.Aria("describedby", l.field+"-about"), sent.wrong(l.field)),
			html.T(l.about, strconv.Itoa(l.low), strconv.Itoa(l.high), strconv.Itoa(l.value(&first))), saved, sent))
	}
	return html.Form(
		html.Class("card form"), html.ID("correlation"), html.Method("post"), html.Action(q.to("/correlation/settings")), hidden("version", q.shownVersion(sent)),
		html.Header(html.H2(html.ID("methods-title"), html.T("ui.correlation.methods"))),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "methods-title"), html.Table(
			html.ID("methods"), html.Class("wrap"), html.Aria("labelledby", "methods-title"),
			html.THead(html.Tr(col(html.T("ui.correlation.method")), col(html.T("ui.correlation.certainty")), col(html.T("ui.correlation.needs")), col(html.T("ui.correlation.cannot")))),
			html.TBody(rows...),
		)),
		html.Div(
			html.Class("body form"),
			q.lines("headers", html.T("ui.correlation.headers"), html.T("ui.correlation.headers.about"), headersText(&use), sent),
			q.lines("hosts", html.T("ui.correlation.hosts"), html.T("ui.correlation.hosts.about"), written(d.Correlation.Hosts, writeHost), sent),
			html.Div(numbers...),
			html.P(html.A(html.ID("to-similarity"), html.Href(q.to("/correlation/similarity")), html.T("ui.similarity.title"))),
			html.Div(html.Class("line"), html.Button(html.Type("submit"), html.ID("save"), html.Class("primary"), html.T("ui.preferences.save"))),
		),
	)
}

// sentCorrelation is the document that the form asks for. What is as the
// product has it is left out, so that a newer version can change it.
func (q *request) sentCorrelation() (*definitions.Document, map[string]func(string) string, error) {
	d, f := q.InUse().Document().Clone(), q.form
	c, first := &d.Correlation, correlation.Defaults()
	c.Methods = nil
	for _, m := range correlation.Methods {
		if on := f.Has(methodField(m)); on == first.Off[m] {
			if c.Methods == nil {
				c.Methods = map[string]bool{}
			}
			c.Methods[string(m)] = on
		}
	}
	h, o := readLines("headers", f.Get("headers"), readHeader), readLines("hosts", f.Get("hosts"), readHost)
	c.Headers, c.Hosts = h.list, o.list
	switch {
	case written(h.list, writeHeader) == headersText(&first):
		c.Headers = nil
	case c.Headers == nil:
		c.Headers = []definitions.IdentifierHeader{} // none is not the same as those of the product
	}
	wrong := append(h.wrong, o.wrong...)
	places := map[string]func(string) string{"correlation.headers": h.place, "correlation.hosts": o.place}
	for i := range correlationLimits {
		l := &correlationLimits[i]
		places["correlation."+l.path] = func(string) string { return l.field }
		text := strings.TrimSpace(f.Get(l.field))
		if text == "" {
			*l.set(c) = nil
			continue
		}
		n, err := strconv.Atoi(text)
		if err != nil {
			wrong = append(wrong, definitions.Error{Path: l.field, Key: i18n.Key("definitions.error.whole"), Args: []any{l.low, l.high}})
			continue
		}
		*l.set(c) = &n
	}
	return d, places, wrong.Err()
}

func saveCorrelation(q *request) error {
	next, places, err := q.sentCorrelation()
	if err == nil {
		err = located(q.change(next), places)
	}
	if err != nil {
		return q.notChanged(err, q.correlationView)
	}
	return q.redirect(q.to("/correlation/settings").With("saved", "1"))
}

func (q *request) correlationFacts(s *statusview.CorrelationStatus) []fact {
	f := q.format
	number := func(n int) *string { return new(f.Number(int64(n))) }
	var found []string
	for _, m := range correlation.Methods {
		if n := s.Links[string(m)]; n > 0 {
			found = append(found, fmt.Sprintf("%s: %s", q.method(string(m)), f.Number(int64(n))))
		}
	}
	links := q.say(html.T("ui.correlation.links.none"))
	if len(found) > 0 {
		links = new(strings.Join(found, "; "))
	}
	out := []fact{
		{"legs", html.T("ui.correlation.legs"), number(s.Legs)},
		{"memory", html.T("ui.correlation.memory"), q.of(f.Bytes(s.MemoryBytes), f.Bytes(s.MaxBytes))},
		{"links", html.T("ui.correlation.links"), links},
	}
	if s.Pending != nil {
		out = append(out, fact{"pending", html.T("ui.correlation.pending"), new(f.Number(*s.Pending))})
	}
	return out
}

func (q *request) sources(l []statusview.PlatformStatus) html.Node {
	parts := []html.Part{html.Class("card"), html.ID("sources"), html.Header(html.H2(html.ID("sources-title"), html.T("ui.correlation.sources")))}
	if len(l) == 0 {
		return html.Div(append(parts, html.P(html.Class("body secondary"), html.T("ui.correlation.sources.none")))...)
	}
	f := q.format
	return html.Div(append(parts, html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "sources-title"), html.Table(
		html.Aria("labelledby", "sources-title"),
		html.THead(html.Tr(col(html.T("ui.correlation.source")), col(html.T("ui.rules.state")), col(html.T("ui.correlation.since")), col(html.T("ui.correlation.last_data")),
			colNumber(html.T("ui.correlation.links")), colNumber(html.T("ui.correlation.unmatched")))),
		html.TBody(html.Each(l, func(p statusview.PlatformStatus) html.Node {
			return html.Tr(
				html.DataAttr("source", p.Name), html.Td(html.Data(p.Name)),
				html.Td(named(platformStates, p.State), html.If(p.Error != "", html.Span(html.Class("caption block"), html.Data(p.Error)))),
				html.Td(html.Data(f.Time(p.Since))), html.Td(known(p.LastDataAt, f.Time)),
				html.Td(html.Class("number"), html.Data(f.Number(int64(p.Linked)))), html.Td(html.Class("number"), html.Data(f.Number(int64(p.Unmatched)))),
			)
		})),
	)))...)
}

// asideShown is how many values the page has.
const asideShown = 200

// valuesSetAside are the values of headers that link nothing.
func (q *request) valuesSetAside(l []api.ValueSetAside) html.Node {
	parts := []html.Part{html.Class("card"), html.ID("aside"), html.Header(html.H2(html.ID("aside-title"), html.T("ui.correlation.aside"))), html.P(html.Class("body secondary"), html.T("ui.correlation.aside.about"))}
	if len(l) == 0 {
		return html.Div(append(parts, html.P(html.Class("body"), html.ID("no-aside"), html.T("ui.correlation.aside.none")))...)
	}
	f := q.format
	return html.Div(append(parts, html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "aside-title"), html.Table(
		html.Class("wrap"), html.Aria("labelledby", "aside-title"),
		html.THead(html.Tr(col(html.T("ui.correlation.header")), col(html.T("ui.correlation.value")), col(html.T("ui.trunks.trunk")), col(html.T("ui.correlation.reason")), col(html.T("ui.correlation.noticed")))),
		html.TBody(html.Each(slices.Clip(l[:min(len(l), asideShown)]), func(v api.ValueSetAside) html.Node {
			trunk := html.Node(absent())
			if v.Trunk != nil {
				trunk = html.Data(q.trunkName(*v.Trunk))
			}
			return html.Tr(html.Td(html.Code(html.Data(v.Header))), html.Td(html.Code(html.Data(v.Value))), html.Td(trunk), html.Td(named(asideReasons, v.Reason)), html.Td(html.Data(f.Time(v.At))))
		})),
	)))...)
}
