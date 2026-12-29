// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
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

// Trunks and numbers (006 FR-022, FR-023, FR-030 to FR-033): the trunks with
// their calls, and the forms that change them, which show what they would do
// before they are saved.

// shownNetworks is how many networks of a trunk its row has.
const shownNetworks = 3

// recent is the time of the stored calls that the list leads to.
const recent = 24 * time.Hour

var trunkFields = []string{"version", "of", "trunk", "name", "label", "priority", "enabled", "early", "addresses", "numbers", "destinations", "last", "remove"}

// trunkName is how a trunk is shown: its label, or its name.
func (q *request) trunkName(name string) string {
	for _, t := range q.InUse().Document().Trunks {
		if t.Name == name && q.SeesTrunk(name) {
			return cmp.Or(t.Label, t.Name)
		}
	}
	return name
}

// hasTrunks tells whether an administrator defined some whose names this
// person may know.
func (q *request) hasTrunks() bool {
	return slices.ContainsFunc(q.InUse().Document().Trunks, func(t definitions.Trunk) bool { return q.SeesTrunk(t.Name) })
}

// showsTrunks tells whether a list of calls has a column for them: also the
// trunk of others shows, without its name.
func (q *request) showsTrunks() bool { return len(q.InUse().Document().Trunks) > 0 }

// trunkNames are the labels of the trunks by name, for the script.
func (q *request) trunkNames() string {
	names := map[string]string{}
	for _, t := range q.InUse().Document().Trunks {
		if q.SeesTrunk(t.Name) {
			names[t.Name] = cmp.Or(t.Label, t.Name)
		}
	}
	b, _ := json.Marshal(names) // texts always are JSON
	return string(b)
}

// trunksOf writes both trunks of a call; empty without any. One that is not
// for this person has no name.
func (q *request) trunksOf(w *api.Whose) string {
	other := html.T("ui.call.other_trunk").In(q.loc)
	switch {
	case w.TrunkIn != nil || w.TrunkOut != nil:
	case w.TrunkHidden:
		return other
	default:
		return ""
	}
	side := func(name *string) string {
		switch {
		case name != nil:
			return q.trunkName(*name)
		case w.TrunkHidden:
			return other
		}
		return "–"
	}
	return side(w.TrunkIn) + " → " + side(w.TrunkOut)
}

func trunksPage(q *request) error {
	all, d, manage := q.Trunks(), q.InUse().Document(), q.may(manageSettings)
	f := q.format
	head := []html.Part{html.H2(html.ID("trunks-title"), html.T("ui.trunks.count", f.Number(int64(len(all.Trunks)))))}
	if manage {
		head = append(head,
			html.A(html.Class("button"), html.ID("numbers"), html.Href(q.to("/numbers")), html.T("ui.numbers.title")),
			html.A(html.Class("button primary"), html.ID("add"), html.Href(q.to("/trunks/edit")), html.Icon("plus"), html.T("ui.trunks.add")))
	}
	calls := func(n int, text string) html.Node {
		return html.Td(html.Class("number"), html.A(html.Href(q.to("/live").With("q", text)), html.Data(f.Number(int64(n)))))
	}
	lately := q.lately()
	var table html.Node = html.Div(html.Class("empty"), html.P(html.T("ui.trunks.none")))
	if len(all.Trunks) > 0 {
		rows := make([]html.Part, 0, len(all.Trunks)+1)
		for i, t := range all.Trunks {
			title := html.Node(html.B(html.Data(t.Label)))
			if manage {
				title = html.A(html.Href(q.to("/trunks/edit").With("trunk", t.Name)), title)
			}
			networks := html.Node(html.Group())
			if manage {
				networks = html.Td(q.networks(d.Trunks[i].Matches))
			}
			rows = append(rows, html.Tr(
				html.DataAttr("trunk", t.Name),
				html.Td(title, html.If(t.Label != t.Name, html.Span(html.Class("caption block"), html.Data(t.Name)))), html.Td(q.enabledText(t.Enabled)),
				html.Td(html.Class("number"), html.Data(f.Number(int64(t.Priority)))), networks,
				calls(t.Calls, "trunk:"+t.Name), calls(t.Incoming, "trunk.in:"+t.Name), calls(t.Outgoing, "trunk.out:"+t.Name), lately(t.Name),
				html.Td(html.A(html.Href(q.again("trunk:"+t.Name, recent)), html.T("ui.trunks.stored"))),
			))
		}
		rows = append(rows, html.Tr(
			html.DataAttr("trunk", "none"), html.Td(html.T("ui.trunks.without")), html.Td(), html.Td(), html.If(manage, html.Td()),
			calls(all.Without, "trunk:none"), html.Td(), html.Td(), lately(quality.None), html.Td(html.A(html.Href(q.again("trunk:none", recent)), html.T("ui.trunks.stored"))),
		))
		table = html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "trunks-title"), html.Table(
			html.ID("trunks"), html.Aria("labelledby", "trunks-title"),
			html.THead(html.Tr(
				col(html.T("ui.trunks.trunk")), col(html.T("ui.rules.state")), colNumber(html.T("ui.trunks.priority")), html.If(manage, col(html.T("ui.trunks.networks"))),
				colNumber(html.T("ui.trunks.now")), colNumber(html.T("ui.trunks.incoming")), colNumber(html.T("ui.trunks.outgoing")),
				html.Each(figureTitles[:], func(title string) html.Node { return colNumber(html.T(title)) }), col(html.T("ui.trunks.day")),
			)),
			html.TBody(rows...),
		))
	}
	body := []html.Part{q.saved(html.T("ui.trunks.kept")), html.P(html.Class("secondary"), html.T("ui.trunks.about")), html.Div(html.Class("card"), html.Header(head...), table)}
	if manage {
		body = append(body, q.candidates())
	}
	return q.show(http.StatusOK, view{title: html.T("ui.trunks.title"), body: body})
}

