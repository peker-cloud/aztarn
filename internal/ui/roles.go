// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The roles (008 FR-008): what each one allows, who has it, and making one
// like another. Those of Aztarn cannot be changed.

var (
	newRoleFields    = []string{"name", "permission", "second_factor"}
	changeRoleFields = append([]string{"version"}, newRoleFields...)
	roleLists        = []string{"permission"}
)

// permissionGroups has every permission once, in the order of the page.
var permissionGroups = []struct {
	title string
	list  []access.Permission
}{
	{i18n.Key("ui.roles.group.calls"), []access.Permission{access.ViewCalls, access.ViewRaw, access.DeepSearch, access.ListenAudio}},
	{i18n.Key("ui.roles.group.analysis"), []access.Permission{access.Acknowledge, access.ManageCorrelation, access.ManageRules}},
	{i18n.Key("ui.roles.group.alerts"), []access.Permission{access.SilenceAlerts, access.ManageAlerts}},
	{i18n.Key("ui.roles.group.installation"), []access.Permission{access.ManageNodes, access.ManageSettings}},
	{i18n.Key("ui.roles.group.access"), []access.Permission{access.ManageUsers, access.ViewAudit}},
	{i18n.Key("ui.roles.group.programs"), []access.Permission{access.SendPairs}},
}

// permissionAbout says what each permission allows.
var permissionAbout = map[access.Permission]string{
	access.ViewCalls: i18n.Key("ui.permission.calls_view"), access.ViewRaw: i18n.Key("ui.permission.calls_view_raw"), access.DeepSearch: i18n.Key("ui.permission.deep_search"),
	access.ListenAudio: i18n.Key("ui.permission.audio_listen"), access.Acknowledge: i18n.Key("ui.permission.findings_acknowledge"), access.ManageCorrelation: i18n.Key("ui.permission.correlation_manage"),
	access.ManageRules: i18n.Key("ui.permission.rules_manage"), access.ManageNodes: i18n.Key("ui.permission.nodes_manage"), access.ManageSettings: i18n.Key("ui.permission.settings_manage"),
	access.ManageUsers: i18n.Key("ui.permission.users_manage"), access.ViewAudit: i18n.Key("ui.permission.audit_view"), access.SendPairs: i18n.Key("ui.permission.correlation_send"),
	access.ManageAlerts: i18n.Key("ui.permission.alerts_manage"), access.SilenceAlerts: i18n.Key("ui.permission.alerts_silence"),
}

// permissionText is what a permission allows, its name in the API, and what
// has to be known before giving it.
func permissionText(p access.Permission) html.Node {
	about := []html.Part{html.Class("caption block"), html.Code(html.Data(string(p)))}
	var needs []string
	for _, x := range access.Missing(nil, p) {
		if x != p {
			needs = append(needs, string(x))
		}
	}
	if len(needs) > 0 {
		about = append(about, html.Data(" · "), html.T("ui.roles.needs", strings.Join(needs, ", ")))
	}
	if access.OfInstallation(p) {
		about = append(about, html.Data(" · "), html.T("ui.roles.whole"))
	}
	return html.Span(html.T(permissionAbout[p]), html.Span(about...))
}

func rolesPage(q *request) error {
	v := url.Values{}
	if id := q.params.Get("like"); id != "" {
		r, err := q.Role(id)
		if err != nil {
			return err
		}
		v = roleForm(r)
		v.Set("name", html.T("ui.roles.like", q.roleName(r)).In(q.loc))
	}
	return q.rolesView(v, nil)
}

func roleForm(r *api.Role) url.Values {
	v := url.Values{"name": {r.Name}, "version": {strconv.Itoa(r.Version)}}
	for _, p := range r.Permissions {
		v.Add("permission", string(p))
	}
	if r.SecondFactor {
		v.Set("second_factor", "1")
	}
	return v
}

