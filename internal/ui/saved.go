// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/query"
	"github.com/peker-cloud/aztarn/internal/search/saved"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// Saved searches (FR-012). One is opened with its ID, which stays in the
// address beside the query and the range that it stood for at that moment.

// savedInSidebar is how many the sidebar has. The empty search has them all.
const savedInSidebar = 20

// savedFields are those of the form of a saved search.
var savedFields = []string{"name", "q", "last", "from", "to", "shared", "role", "version"}

// openSaved leads to the results of a saved search. A query that this
// version does not accept leads to its explanation.
func (q *request) openSaved(id string) error {
	x, err := q.SavedSearch(id)
	if err != nil {
		return err
	}
	r, err := rangeOf(x).Parse(q.s.o.Clock.Now().Truncate(time.Second), 0)
	if err != nil {
		return err
	}
	return q.redirect(q.searched(x.Query, r.From, r.To))
}

func rangeOf(x *api.SavedSearch) query.RangeText {
	if x.Range.Last != nil {
		return query.RangeText{Last: *x.Range.Last}
	}
	return query.RangeText{From: x.Range.From.UTC().Format(time.RFC3339Nano), To: x.Range.To.UTC().Format(time.RFC3339Nano)}
}

// withSaved keeps the saved search in the address of another page of the
// search.
func (q *request) withSaved(a html.Address) html.Address {
	if id := q.params.Get("saved"); id != "" {
		return a.With("saved", id)
	}
	return a
}

// savedList is the part of the sidebar with the saved searches: those of the
// person first.
func (q *request) savedList() html.Part {
	if q.Caller == nil || q.monitoring() || !q.Who.Can(access.ViewCalls) {
		return nil
	}
	list := q.SavedNames()
	if len(list) == 0 {
		return nil
	}
	slices.SortStableFunc(list, func(a, b saved.Search) int {
		x, y := q.owns(string(a.Owner.Kind), a.Owner.ID), q.owns(string(b.Owner.Kind), b.Owner.ID)
		switch {
		case x && !y:
			return -1
		case y && !x:
			return 1
		}
		return 0
	})
	all := len(list)
	list = list[:min(all, savedInSidebar)]
	return html.Nav(
		html.Class("lists"), html.Aria("labelledby", "saved-title"), html.H2(html.ID("saved-title"), html.T("ui.saved.list")),
		html.Ul(html.ID("saved"), html.Each(list, func(x saved.Search) html.Node {
			link := []html.Part{html.Href(q.to("/search").With("saved", x.ID)), html.Icon("search"), html.Span(html.Data(x.Name))}
			if x.ID == q.params.Get("saved") {
				link = append(link, html.Aria("current", "page"))
			}
			if !q.owns(string(x.Owner.Kind), x.Owner.ID) {
				link = append(link, html.Span(html.Class("caption"), html.T("ui.saved.by", x.Owner.Name)))
			}
			return html.Li(html.A(link...))
		})),
		html.If(all > len(list), html.P(html.Class("caption"), html.A(html.Href(q.to("/search").At("all-saved")), html.T("ui.saved.all", q.format.Number(int64(all)))))),
	)
}

func (q *request) owns(kind, id string) bool {
	who, _ := q.Who.Holder()
	return who == access.Ref{Kind: access.Kind(kind), ID: id}
}

