// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"net/http"
	"net/url"
	"strconv"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The providers of accounts and what each of their groups gives (008 FR-017,
// FR-018). Where a provider is and its credentials are in the configuration
// file, and are never shown.

var (
	newMappingFields    = []string{"provider", "group", "role", "tenant", "trunk", "node"}
	changeMappingFields = []string{"version", "role", "tenant", "trunk", "node"}

	providerKinds  = map[string]string{api.ProviderOIDC: i18n.Key("ui.sso.kind.oidc"), api.ProviderLDAP: i18n.Key("ui.sso.kind.ldap")}
	providerStates = map[string]string{
		api.ProviderUnknown: i18n.Key("ui.sso.state.unknown"), api.ProviderAnswers: i18n.Key("ui.sso.state.answers"), api.ProviderSilent: i18n.Key("ui.sso.state.silent"),
	}
)

func ssoPage(q *request) error {
	var result html.Part
	if id := q.params.Get("trial"); id != "" {
		provider, x, err := q.Trial(id)
		if err != nil {
			return err
		}
		if x == nil {
			result = html.Div(html.ID("result"), notice("", "search", html.P(html.T("ui.sso.trial.over"))))
		} else {
			result = q.wouldBeGiven(provider, x)
		}
	}
	v := url.Values{}
	if g := q.params.Get("group"); g != "" {
		v.Set("group", g)
		v.Set("provider", q.params.Get("provider"))
	}
	return q.ssoView(v, result, nil)
}

// ssoView is the page. v is the form of a new mapping, open when it has
// something.
func (q *request) ssoView(v url.Values, result html.Part, why *api.Refusal) error {
	status := http.StatusOK
	var said html.Part = q.saved(html.T("ui.users.saved"))
	if why != nil {
		status, said = why.Status, html.Div(html.ID("why"), html.Role("alert"), q.why(why))
	}
	list := q.Caller.Providers()
	body := []html.Part{q.accessPages(), said, result, q.providersCard(list)}
	if mappings := q.Mappings(); len(list) > 0 || len(mappings) > 0 {
		body = append(body, q.mappingsCard(list, mappings, v))
	}
	return q.show(status, view{title: html.T("ui.sso.title"), body: body})
}

func (q *request) providersCard(list []api.Provider) html.Node {
	head := html.Header(html.H2(html.ID("providers-title"), html.T("ui.sso.providers")))
	if len(list) == 0 {
		return html.Div(html.Class("card"), head, html.Div(html.Class("body form"), html.P(html.ID("no-providers"), html.T("ui.sso.none")), html.P(html.Class("secondary"), html.T("ui.sso.none.how"))))
	}
	f := q.format
	return html.Div(html.Class("card"), head, html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "providers-title"), html.Table(
		html.ID("providers"), html.Aria("labelledby", "providers-title"),
		html.THead(html.Tr(col(html.T("ui.sso.provider")), col(html.T("ui.sso.kind")), col(html.T("ui.sso.state")), col(html.T("ui.sso.checked")), col(html.T("ui.sso.test")))),
		html.TBody(html.Each(list, func(p api.Provider) html.Node {
			state := []html.Part{html.Span(html.Class("dot" + map[bool]string{false: " off"}[p.State == api.ProviderAnswers])), html.Data(" "), html.T(providerStates[p.State])}
			if p.Since != nil {
				state = append(state, html.Span(html.Class("caption block"), html.T("ui.sso.since", f.Time(*p.Since))))
			}
			if p.Error != nil {
				state = append(state, html.Span(html.Class("caption block limits"), html.Data(*p.Error)))
			}
			return html.Tr(
				html.Td(html.B(html.Data(p.Label)), html.If(p.Label != p.Name, html.Span(html.Class("caption block"), html.Data(p.Name)))), html.Td(html.T(providerKinds[p.Kind])),
				html.Td(state...), html.Td(html.Class("time"), known(p.CheckedAt, f.Time)), html.Td(q.testForms(&p)),
			)
		})),
	)))
}

// testForms ask a provider now, or what a person would get: by name in a
// directory, or signing in as them.
func (q *request) testForms(p *api.Provider) html.Node {
	act := html.Action(q.to("/sso-providers/{name}/test", p.Name))
	of := html.Span(html.Class("unseen"), html.Data(" "+p.Label))
	if p.Kind == api.ProviderOIDC {
		return html.Div(
			html.Class("actions"), html.Form(html.Method("post"), act, html.Button(html.Type("submit"), html.T("ui.sso.test.now"), of)),
			html.A(html.Class("button"), html.Href(q.to("/sso/{name}", p.Name).With("trial", "1")), html.T("ui.sso.trial"), of),
		)
	}
	id := "test-" + p.Name
	return html.Form(
		html.Class("line"), html.Method("post"), act,
		html.Label(html.Class("unseen"), html.For(id), html.T("ui.sso.test.name", p.Label)),
		html.Input(html.ID(id), html.Name("name"), html.Type("text"), html.AutoComplete("off"), html.MaxLength(256), html.Placeholder(html.T("ui.sso.test.person"))),
		html.Button(html.Type("submit"), html.T("ui.sso.test.now"), of),
	)
}