// lately returns the figures of the last hour of a trunk, as cells.
func (q *request) lately() func(name string) html.Node {
	metrics, _ := api.Metrics(panel.FigureNames[:])
	v, err := q.Quality(quality.Request{Range: query.RangeText{Last: "1h", Zone: q.zone()}, Whole: true, By: quality.ByTrunk, Metrics: metrics})
	return func(name string) html.Node {
		i := -1
		if err == nil {
			i = slices.IndexFunc(v.Groups, func(g quality.Group) bool { return g.Name == name })
		}
		return html.Each(metrics, func(m int) html.Node {
			if i < 0 || len(v.Cells[i][0].Values) == 0 {
				return html.Td(html.Class("number"), absent())
			}
			return html.Td(html.Class("number"), html.A(html.Href(q.to("/quality/trend").With(quality.ByTrunk, name).With("last", "1h")), q.metricValue(m, &v.Cells[i][0].Values[slices.Index(metrics, m)])))
		})
	}
}

func (q *request) networks(l []definitions.Match) html.Node {
	n := min(len(l), shownNetworks)
	return html.Div(html.Each(l[:n], func(m definitions.Match) html.Node { return html.Div(html.Code(html.Data(writeMatch(m)))) }),
		html.If(len(l) > n, html.Span(html.Class("caption"), html.T("ui.trunks.networks.more", q.format.Number(int64(len(l)-n))))))
}

// candidates are addresses with many calls that no trunk has.
func (q *request) candidates() html.Node {
	parts := []html.Part{html.Class("card"), html.Header(html.H2(html.ID("candidates-title"), html.T("ui.trunks.candidates"))), html.P(html.Class("body secondary"), html.T("ui.trunks.candidates.about"))}
	list, err := q.TrunkCandidates()
	switch {
	case err != nil:
		x := q.refusal(err)
		return html.Div(append(parts, html.Div(html.Class("body"), q.why(&x)))...)
	case len(list.Candidates) == 0:
		return html.Div(append(parts, html.P(html.Class("body"), html.ID("no-candidates"), html.T("ui.trunks.candidates.none")))...)
	}
	number := func(n uint64) html.Node {
		return html.Td(html.Class("number"), html.Data(q.format.Number(int64(n))))
	}
	return html.Div(append(parts, html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "candidates-title"), html.Table(
		html.ID("candidates"), html.Aria("labelledby", "candidates-title"),
		html.THead(html.Tr(col(html.T("ui.trunks.address")), colNumber(html.T("ui.trunks.from")), colNumber(html.T("ui.trunks.to")), col(html.T("ui.nodes.actions")))),
		html.TBody(html.Each(list.Candidates, func(x api.TrunkCandidate) html.Node {
			return html.Tr(html.Td(html.Code(html.Data(x.Address))), number(x.From), number(uint64(x.To)),
				html.Td(html.A(html.Href(q.to("/trunks/edit").With("network", x.Address)), html.T("ui.trunks.define"), html.Span(html.Class("unseen"), html.Data(" "+x.Address)))))
		})),
	)))...)
}