// savedTable has every saved search, for who opens the search without
// anything to search.
func (q *request) savedTable() html.Node {
	list := q.SavedSearches().SavedSearches
	if len(list) == 0 {
		return html.Group()
	}
	return html.Div(
		html.Class("card"), html.ID("all-saved"), html.Header(html.H2(html.ID("saved-count"), html.T("ui.saved.list"))),
		html.Div(html.Class("scroll"), html.Table(
			html.Class("wrap"), html.Aria("labelledby", "saved-count"),
			html.THead(html.Tr(
				html.Th(html.Scope("col"), html.T("ui.saved.name")), html.Th(html.Scope("col"), html.T("ui.saved.query")), html.Th(html.Scope("col"), html.T("ui.search.range")),
				html.Th(html.Scope("col"), html.T("ui.saved.owner")), html.Th(html.Scope("col"), html.T("ui.saved.seen_by")), html.Th(html.Scope("col"), html.T("ui.saved.changed")),
			)),
			html.TBody(html.DataAttr("list", ""), html.Each(list, func(x api.SavedSearch) html.Node {
				cannot := html.Part(nil)
				if x.Error != nil {
					cannot = html.Span(html.Class("caption"), html.Data(" "), html.T("ui.saved.cannot", x.Error.Code))
				}
				return html.Tr(
					html.DataAttr("row", x.ID),
					html.Td(html.A(html.Href(q.to("/search").With("saved", x.ID)), html.Data(x.Name)), cannot),
					html.Td(queryText(x.Query)), html.Td(q.savedRange(&x)), html.Td(html.Data(x.Owner.Name)), html.Td(q.seenBy(&x)),
					html.Td(html.Class("time"), html.Data(q.format.Time(x.UpdatedAt))),
				)
			})),
		)),
	)
}

// queryText is a query as it was written, or that it has no conditions.
func queryText(text string) html.Node {
	if strings.TrimSpace(text) == "" {
		return html.T("ui.saved.every_call")
	}
	return html.Code(html.Data(text))
}

func (q *request) savedRange(x *api.SavedSearch) html.Text {
	if x.Range.Last != nil {
		return html.T("ui.saved.last", *x.Range.Last)
	}
	return html.T("ui.saved.fixed", q.format.Time(*x.Range.From), q.format.Time(*x.Range.To))
}

func (q *request) seenBy(x *api.SavedSearch) html.Text {
	if x.Shared {
		return html.T("ui.saved.seen_by.all")
	}
	names := q.SharedWith()
	var with []string
	for _, id := range x.Roles {
		if name := names[id]; name != "" {
			with = append(with, name)
		}
	}
	switch {
	case len(with) > 0:
		return html.T("ui.saved.seen_by.roles", strings.Join(with, ", "))
	case len(x.Roles) > 0: // their owner no longer has them
		return html.T("ui.saved.seen_by.other_roles")
	}
	return html.T("ui.saved.seen_by.owner")
}

// savedForm is what the form of a saved search has. Without an ID it makes a
// new one.
type savedForm struct {
	id, name, text string
	version        int
	last           string // the relative range that it offers; empty without one
	from, to       string // the fixed one, in UTC
	fixed, shared  bool
	roles          []string // IDs
}

// onScreen are the values of the search that the page shows. It is relative
// when it ends now, as it does after somebody chose the last hours.
func (q *request) onScreen(text string, rng query.RangeText) savedForm {
	v := savedForm{text: text, last: rng.Last}
	if from, to, ok := moments(rng); ok {
		v.from, v.to, v.last = rng.From, rng.To, query.LastText(to.Sub(from))
		v.fixed = q.s.o.Clock.Now().Sub(to).Abs() > time.Minute
	}
	return v
}