func testProvider(q *request) error {
	name := q.vars["name"]
	x, err := q.TestProvider(name, q.form.Get("name"))
	if err != nil {
		if errcode.Is(err, errcode.APINotFound) {
			return err
		}
		return q.ssoView(nil, nil, new(q.refusal(err)))
	}
	label := q.ProviderLabel(name)
	switch {
	case x.Person != nil:
		return q.ssoView(nil, q.wouldBeGiven(name, x.Person), nil)
	case x.Error != nil:
		return q.ssoView(nil, html.Div(html.ID("result"), html.Role("status"), notice("", "error", html.P(html.T("ui.sso.test.silent", label)), html.P(html.Class("caption"), html.Data(*x.Error)))), nil)
	case x.Found != nil:
		return q.ssoView(nil, html.Div(html.ID("result"), html.Role("status"), notice("", "search", html.P(html.T("ui.sso.test.nobody", q.form.Get("name"), label)))), nil)
	}
	return q.ssoView(nil, html.Div(html.ID("result"), html.Role("status"), notice("", "ok", html.P(html.T("ui.sso.test.answers", label)))), nil)
}

// wouldBeGiven says what somebody would get. A group without a mapping leads
// to the form of a new one.
func (q *request) wouldBeGiven(provider string, x *api.WouldBeGiven) html.Node {
	have := map[string]bool{}
	for _, m := range q.Mappings() {
		if m.Provider == provider {
			have[m.Group] = true
		}
	}
	groups := html.Node(html.P(html.T("ui.sso.no_groups")))
	if len(x.Groups) > 0 {
		groups = html.Ul(html.ID("groups"), html.Class("checks"), html.Each(x.Groups, func(g string) html.Node {
			var add html.Part = html.Span(html.Class("caption"), html.Data(" "), html.T("ui.sso.mapped"))
			if !have[g] {
				add = html.Group(html.Data(" "), html.A(html.Href(q.to("/sso").With("provider", provider).With("group", g).At("add")), html.T("ui.sso.map")))
			}
			return html.Li(html.Span(html.Code(html.Class("limits"), html.Data(g)), add))
		}))
	}
	what := []html.Part{html.P(html.B(html.T("ui.sso.outside")))}
	if len(x.Mappings) > 0 {
		what = []html.Part{html.Dl(html.Class("pairs"), pair("ui.users.roles", html.Data(q.roleNames(x.Roles))), pair("ui.users.limits", q.limitsText(&x.Limits)), pair("ui.roles.permissions", html.Data(joined(x.Permissions))))}
	}
	return html.Div(
		html.Class("card"), html.ID("result"), html.Header(html.H2(html.T("ui.sso.would", x.Name, q.ProviderLabel(provider)))),
		html.Div(append(append([]html.Part{html.Class("body form")}, what...), html.H3(html.T("ui.sso.groups")), groups, html.P(html.Class("caption"), html.T("ui.sso.nothing_made")))...),
	)
}