func trunkPage(q *request) error {
	name := q.params.Get("trunk")
	if name != "" && trunkAt(q.InUse().Document(), name) < 0 {
		return errcode.New(errcode.DefinitionNotFound, name)
	}
	return q.trunkView(http.StatusOK, name, nil, nil)
}

func trunkAt(d *definitions.Document, name string) int {
	return slices.IndexFunc(d.Trunks, func(t definitions.Trunk) bool { return t.Name == name })
}

// unsaved says why a form was not saved, or that it was.
func (q *request) unsaved(sent *typed, kept html.Text) html.Part {
	if sent == nil || sent.err == nil {
		return q.saved(kept)
	}
	parts := []html.Part{html.ID("why"), html.Role("alert"), q.why(&sent.x)}
	if errcode.Is(sent.err, errcode.DefinitionsChanged) {
		parts = append(parts, q.changedBy())
	}
	return html.Div(append(parts, q.notAccepted(sent.err))...)
}

// shownVersion is that of the definitions that a form shows.
func (q *request) shownVersion(sent *typed) string {
	if sent != nil && !errcode.Is(sent.err, errcode.DefinitionsChanged) {
		return sent.values.Get("version") // nobody has seen a newer one
	}
	return strconv.FormatInt(q.InUse().Document().Version, 10)
}

func hidden(name, value string) html.Node {
	return html.Input(html.Type("hidden"), html.Name(name), html.Value(value))
}

// lines is a field with a list, a line for each element.
func (q *request) lines(id string, label, about html.Text, saved string, sent *typed) html.Node {
	text := strings.ReplaceAll(sent.text(id, saved), "\r\n", "\n") // a browser sends both
	rows := strings.Count(text, "\n") + 3
	parts := []html.Part{
		html.Class("field"), html.Label(html.For(id), label),
		html.TextArea(html.ID(id), html.Name(id), html.Class("lines"), html.Rows(min(max(rows, 4), 16)), html.AutoComplete("off"), html.Aria("describedby", id+"-about"), sent.wrong(id), html.Data(text)),
		html.P(html.ID(id+"-about"), html.Class("caption"), about),
	}
	if sent != nil && errcode.Is(sent.err, errcode.DefinitionsChanged) {
		parts = append(parts, html.P(html.Class("saved-now"), html.ID(id+"-now"), html.T("ui.rules.now", cmp.Or(strings.ReplaceAll(saved, "\n", " · "), "–"))))
	}
	return html.Div(parts...)
}

// wrong tells whether a field of a form of trunks was not accepted.
func (t *typed) wrong(name string) html.Part {
	if t == nil || t.err == nil {
		return nil
	}
	list, _ := errors.AsType[definitions.Errors](t.err)
	if !slices.ContainsFunc(list, func(e definitions.Error) bool { return e.Path == name || strings.HasPrefix(e.Path, name+":") }) {
		return nil
	}
	return html.Aria("invalid", "true")
}