// savedCard says which saved search is open, and what can be done with it.
func (q *request) savedCard(text string, rng query.RangeText) html.Node {
	id := q.params.Get("saved")
	if id == "" {
		return html.Group()
	}
	x, err := q.SavedSearch(id)
	if err != nil { // the address of somebody else, or it was deleted: what it stood for is here
		return html.Group()
	}
	change, remove := q.MaySavedSearch(id)
	v := q.onScreen(text, rng)
	v.id, v.name, v.shared, v.roles, v.version = x.ID, x.Name, x.Shared, x.Roles, x.Version
	same := text == x.Query
	if x.Range.Last != nil {
		v.fixed = false
		if d, _ := query.Last(*x.Range.Last); v.last == "" || v.last == query.LastText(d) {
			v.last = *x.Range.Last
		} else {
			same = false
		}
	} else {
		v.fixed = true
		r := rangeOf(x)
		if v.from == "" {
			v.from, v.to = r.From, r.To
		}
		same = same && v.from == r.From && v.to == r.To
	}
	deleted := html.T("ui.saved.delete.private")
	switch {
	case x.Shared:
		deleted = html.T("ui.saved.delete.shared")
	case len(x.Roles) > 0:
		deleted = html.T("ui.saved.delete.roles")
	}
	return html.Div(html.Class("card"), html.ID("saved-search"), html.Header(
		html.H2(html.Data(x.Name)),
		html.Span(html.Class("caption"), html.T("ui.saved.about", q.savedRange(x), x.Owner.Name, q.seenBy(x))),
		html.If(!same, html.Span(html.ID("not-saved"), html.Class("badge"), html.T("ui.saved.not_same"))),
		html.If(!same, html.A(html.Class("button"), html.Href(q.to("/search").With("saved", x.ID)), html.T("ui.saved.as_saved"))),
		html.If(change, html.Details(html.ID("change-saved"), html.Summary(html.Class("button"), html.Icon("save"), html.T("ui.saved.change")), q.savedFields(&v, "change"))),
		html.If(remove, html.Details(
			html.ID("delete-saved"), html.Summary(html.Class("button"), html.Icon("trash"), html.T("ui.saved.delete")),
			html.Form(
				html.Class("line"), html.Method("post"), html.Action(q.to("/saved-searches/{id}/delete", x.ID)),
				html.P(deleted),
				html.Button(html.Type("submit"), html.Class("danger"), html.T("ui.saved.delete.yes")),
			),
		)),
	))
}

// saveThis is the button that saves the results of the page as a new search.
func (q *request) saveThis(text string, rng query.RangeText) html.Node {
	v := q.onScreen(text, rng)
	title := html.T("ui.saved.save")
	if q.params.Has("saved") {
		title = html.T("ui.saved.save_new")
	}
	return html.Details(html.ID("save"), html.Summary(html.Class("button"), html.Icon("save"), title), q.savedFields(&v, "new"))
}

func (q *request) savedFields(v *savedForm, prefix string) html.Node {
	to := q.to("/saved-searches")
	if v.id != "" {
		to = q.to("/saved-searches/{id}", v.id)
	}
	hidden := func(name, value string) html.Node {
		return html.Input(html.Type("hidden"), html.Name(name), html.Value(value))
	}
	var periods []html.Part
	if v.last != "" {
		periods = append(periods, html.Option(html.Value(v.last), html.If(!v.fixed, html.Selected), html.T("ui.saved.last", v.last)))
	}
	if from, end, ok := moments(query.RangeText{From: v.from, To: v.to}); ok {
		periods = append(periods, html.Option(html.Value(""), html.If(v.fixed || v.last == "", html.Selected), html.T("ui.saved.fixed", q.format.Time(from), q.format.Time(end))))
	}
	return html.Form(
		html.Class("form"), html.Method("post"), html.Action(to),
		hidden("q", v.text), hidden("from", v.from), hidden("to", v.to), html.If(v.id != "", hidden("version", strconv.Itoa(v.version))),
		html.P(html.T("ui.saved.what"), html.Data(" "), queryText(v.text)),
		html.Div(
			html.Class("line"),
			html.Div(html.Class("field"), html.Label(html.For(prefix+"-name"), html.T("ui.saved.name")),
				html.Input(html.ID(prefix+"-name"), html.Name("name"), html.Type("text"), html.Value(v.name), html.AutoComplete("off"), html.Required, html.MaxLength(saved.MaxName))),
			html.Div(html.Class("field"), html.Label(html.For(prefix+"-last"), html.T("ui.search.range")),
				html.Select(append([]html.Part{html.ID(prefix + "-last"), html.Name("last")}, periods...)...)),
			html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("shared"), html.Value("1"), html.If(v.shared, html.Checked)), html.T("ui.saved.shared")),
			q.sharedRoles(v.roles),
			html.If(!q.SeesEverything(), html.P(html.Class("caption"), html.T("ui.saved.reach"))),
			html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.saved.submit")),
		),
	)
}