func (q *request) mappingsCard(list []api.Provider, mappings []api.Mapping, v url.Values) html.Node {
	head := []html.Part{html.H2(html.ID("mappings-title"), html.T("ui.sso.mappings"))}
	if len(list) > 0 {
		options := []html.Part{html.ID("provider"), html.Name("provider")}
		for _, p := range list {
			options = append(options, html.Option(html.Value(p.Name), html.If(v.Get("provider") == p.Name, html.Selected), html.Data(p.Label)))
		}
		head = append(head, html.Details(
			html.ID("add"), html.If(len(v) > 0, html.Open), html.Summary(html.Class("button"), html.Icon("plus"), html.T("ui.sso.add")),
			html.Form(
				html.Class("form"), html.ID("new-mapping"), html.Method("post"), html.Action(q.to("/sso-mappings")),
				html.Div(
					html.Class("line top"), html.Div(html.Class("field"), html.Label(html.For("provider"), html.T("ui.sso.provider")), html.Select(options...)),
					textField("group", html.T("ui.sso.group"), html.T("ui.sso.group.about"), v.Get("group"), html.Required, html.MaxLength(512)),
				),
				q.roleChecks(v, false), q.limitFields(v, false),
				html.P(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.sso.add.submit"))),
			),
		))
	}
	about := html.Div(html.Class("body"), html.P(html.Class("secondary"), html.T("ui.sso.mappings.about")))
	if len(mappings) == 0 {
		return html.Div(html.Class("card"), html.Header(head...), about, html.Div(html.Class("body"), html.P(html.ID("no-mappings"), html.T("ui.sso.mappings.none"))))
	}
	return html.Div(html.Class("card"), html.Header(head...), about, html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "mappings-title"), html.Table(
		html.ID("mappings"), html.Aria("labelledby", "mappings-title"),
		html.THead(html.Tr(col(html.T("ui.sso.group")), col(html.T("ui.sso.provider")), col(html.T("ui.users.roles")), col(html.T("ui.users.limits")), colNumber(html.T("ui.sso.people")))),
		html.TBody(html.Each(mappings, func(m api.Mapping) html.Node {
			return html.Tr(
				html.Td(html.Class("limits"), html.A(html.Href(q.to("/sso-mappings/{id}", m.ID)), html.B(html.Data(m.Group)))), html.Td(html.Data(q.ProviderLabel(m.Provider))),
				html.Td(html.Data(q.roleNames(m.Roles))), html.Td(html.Class("limits"), q.limitsText(&m.Limits)), html.Td(html.Class("number"), html.Data(q.format.Number(int64(m.Users)))),
			)
		})),
	)))
}

func createMapping(q *request) error {
	if _, err := q.CreateMapping(api.MappingRequest{Provider: q.form.Get("provider"), Group: q.form.Get("group"), Roles: q.form["role"], Limits: q.typedLimits()}); err != nil {
		return q.ssoView(q.form, nil, new(q.refusal(err)))
	}
	return q.done(q.to("/sso"))
}

func mappingPage(q *request) error { return q.mappingView(nil, nil) }

func (q *request) mappingView(sent url.Values, why *api.Refusal) error {
	m, err := q.Mapping(q.vars["id"])
	if err != nil {
		return err
	}
	status := http.StatusOK
	var said html.Part = q.saved(html.T("ui.users.saved"))
	if why != nil {
		status, said = why.Status, html.Div(html.ID("why"), html.Role("alert"), q.why(why), html.If(why.Error.Code == errcode.AccountChanged, html.P(html.A(html.Href(q.to("/sso-mappings/{id}", m.ID)), html.T("ui.users.again")))))
	}
	v := sent
	if v == nil {
		v = url.Values{"version": {strconv.Itoa(m.Version)}, "role": m.Roles, "tenant": m.Limits.Tenants, "trunk": m.Limits.Trunks, "node": m.Limits.Nodes}
	}
	people := q.format.Number(int64(m.Users))
	return q.show(status, view{title: html.T("ui.sso.mapping"), body: []html.Part{
		said,
		html.Form(
			html.Class("card"), html.ID("change-mapping"), html.Method("post"), html.Action(q.to("/sso-mappings/{id}", m.ID)), hidden("version", v.Get("version")),
			html.Header(html.H2(html.Data(m.Group)), html.A(html.Class("button"), html.Href(q.to("/sso")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.sso.title"))),
			html.Div(
				html.Class("body form"), html.Dl(html.Class("pairs"), pair("ui.sso.provider", html.Data(q.ProviderLabel(m.Provider))), pair("ui.sso.people", html.Data(people))),
				q.roleChecks(v, false), q.limitFields(v, false), html.P(html.Class("secondary"), html.T("ui.sso.change.about")),
				html.P(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.users.save"))),
			),
		),
		html.Div(html.Class("card"), html.Header(html.H2(html.T("ui.sso.delete"))), html.Div(
			html.Class("body form"), html.P(html.Class("secondary"), html.T("ui.sso.delete.about", people)),
			html.Form(html.Method("post"), html.Action(q.to("/sso-mappings/{id}/delete", m.ID)), html.Button(html.Type("submit"), html.ID("delete"), html.T("ui.sso.delete"))),
		)),
	}})
}

func changeMapping(q *request) error {
	id := q.vars["id"]
	version, err := strconv.Atoi(q.form.Get("version"))
	if err != nil {
		return invalid("version is not a number")
	}
	if _, err := q.ChangeMapping(id, api.MappingChange{Roles: q.form["role"], Limits: q.typedLimits(), Version: cmp.Or(version, -1)}); err != nil {
		if errcode.Is(err, errcode.APINotFound) {
			return err
		}
		return q.mappingView(q.form, new(q.refusal(err)))
	}
	return q.done(q.to("/sso-mappings/{id}", id))
}

func deleteMapping(q *request) error {
	if _, err := q.DeleteMapping(q.vars["id"]); err != nil {
		return err
	}
	return q.done(q.to("/sso"))
}