func (q *request) rolesView(v url.Values, why *api.Refusal) error {
	status := http.StatusOK
	var said html.Part = q.saved(html.T("ui.users.saved"))
	if why != nil {
		status, said = why.Status, html.Div(html.ID("why"), html.Role("alert"), q.why(why))
	}
	add := html.Details(
		html.ID("add"), html.If(len(v) > 0, html.Open), html.Summary(html.Class("button"), html.Icon("plus"), html.T("ui.roles.add")),
		html.Form(
			html.Class("form"), html.ID("new-role"), html.Method("post"), html.Action(q.to("/roles")), q.roleFields(v),
			html.P(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.roles.add.submit"))),
		),
	)
	table := html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "roles-title"), html.Table(
		html.ID("roles"), html.Aria("labelledby", "roles-title"),
		html.THead(html.Tr(col(html.T("ui.roles.name")), col(html.T("ui.roles.permissions")), col(html.T("ui.users.factor")), col(html.T("ui.roles.people")))),
		html.TBody(html.Each(q.Roles().Roles, func(r api.Role) html.Node {
			about := html.T("ui.roles.own")
			if r.BuiltIn {
				about = html.T("ui.roles.built_in")
			}
			return html.Tr(
				html.Td(html.A(html.Href(q.to("/roles/{id}", r.ID)), html.B(html.Data(q.roleName(&r)))), html.Span(html.Class("caption block"), about)),
				html.Td(html.Class("limits"), html.Data(joined(r.Permissions))), html.Td(q.required(r.SecondFactor)), html.Td(html.Data(q.format.Number(int64(r.Users)))),
			)
		})),
	))
	return q.show(status, view{title: html.T("ui.roles.title"), body: []html.Part{
		q.accessPages(), said, html.Div(html.Class("card"), html.Header(html.H2(html.ID("roles-title"), html.T("ui.roles.title")), add), table),
	}})
}

func joined(l []access.Permission) string {
	out := make([]string, len(l))
	for i, p := range l {
		out[i] = string(p)
	}
	return strings.Join(out, ", ")
}

func (q *request) required(on bool) html.Node {
	if on {
		return html.T("ui.roles.factor.required")
	}
	return html.T("ui.roles.factor.optional")
}

func (q *request) roleFields(v url.Values) html.Node {
	return html.Group(
		textField("name", html.T("ui.roles.name"), html.T("ui.roles.name.about"), v.Get("name"), html.Required, html.MaxLength(64)),
		html.Each(permissionGroups, func(g struct {
			title string
			list  []access.Permission
		},
		) html.Node {
			return html.FieldSet(html.Legend(html.T(g.title)), html.Ul(html.Class("checks"), html.Each(g.list, func(p access.Permission) html.Node {
				return html.Li(html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("permission"), html.Value(string(p)), html.If(slices.Contains(v["permission"], string(p)), html.Checked)), permissionText(p)))
			})))
		}),
		html.Label(
			html.Class("check"), html.Input(html.Type("checkbox"), html.Name("second_factor"), html.Value("1"), html.If(v.Get("second_factor") != "", html.Checked)),
			html.Span(html.T("ui.roles.factor"), html.Span(html.Class("caption block"), html.T("ui.roles.factor.about"))),
		),
	)
}

func (q *request) typedRole() api.RoleRequest {
	r := api.RoleRequest{Name: strings.TrimSpace(q.form.Get("name")), SecondFactor: q.form.Get("second_factor") != ""}
	for _, p := range q.form["permission"] {
		r.Permissions = append(r.Permissions, access.Permission(p))
	}
	return r
}

func createRole(q *request) error {
	r, err := q.CreateRole(q.typedRole())
	if err != nil {
		return q.rolesView(q.form, new(q.refusal(err)))
	}
	return q.done(q.to("/roles/{id}", r.ID))
}

func rolePage(q *request) error { return q.roleView(nil, nil) }