// sharedRoles are the check boxes of the roles with which a search can be
// shared. One that it already has stays when its owner no longer has it.
func (q *request) sharedRoles(chosen []string) html.Node {
	names := q.SharedWith()
	for _, id := range chosen {
		if names[id] == "" {
			names[id] = id
		}
	}
	if len(names) == 0 {
		return html.Group()
	}
	ids := slices.SortedFunc(maps.Keys(names), func(a, b string) int { return cmp.Or(strings.Compare(names[a], names[b]), strings.Compare(a, b)) })
	return html.FieldSet(html.Legend(html.T("ui.saved.roles")), html.Ul(html.Class("checks"), html.Each(ids, func(id string) html.Node {
		return html.Li(html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("role"), html.Value(id), html.If(slices.Contains(chosen, id), html.Checked)), html.Data(names[id])))
	})))
}

// sentSaved reads the form.
func (q *request) sentSaved() (v savedForm, in api.SavedSearchRequest) {
	f := q.form
	v = savedForm{
		id: q.vars["id"], name: strings.TrimSpace(f.Get("name")), text: f.Get("q"), last: f.Get("last"), from: f.Get("from"), to: f.Get("to"), fixed: f.Get("last") == "", shared: f.Get("shared") != "", roles: f["role"],
	}
	in = api.SavedSearchRequest{Name: v.name, Query: v.text, Last: v.last, Shared: v.shared, Roles: v.roles}
	if v.fixed {
		in.From, in.To = v.from, v.to
	}
	return v, in
}

func createSaved(q *request) error {
	v, in := q.sentSaved()
	x, err := q.CreateSavedSearch(in)
	if err != nil {
		return q.notSaved(&v, err)
	}
	return q.showSaved(&v, x.ID)
}

func changeSaved(q *request) error {
	v, in := q.sentSaved()
	var err error
	if v.version, err = strconv.Atoi(q.form.Get("version")); err != nil {
		return invalid("version is not a number")
	}
	x, err := q.ChangeSavedSearch(v.id, api.SavedSearchChange{SavedSearchRequest: in, Version: v.version})
	if err != nil {
		return q.notSaved(&v, err)
	}
	return q.showSaved(&v, x.ID)
}

// showSaved goes back to the results that were on the screen.
func (q *request) showSaved(v *savedForm, id string) error {
	if from, to, ok := moments(query.RangeText{From: v.from, To: v.to}); ok {
		return q.redirect(q.searched(v.text, from, to).With("saved", id))
	}
	return q.redirect(q.to("/search").With("saved", id))
}

func deleteSaved(q *request) error {
	if _, err := q.DeleteSavedSearch(q.vars["id"]); err != nil {
		return err
	}
	return q.redirect(q.to("/search"))
}

// notSaved explains why a search was not saved. What was typed stays in the
// form. After a change of somebody else it says how the search is now, and
// the form replaces that.
func (q *request) notSaved(v *savedForm, err error) error {
	if errcode.Is(err, errcode.APINotFound) || errcode.Is(err, errcode.APIUnauthenticated) {
		return err
	}
	x := q.refusal(err)
	if v.last == "" {
		if from, to, ok := moments(query.RangeText{From: v.from, To: v.to}); ok {
			v.last = query.LastText(to.Sub(from))
		}
	}
	parts := []html.Part{html.Class("card body form")}
	if x.Error.Code == errcode.SavedSearchChanged {
		now, err := q.SavedSearch(v.id)
		if err != nil {
			return err
		}
		v.version = now.Version
		parts = append(parts, html.Div(
			html.ID("now"), html.H2(html.T("ui.saved.now")),
			html.P(html.Data(now.Name+": "), queryText(now.Query)), html.P(html.Class("caption"), html.T("ui.saved.about", q.savedRange(now), now.Owner.Name, q.seenBy(now))),
		), html.H2(html.T("ui.saved.replace")))
	}
	return q.show(x.Status, view{title: html.T("ui.saved.title"), body: []html.Part{
		html.Div(html.ID("why"), html.Role("alert"), q.why(&x)),
		html.Div(append(parts, q.savedFields(v, "sent"))...),
	}})
}