func (q *request) trunkView(status int, name string, sent *typed, p *api.Preview) error {
	d := q.InUse().Document()
	t := definitions.Trunk{}
	if i := trunkAt(d, name); i >= 0 {
		t = d.Trunks[i]
	} else if n := q.params.Get("network"); n != "" {
		t.Matches = []definitions.Match{{Network: n}}
	}
	title := html.T("ui.trunks.new")
	if name != "" {
		title = html.T("ui.trunks.one", cmp.Or(t.Label, name))
	}
	field := func(id string, label, about html.Text, value string, more ...html.Part) html.Node {
		in := append([]html.Part{html.ID(id), html.Name(id), html.Type("text"), html.AutoComplete("off"), html.Value(sent.text(id, value)), html.Aria("describedby", id+"-about"), sent.wrong(id)}, more...)
		return q.inputField(id, label, html.Input(in...), about, value, sent)
	}
	priority := definitions.DefaultPriority
	if t.Priority != nil {
		priority = *t.Priority
	}
	on, early := t.Enabled == nil || *t.Enabled, t.EarlyMediaExpected
	if sent != nil && !sent.values.Has("remove") {
		on, early = sent.values.Has("enabled"), sent.values.Has("early")
	}
	check := func(id string, checked bool, label html.Text) html.Node {
		return html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.ID(id), html.Name(id), html.Value("on"), html.If(checked, html.Checked)), label)
	}
	form := []html.Part{
		html.Class("card body form"), html.ID("trunk"), html.Method("post"), html.Action(q.to("/trunks")),
		hidden("version", q.shownVersion(sent)), hidden("of", "trunk"), hidden("trunk", name),
		html.Div(
			html.Class("line top"),
			field("name", html.T("ui.trunks.name"), html.T("ui.trunks.name.about"), name, html.MaxLength(64), html.Required, html.If(name != "", html.ReadOnly)),
			field("label", html.T("ui.trunks.label"), html.T("ui.trunks.label.about"), t.Label, html.MaxLength(definitions.MaxLabel)),
			field("priority", html.T("ui.trunks.priority"), html.T("ui.trunks.priority.about"), strconv.Itoa(priority), html.InputMode("numeric")),
		),
		q.lines("addresses", html.T("ui.trunks.matches"), html.T("ui.trunks.matches.about"), written(t.Matches, writeMatch), sent),
		q.lines("numbers", html.T("ui.trunks.numbers"), html.T("ui.trunks.numbers.about"), written(t.Numbers, writeNumberRule), sent),
		check("enabled", on, html.T("ui.trunks.enabled")), check("early", early, html.T("ui.trunks.early")),
		q.previewButtons(sent, "/trunks", html.T("ui.trunks.back")),
	}
	remove := html.Group()
	_, own := d.Metrics.Trunks[name]
	own = own || slices.ContainsFunc(d.Overrides, func(o definitions.Override) bool { return o.Scope.Trunk == name })
	switch {
	case name == "":
	case own && !q.may(manageRules):
		remove = html.P(html.Class("caption"), html.ID("remove-rules"), html.T("ui.trunks.remove.rules"))
	case !q.may(manageUsers) && slices.ContainsFunc(d.Tenants, func(t definitions.Tenant) bool { return slices.Contains(t.Trunks, name) }):
		remove = html.P(html.Class("caption"), html.ID("remove-tenant"), html.T("ui.trunks.remove.tenant"))
	default:
		remove = html.Form(
			html.Class("card body form"), html.ID("remove"), html.Method("post"), html.Action(q.to("/trunks")), hidden("version", strconv.FormatInt(d.Version, 10)), hidden("of", "trunk"), hidden("trunk", name), hidden("remove", "1"),
			html.P(html.Class("secondary"), html.T("ui.trunks.remove.about")), q.usedByAlerts(definitions.ByTrunk, name),
			html.P(html.Button(html.Type("submit"), html.Icon("trash"), html.T("ui.trunks.remove"))),
		)
	}
	return q.show(status, view{title: title, body: []html.Part{q.unsaved(sent, html.T("ui.trunks.kept")), q.preview(p), html.Form(form...), remove}})
}

// previewButtons are Preview, before Save.
func (q *request) previewButtons(sent *typed, path string, back html.Text) html.Node {
	last := sent.text("last", "24h")
	return html.Div(
		html.Class("line"),
		html.Div(html.Class("field"), html.Label(html.For("last"), html.T("ui.trunks.preview.last")), html.Select(html.ID("last"), html.Name("last"),
			html.Option(html.Value("1h"), html.If(last == "1h", html.Selected), html.T("ui.trunks.preview.hour")), html.Option(html.Value("24h"), html.If(last != "1h", html.Selected), html.T("ui.trunks.preview.day")))),
		html.Button(html.Type("submit"), html.ID("see"), html.FormAction(q.to(path+"/preview")), html.T("ui.trunks.preview")),
		html.Button(html.Type("submit"), html.ID("save"), html.Class("primary"), html.T("ui.preferences.save")),
		html.A(html.Class("button"), html.Href(q.to(path)), html.DataAttr("key", "Escape"), html.Icon("left"), back),
	)
}

func numbersPage(q *request) error { return q.numbersView(http.StatusOK, nil, nil) }