// roleView is one role. sent is the form that was not accepted.
func (q *request) roleView(sent url.Values, why *api.Refusal) error {
	r, err := q.Role(q.vars["id"])
	if err != nil {
		return err
	}
	status := http.StatusOK
	var said html.Part = q.saved(html.T("ui.users.saved"))
	if why != nil {
		status, said = why.Status, html.Div(html.ID("why"), html.Role("alert"), q.why(why), html.If(why.Error.Code == errcode.AccountChanged, html.P(html.A(html.Href(q.to("/roles/{id}", r.ID)), html.T("ui.users.again")))))
	}
	v := sent
	if v == nil {
		v = roleForm(r)
	}
	like := html.A(html.Class("button"), html.ID("clone"), html.Href(q.to("/roles").With("like", r.ID)), html.Icon("plus"), html.T("ui.roles.clone"))
	back := html.A(html.Class("button"), html.Href(q.to("/roles")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.roles.title"))
	body := []html.Part{said}
	if r.BuiltIn {
		body = append(body, html.Div(
			html.Class("card"), html.ID("allows"), html.Header(html.H2(html.T("ui.roles.permissions")), html.Div(html.Class("actions"), like, back)),
			html.Div(
				html.Class("body form"), html.P(html.Class("secondary"), html.T("ui.roles.built_in.about")),
				html.Ul(html.Class("checks"), html.Each(r.Permissions, func(p access.Permission) html.Node { return html.Li(permissionText(p)) })),
				html.P(q.required(r.SecondFactor)),
			),
		))
	} else {
		body = append(body, html.Form(
			html.Class("card"), html.ID("change-role"), html.Method("post"), html.Action(q.to("/roles/{id}", r.ID)), hidden("version", v.Get("version")),
			html.Header(html.H2(html.T("ui.roles.permissions")), html.Div(html.Class("actions"), like, back)),
			html.Div(
				html.Class("body form"), q.roleFields(v), html.P(html.Class("secondary"), html.T("ui.roles.change.about")),
				html.P(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.users.save"))),
			),
		))
	}
	return q.show(status, view{title: html.T("ui.roles.one", q.roleName(r)), body: append(body, q.havers(r), q.roleEnd(r))})
}

// havers are the people who have a role.
func (q *request) havers(r *api.Role) html.Node {
	who := html.Node(html.P(html.ID("nobody"), html.T("ui.roles.nobody")))
	if l := q.RoleUsers(r.ID); len(l) > 0 {
		who = html.Ul(html.ID("havers"), html.Class("checks"), html.Each(l, func(u api.User) html.Node {
			return html.Li(html.A(html.Href(q.to("/users/{id}", u.ID)), html.Data(u.Name)), html.If(u.State != "active", html.Span(html.Class("caption"), html.Data(" "), html.T(userStates["disabled"]))))
		}))
	}
	return html.Div(html.Class("card"), html.Header(html.H2(html.T("ui.roles.people"))), html.Div(html.Class("body form"), who, html.If(r.Mappings > 0, html.P(html.Class("secondary"), html.T("ui.roles.mappings", q.format.Number(int64(r.Mappings)))))))
}

// roleEnd deletes a role that nobody has; there is nothing to do with the
// others.
func (q *request) roleEnd(r *api.Role) html.Part {
	if r.BuiltIn {
		return nil
	}
	body := html.Node(html.P(html.Class("secondary"), html.T("ui.roles.delete.used")))
	if r.Users == 0 && r.Mappings == 0 {
		body = html.Form(html.Method("post"), html.Action(q.to("/roles/{id}/delete", r.ID)), html.Button(html.Type("submit"), html.ID("delete"), html.T("ui.roles.delete")))
	}
	return html.Div(html.Class("card"), html.Header(html.H2(html.T("ui.roles.delete"))), html.Div(html.Class("body"), body))
}

func changeRole(q *request) error {
	version, err := strconv.Atoi(q.form.Get("version"))
	if err != nil {
		return invalid("version is not a number")
	}
	r := q.typedRole()
	r.Version = cmp.Or(version, -1)
	if _, err := q.ChangeRole(q.vars["id"], r); err != nil {
		if errcode.Is(err, errcode.APINotFound) {
			return err
		}
		return q.roleView(q.form, new(q.refusal(err)))
	}
	return q.done(q.to("/roles/{id}", q.vars["id"]))
}

func deleteRole(q *request) error {
	if _, err := q.DeleteRole(q.vars["id"]); err != nil {
		if errcode.Is(err, errcode.APINotFound) {
			return err
		}
		return q.roleView(nil, new(q.refusal(err)))
	}
	return q.done(q.to("/roles"))
}