func (q *request) numbersView(status int, sent *typed, p *api.Preview) error {
	d := q.InUse().Document()
	return q.show(status, view{title: html.T("ui.numbers.title"), body: []html.Part{
		q.unsaved(sent, html.T("ui.numbers.kept")), q.preview(p),
		html.Form(
			html.Class("card body form"), html.ID("numbers-form"), html.Method("post"), html.Action(q.to("/numbers")), hidden("version", q.shownVersion(sent)), hidden("of", "numbers"),
			html.P(html.Class("secondary"), html.T("ui.numbers.about")),
			q.lines("numbers", html.T("ui.numbers.rules"), html.T("ui.trunks.numbers.about"), written(d.Numbers, writeNumberRule), sent),
			q.lines("destinations", html.T("ui.numbers.destinations"), html.T("ui.numbers.destinations.about"), written(d.Destinations, writeDestination), sent), q.groupsOfAlerts(),
			q.previewButtons(sent, "/trunks", html.T("ui.trunks.back")),
		),
	}})
}

// changed is the document that a form of trunks asks for, and says where in
// the form an error of it is.
func (q *request) changed() (next *definitions.Document, places map[string]func(string) string, err error) {
	d, f := q.InUse().Document().Clone(), q.form
	if f.Get("of") == "numbers" {
		n, g := readLines("numbers", f.Get("numbers"), readNumberRule), readLines("destinations", f.Get("destinations"), readDestination)
		d.Numbers, d.Destinations = n.list, g.list
		return d, map[string]func(string) string{"numbers": n.place, "destinations": g.place}, append(n.wrong, g.wrong...).Err()
	}
	name := f.Get("trunk")
	i := trunkAt(d, name)
	if f.Has("remove") {
		if i < 0 {
			return nil, nil, errcode.New(errcode.DefinitionNotFound, name)
		}
		d.Trunks = slices.Delete(d.Trunks, i, i+1)
		d.Overrides = slices.DeleteFunc(d.Overrides, func(o definitions.Override) bool { return o.Scope.Trunk == name })
		if delete(d.Metrics.Trunks, name); len(d.Metrics.Trunks) == 0 {
			d.Metrics.Trunks = nil
		}
		for i := range d.Tenants {
			d.Tenants[i].Trunks = slices.DeleteFunc(d.Tenants[i].Trunks, func(x string) bool { return x == name })
		}
		return d, nil, nil
	}
	m, n := readLines("addresses", f.Get("addresses"), readMatch), readLines("numbers", f.Get("numbers"), readNumberRule)
	wrong := append(m.wrong, n.wrong...)
	t := definitions.Trunk{Name: cmp.Or(name, strings.TrimSpace(f.Get("name"))), Label: strings.TrimSpace(f.Get("label")), Matches: m.list, Numbers: n.list, EarlyMediaExpected: f.Has("early")}
	if !f.Has("enabled") {
		t.Enabled = new(false)
	}
	if s := strings.TrimSpace(f.Get("priority")); s != "" {
		p, err := strconv.Atoi(s)
		if err != nil {
			wrong = append(wrong, definitions.Error{Path: "priority", Key: i18n.Key("definitions.error.whole"), Args: []any{0, definitions.MaxPriority}})
		}
		if p != definitions.DefaultPriority {
			t.Priority = &p
		}
	}
	if i < 0 {
		i = len(d.Trunks)
		d.Trunks = append(d.Trunks, t)
	} else {
		d.Trunks[i] = t
	}
	path := fmt.Sprintf("trunks[%d].", i)
	same := func(field string) func(string) string { return func(rest string) string { return field + rest } }
	return d, map[string]func(string) string{path + "matches": m.place, path + "numbers": n.place, path + "name": same("name"), path + "label": same("label"), path + "priority": same("priority")}, wrong.Err()
}

// located gives the errors of a document the place in the form where they
// are.
func located(err error, places map[string]func(string) string) error {
	list, ok := errors.AsType[definitions.Errors](err)
	if !ok || places == nil {
		return err
	}
	return inForm(list, places).Err()
}

func (q *request) trunkForm(status int, sent *typed, p *api.Preview) error {
	if q.form.Get("of") == "numbers" {
		return q.numbersView(status, sent, p)
	}
	return q.trunkView(status, q.form.Get("trunk"), sent, p)
}

func saveTrunks(q *request) error {
	next, places, err := q.changed()
	if err == nil {
		err = located(q.change(next), places)
	}
	if err != nil {
		return q.notChanged(err, func(status int, sent *typed) error { return q.trunkForm(status, sent, nil) })
	}
	to := q.to("/trunks")
	if q.form.Get("of") == "numbers" {
		to = q.to("/numbers")
	}
	return q.redirect(to.With("saved", "1"))
}

func previewTrunks(q *request) error {
	next, places, err := q.changed()
	var p *api.Preview
	if err == nil {
		p, err = q.PreviewDefinitions(next, q.form.Get("last"))
		err = located(err, places)
	}
	if err != nil {
		return q.notChanged(err, func(status int, sent *typed) error { return q.trunkForm(status, sent, nil) })
	}
	return q.trunkForm(http.StatusOK, &typed{values: q.form}, p)
}

// preview is what a form would do with recent calls.
func (q *request) preview(p *api.Preview) html.Node {
	if p == nil {
		return html.Group()
	}
	f := q.format
	n := func(v int) string { return f.Number(int64(v)) }
	said := []html.Part{html.P(html.ID("looked"), html.T("ui.trunks.preview.looked", n(p.Stored), f.Time(p.Range.From), n(p.Live)))}
	say := func(yes bool, t html.Text) {
		if yes {
			said = append(said, html.P(html.Class("secondary"), t))
		}
	}
	say(p.More, html.T("ui.trunks.preview.newest"))
	say(p.Details > 0 || p.NotRead > 0, html.T("ui.trunks.preview.headers", n(p.Details), n(p.NotRead)))
	say(p.Withheld, html.T("ui.trunks.preview.withheld"))
	row := func(x *api.PreviewTrunk, name html.Node) html.Node {
		return html.Tr(
			html.DataAttr("preview", cmp.Or(x.Name, "none")), html.Td(name), html.Td(html.Class("number"), html.Data(n(x.Calls))), html.Td(html.Class("number"), html.Data(f.Percent(x.Share))),
			html.Td(html.Class("number"), html.Data(n(x.Before))), html.Td(html.Class("number"), html.Data(n(x.Changed))),
			html.Td(html.Each(x.Samples, func(s api.PreviewNumber) html.Node {
				side := html.T("ui.call.caller")
				if s.Side == definitions.SideCallee {
					side = html.T("ui.call.callee")
				}
				return html.Div(html.Class("caption"), side, html.Data(": "), html.Code(html.Data(s.Before+" → "+s.After)))
			})),
		)
	}
	rows := make([]html.Part, 0, len(p.Trunks)+1)
	for i := range p.Trunks {
		rows = append(rows, row(&p.Trunks[i], html.Data(p.Trunks[i].Name)))
	}
	rows = append(rows, row(&p.Without, html.T("ui.trunks.without")))
	parts := []html.Part{
		html.Class("card"), html.ID("preview"), html.Role("status"), html.Header(html.H2(html.ID("preview-title"), html.T("ui.trunks.preview.title"))), html.Div(append([]html.Part{html.Class("body form")}, said...)...),
		html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "preview-title"), html.Table(
			html.Aria("labelledby", "preview-title"),
			html.THead(html.Tr(col(html.T("ui.trunks.trunk")), colNumber(html.T("ui.trunks.preview.calls")), colNumber(html.T("ui.trunks.preview.share")), colNumber(html.T("ui.trunks.preview.before")), colNumber(html.T("ui.trunks.preview.changed")), col(html.T("ui.trunks.preview.samples")))),
			html.TBody(rows...),
		)),
	}
	if len(p.Overlaps) > 0 {
		parts = append(parts, html.Div(html.Class("body form"), html.H3(html.T("ui.trunks.preview.overlaps")), html.P(html.Class("secondary"), html.T("ui.trunks.preview.overlaps.about")),
			html.Ul(html.ID("overlaps"), html.Class("outcomes"), html.Each(p.Overlaps, func(o api.PreviewOverlap) html.Node {
				side := html.T("ui.trunks.incoming")
				if o.Side == "out" {
					side = html.T("ui.trunks.outgoing")
				}
				return html.Li(html.T("ui.trunks.preview.overlap", strings.Join(o.Trunks, ", "), side.In(q.loc), n(o.Calls)))
			}))))
	}
	if len(p.Destinations) > 0 {
		parts = append(parts, html.Div(html.Class("body form"), html.H3(html.T("ui.numbers.destinations")),
			html.Ul(html.ID("groups"), html.Class("outcomes"), html.Each(p.Destinations, func(x api.PreviewDestination) html.Node {
				return html.Li(html.T("ui.trunks.preview.group", x.Name, n(x.Calls)))
			}))))
	}
	return html.Div(parts...)
}
