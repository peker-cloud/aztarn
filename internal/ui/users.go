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
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The accounts (008 FR-006, FR-008, FR-029): the list, one of them, and what
// can be done with it. Whoever leaves is disabled, which keeps everything;
// deleting is a page of its own that says what is lost.

var manageUsers = access.Rule{Permission: access.ManageUsers, Whole: true}

var (
	limitLists       = []string{"tenant", "trunk", "node"}
	userLists        = append([]string{"role"}, limitLists...)
	newUserFields    = append([]string{"name", "display_name"}, userLists...)
	changeUserFields = append([]string{"version"}, newUserFields...)
)

var userStates = map[string]string{"active": i18n.Key("ui.users.state.active"), "disabled": i18n.Key("ui.users.state.disabled")}

func usersPage(q *request) error { return q.usersView(url.Values{}, nil) }

func (q *request) usersView(sent url.Values, why *api.Refusal) error {
	all, status := q.Users().Users, http.StatusOK
	find, state := strings.ToLower(strings.TrimSpace(q.params.Get("find"))), q.params.Get("state")
	list := slices.DeleteFunc(slices.Clone(all), func(u api.User) bool {
		return state != "" && u.State != state || !strings.Contains(strings.ToLower(u.Name+" "+deref(u.DisplayName)), find)
	})
	var said html.Part = q.saved(html.T("ui.users.saved"))
	if why != nil {
		status, said = why.Status, html.Div(html.ID("why"), html.Role("alert"), q.why(why))
	}
	add := html.Details(
		html.ID("add"), html.If(why != nil, html.Open), html.Summary(html.Class("button"), html.Icon("plus"), html.T("ui.users.add")),
		html.Form(
			html.Class("form"), html.ID("new-user"), html.Method("post"), html.Action(q.to("/users")),
			html.P(html.Class("secondary"), html.T("ui.users.add.about")), q.userFields(sent, false),
			html.P(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.users.add.submit"))),
		),
	)
	filter := html.Form(
		html.Class("line body"), html.ID("filter"), html.Method("get"), html.Action(q.to("/users")), html.Role("search"),
		html.Div(html.Class("field"), html.Label(html.For("find"), html.T("ui.users.find")), html.Input(html.ID("find"), html.Name("find"), html.Type("search"), html.Value(q.params.Get("find")), html.AutoComplete("off"))),
		html.Div(html.Class("field"), html.Label(html.For("state"), html.T("ui.users.state")), html.Select(
			html.ID("state"), html.Name("state"), html.Option(html.Value(""), html.T("ui.users.state.any")),
			html.Each([]string{"active", "disabled"}, func(s string) html.Node {
				return html.Option(html.Value(s), html.If(s == state, html.Selected), html.T(userStates[s]))
			}),
		)),
		html.Button(html.Type("submit"), html.T("ui.users.filter")),
	)
	table := html.Div(html.Class("empty"), html.P(html.T("ui.users.none")))
	if len(list) > 0 {
		table = q.userTable(list)
	}
	count := html.T("ui.users.count", q.format.Number(int64(len(all))))
	if len(list) != len(all) {
		count = html.T("ui.users.count.of", q.format.Number(int64(len(list))), q.format.Number(int64(len(all))))
	}
	return q.show(status, view{title: html.T("ui.users.title"), body: []html.Part{
		q.accessPages(), said, html.Div(html.Class("card"), html.Header(html.H2(html.ID("users-count"), count), add), filter, table), q.tokensCard(),
	}})
}

// accessPages leads to the pages about who has access.
func (q *request) accessPages() html.Node { return q.tabs("access", html.T("ui.access.title")) }

// tabs leads to the pages of a group.
func (q *request) tabs(group string, title html.Text) html.Node {
	var links []html.Part
	for _, p := range q.s.pages.rows {
		if p.group != group || !p.open(q.Who, q.monitoring()) {
			continue
		}
		links = append(links, html.A(html.Href(q.to(p.path)), html.If(p.path == q.page.path, html.Aria("current", "page")), html.T(p.title)))
	}
	return html.Nav(append([]html.Part{html.Class("segmented tabs"), html.AriaLabel(title)}, links...)...)
}

func (q *request) stateText(s string) html.Node {
	return html.Group(html.Span(html.Class("dot"+map[bool]string{false: " off"}[s == string(accounts.Active)])), html.Data(" "), html.T(userStates[s]))
}

func (q *request) userTable(list []api.User) html.Node {
	f := q.format
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "users-count"), html.Table(
		html.ID("users"), html.Aria("labelledby", "users-count"),
		html.THead(html.Tr(
			col(html.T("ui.users.name")), col(html.T("ui.users.state")), col(html.T("ui.users.kind")), col(html.T("ui.users.roles")), col(html.T("ui.users.limits")),
			col(html.T("ui.users.factor")), col(html.T("ui.users.last")),
		)),
		html.TBody(html.Each(list, func(u api.User) html.Node {
			state := []html.Part{q.stateText(u.State)}
			if u.SetupPending {
				state = append(state, html.Span(html.Class("caption block"), html.T("ui.users.pending")))
			}
			if u.LockedUntil != nil {
				state = append(state, html.Span(html.Class("caption block"), html.T("ui.users.waits", f.Time(*u.LockedUntil))))
			}
			return html.Tr(
				html.Td(html.A(html.Href(q.to("/users/{id}", u.ID)), html.B(html.Data(u.Name))), html.If(u.DisplayName != nil, html.Span(html.Class("caption block"), html.Data(deref(u.DisplayName))))),
				html.Td(state...), html.Td(q.accountKind(u.Provider)), html.Td(html.Data(q.roleNames(u.Roles))), html.Td(html.Class("limits"), q.limitsText(&u.Limits)),
				html.Td(q.onOff(u.SecondFactor)), html.Td(html.Class("time"), known(u.LastSignInAt, f.Time)),
			)
		})),
	))
}

func (q *request) onOff(on bool) html.Node {
	if on {
		return html.T("ui.users.factor.on")
	}
	return html.T("ui.users.factor.off")
}

// checks are the values that somebody can have, each with a check box. Those
// that they have and that do not exist any more are there too.
func (q *request) checks(name string, title, none html.Text, all []string, have []string, label func(string) html.Node, off bool) html.Node {
	for _, x := range have {
		if !slices.Contains(all, x) {
			all = append(slices.Clone(all), x)
		}
	}
	body := html.Node(html.P(html.Class("caption"), none))
	if len(all) > 0 {
		body = html.Ul(html.Class("checks"), html.Each(all, func(x string) html.Node {
			return html.Li(html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name(name), html.Value(x), html.If(slices.Contains(have, x), html.Checked), html.If(off, html.Disabled)), label(x)))
		}))
	}
	return html.FieldSet(html.ID(name+"s"), html.Legend(title), body)
}

// userFields are those of a new account, or of one that changes. off shows
// what comes from the groups of a provider.
func (q *request) userFields(v url.Values, off bool) html.Node {
	return html.Group(
		html.Div(
			html.Class("line top"),
			textField("name", html.T("ui.users.name"), html.T("ui.users.name.about"), v.Get("name"), html.Required, html.MaxLength(64), html.If(off, html.Disabled)),
			textField("display_name", html.T("ui.users.display_name"), html.T("ui.users.display_name.about"), v.Get("display_name"), html.MaxLength(200)),
		),
		q.roleChecks(v, off),
		q.limitFields(v, off),
	)
}

func (q *request) roleChecks(v url.Values, off bool) html.Node {
	roles := q.Roles().Roles
	ids := make([]string, len(roles))
	for i := range roles {
		ids[i] = roles[i].ID
	}
	return q.checks("role", html.T("ui.users.roles"), html.T("ui.users.roles.none"), ids, v["role"], func(id string) html.Node {
		i := slices.Index(ids, id)
		if i < 0 {
			return html.Data(id)
		}
		var about html.Part
		if key := builtInAbout[id]; key != "" {
			about = html.Span(html.Class("caption block"), html.T(key))
		}
		return html.Span(html.Data(q.roleName(&roles[i])), about)
	}, off)
}

// limitFields choose what somebody, or a token, is limited to, among what the
// one who chooses can see.
func (q *request) limitFields(v url.Values, off bool) html.Node {
	var hosts, trunks []string
	for _, n := range q.Nodes().Nodes {
		hosts = append(hosts, n.ID)
	}
	for _, t := range q.InUse().Document().Trunks {
		if q.SeesTrunk(t.Name) {
			trunks = append(trunks, t.Name)
		}
	}
	tenants := slices.DeleteFunc(q.tenantNames(), func(x string) bool { return !q.SeesTenant(x) })
	title := html.T("ui.users.limits.title")
	if len(tenants) > 0 {
		title = html.T("ui.users.limits.title.tenants")
	}
	return html.Details(
		html.ID("limits"), html.If(len(v["tenant"])+len(v["trunk"])+len(v["node"]) > 0, html.Open), html.Summary(title),
		html.Div(
			html.Class("form"), html.P(html.Class("secondary"), html.T("ui.users.limits.about")),
			html.If(len(tenants)+len(v["tenant"]) > 0, q.checks("tenant", html.T("ui.tenants.title"), html.T("ui.tenants.none"), tenants, v["tenant"], func(x string) html.Node { return html.Data(q.tenantName(x)) }, off)),
			q.checks("trunk", html.T("ui.trunks.title"), html.T("ui.trunks.none"), trunks, v["trunk"], func(x string) html.Node { return html.Data(q.trunkName(x)) }, off),
			q.checks("node", html.T("ui.nodes.title"), html.T("ui.nodes.none"), hosts, v["node"], func(s string) html.Node { return html.Data(s) }, off),
			html.P(html.ID("nodes-whole"), html.Class("caption"), html.T("ui.users.limits.nodes_whole")),
		),
	)
}

var builtInAbout = map[string]string{
	"viewer": i18n.Key("ui.role.viewer.about"), "operator": i18n.Key("ui.role.operator.about"), "listener": i18n.Key("ui.role.listener.about"), "admin": i18n.Key("ui.role.admin.about"),
}

func (q *request) typedLimits() api.Limits {
	return api.Limits{Tenants: q.form["tenant"], Trunks: q.form["trunk"], Nodes: q.form["node"]}
}

func createUser(q *request) error {
	x, err := q.CreateUser(api.UserRequest{Name: strings.TrimSpace(q.form.Get("name")), DisplayName: strings.TrimSpace(q.form.Get("display_name")), Roles: q.form["role"], Limits: q.typedLimits()})
	if err != nil {
		return q.usersView(q.form, new(q.refusal(err)))
	}
	return q.oneTime(html.T("ui.users.created", x.User.Name), x)
}

// oneTime shows a password that is nowhere else.
func (q *request) oneTime(title html.Text, x *api.CreatedUser) error {
	return q.show(http.StatusOK, view{title: title, body: []html.Part{
		notice("notice-level", "key", html.P(html.B(html.T("ui.users.password.once"))), html.P(html.T("ui.users.password.until", q.format.Time(x.PasswordUntil)))),
		html.Div(
			html.Class("card"), html.Header(html.H2(html.ID("password-title"), html.T("ui.users.password.of", x.User.Name)), copyButton("one-time")),
			html.Div(
				html.Class("body form"),
				html.Pre(html.Class("raw"), html.ID("one-time"), html.Reached(), html.Role("region"), html.Aria("labelledby", "password-title"), html.DataAttr("once", ""), html.Data(x.OneTimePassword)),
				html.P(html.T("ui.users.password.next")),
			),
		),
		html.P(html.A(html.Class("button"), html.Href(q.to("/users/{id}", x.User.ID)), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.users.open", x.User.Name))),
	}})
}

func userPage(q *request) error { return q.userView(nil, nil) }

// userView is one account. sent is the form that was not accepted.
func (q *request) userView(sent url.Values, why *api.Refusal) error {
	u, err := q.User(q.vars["id"])
	if err != nil {
		return err
	}
	f, status := q.format, http.StatusOK
	var said html.Part = q.saved(html.T("ui.users.saved"))
	if why != nil {
		status, said = why.Status, html.Div(html.ID("why"), html.Role("alert"), q.why(why), html.If(why.Error.Code == errcode.AccountChanged, html.P(html.A(html.Href(q.to("/users/{id}", u.ID)), html.T("ui.users.again")))))
	}
	v := sent
	if v == nil {
		v = url.Values{"name": {u.Name}, "display_name": {deref(u.DisplayName)}, "role": u.Roles, "tenant": u.Limits.Tenants, "trunk": u.Limits.Trunks, "node": u.Limits.Nodes, "version": {strconv.Itoa(u.Version)}}
	}
	facts := html.Dl(
		html.Class("pairs"), html.ID("facts"), pair("ui.users.state", q.stateText(u.State), html.If(u.SetupPending, html.Span(html.Class("caption"), html.Data(" "), html.T("ui.users.pending")))),
		pair("ui.users.kind", q.accountKind(u.Provider)), pair("ui.users.factor", q.onOff(u.SecondFactor)),
		pair("ui.users.last", known(u.LastSignInAt, f.Time)), pair("ui.users.created_at", html.Data(f.Time(u.CreatedAt))), pair("ui.users.id", html.Code(html.Data(u.ID))),
		html.If(u.LockedUntil != nil, pair("ui.users.waiting", known(u.LockedUntil, f.Time))),
	)
	off := u.Provider != nil
	form := html.Form(
		html.Class("card body form"), html.ID("change-user"), html.Method("post"), html.Action(q.to("/users/{id}", u.ID)), hidden("version", v.Get("version")),
		html.If(off, html.P(html.Class("secondary"), html.T("ui.users.of_provider", deref(u.Provider)))), q.userFields(v, off),
		html.P(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.users.save"))),
	)
	sessions := q.UserSessions(u.ID).Sessions
	body := []html.Part{
		said, html.Div(html.Class("card"), html.Header(html.H2(html.T("ui.users.about")), html.A(html.Class("button"), html.Href(q.to("/users")), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.users.title"))), html.Div(html.Class("body"), facts)),
		q.leaving(u), form, q.credentials(u),
	}
	if list := q.TokensOf(u.ID).Tokens; len(list) > 0 {
		body = append(body, html.Div(html.Class("card"), html.Header(html.H2(html.ID("tokens-title"), html.T("ui.tokens.title"))), q.tokenTable("tokens", "tokens-title", list, allTokens)))
	}
	if len(sessions) > 0 {
		body = append(body, html.Div(html.Class("card"), html.ID("open-sessions"), html.Header(html.H2(html.ID("sessions-title"), html.T("ui.account.sessions")), q.act(u.ID, "end-sessions", html.T("ui.users.end_sessions"))), q.sessionTable(sessions, nil)))
	}
	return q.show(status, view{title: html.T("ui.users.one", u.Name), body: body})
}

// act is a button that does something with an account.
func (q *request) act(id, do string, text html.Text) html.Node {
	return html.Form(html.Method("post"), html.Action(q.to("/users/{id}/action", id)), hidden("do", do), html.Button(html.Type("submit"), html.ID(do), text))
}

// leaving is what to do when somebody leaves. Disabling comes first: it keeps
// everything.
func (q *request) leaving(u *api.User) html.Node {
	if u.State == string(accounts.Active) {
		return html.Div(html.Class("card"), html.ID("leaving"), html.Header(html.H2(html.T("ui.users.leaving"))), html.Div(html.Class("body form"), html.P(html.T("ui.users.disable.about")), q.act(u.ID, "disable", html.T("ui.users.disable"))))
	}
	return html.Div(html.Class("card"), html.ID("leaving"), html.Header(html.H2(html.T("ui.users.is_disabled"))), html.Div(
		html.Class("body form"), html.P(html.T("ui.users.enable.about")),
		html.Div(html.Class("actions"), q.act(u.ID, "enable", html.T("ui.users.enable")), html.A(html.Class("button"), html.ID("delete"), html.Href(q.to("/users/{id}/delete", u.ID)), html.T("ui.user.delete.open"))),
	))
}

// credentials are the actions on how somebody signs in.
func (q *request) credentials(u *api.User) html.Part {
	if u.Provider != nil {
		return nil
	}
	row := func(about, do, text string) html.Node {
		return html.Div(html.Class("form"), html.P(html.Class("secondary"), html.T(about)), q.act(u.ID, do, html.T(text)))
	}
	return html.Div(html.Class("card"), html.ID("credentials"), html.Header(html.H2(html.T("ui.users.credentials"))), html.Div(
		html.Class("body form"), row(i18n.Key("ui.users.reset.about"), "reset-password", i18n.Key("ui.users.reset")),
		html.If(u.SecondFactor, row(i18n.Key("ui.users.remove_factor.about"), "remove-second-factor", i18n.Key("ui.users.remove_factor"))),
		html.If(u.LockedUntil != nil, row(i18n.Key("ui.users.unlock.about"), "unlock", i18n.Key("ui.users.unlock"))),
	))
}

func changeUser(q *request) error {
	id := q.vars["id"]
	u, err := q.User(id)
	if err != nil {
		return err
	}
	version, err := strconv.Atoi(q.form.Get("version"))
	if err != nil {
		return invalid("version is not a number")
	}
	r := api.UserChange{Name: strings.TrimSpace(q.form.Get("name")), DisplayName: strings.TrimSpace(q.form.Get("display_name")), Roles: q.form["role"], Limits: q.typedLimits(), State: u.State, Version: cmp.Or(version, -1)}
	if u.Provider != nil { // a browser does not send what is disabled
		r.Name, r.Roles, r.Limits = u.Name, u.Roles, u.Limits
	}
	if _, err := q.ChangeUser(id, r); err != nil {
		if errcode.Is(err, errcode.APINotFound) {
			return err
		}
		return q.userView(q.form, new(q.refusal(err)))
	}
	return q.done(q.to("/users/{id}", id))
}

func actOnUser(q *request) error {
	id := q.vars["id"]
	var err error
	switch q.form.Get("do") {
	case "disable":
		_, err = q.SetUserState(id, false)
	case "enable":
		_, err = q.SetUserState(id, true)
	case "remove-second-factor":
		_, err = q.RemoveSecondFactor(id)
	case "unlock":
		_, err = q.UnlockUser(id)
	case "end-sessions":
		_, err = q.EndSessions(id)
	case "reset-password":
		var x *api.CreatedUser
		if x, err = q.ResetPassword(id); err == nil {
			return q.oneTime(html.T("ui.users.reset.done", x.User.Name), x)
		}
	default:
		return invalid("unknown action")
	}
	if errcode.Is(err, errcode.APINotFound) {
		return err
	}
	if err != nil {
		return q.userView(nil, new(q.refusal(err)))
	}
	return q.done(q.to("/users/{id}", id))
}

func deletePage(q *request) error { return q.deleteView(nil) }

func (q *request) deleteView(why *api.Refusal) error {
	u, err := q.User(q.vars["id"])
	if err != nil {
		return err
	}
	if u.State != string(accounts.Disabled) && why == nil {
		return q.redirect(q.to("/users/{id}", u.ID))
	}
	status := http.StatusOK
	var said html.Part
	if why != nil {
		status, said = why.Status, html.Div(html.ID("why"), html.Role("alert"), q.why(why))
	}
	list := func(title string, keys ...string) html.Node {
		return html.Group(html.H3(html.T(title)), html.Ul(html.Class("bullets"), html.Each(keys, func(k string) html.Node { return html.Li(html.T(k)) })))
	}
	return q.show(status, view{title: html.T("ui.user.delete.of", u.Name), body: []html.Part{said, html.Div(
		html.Class("card body form"), html.P(html.T("ui.user.delete.about")),
		list(i18n.Key("ui.user.delete.lost"), i18n.Key("ui.user.delete.lost.credentials"), i18n.Key("ui.user.delete.lost.preferences"), i18n.Key("ui.user.delete.lost.searches"), i18n.Key("ui.user.delete.lost.tokens")),
		list(i18n.Key("ui.user.delete.stays"), i18n.Key("ui.user.delete.stays.records"), i18n.Key("ui.user.delete.stays.searches")),
		html.Div(
			html.Class("actions"), html.A(html.Class("button"), html.Href(q.to("/users/{id}", u.ID)), html.DataAttr("key", "Escape"), html.T("ui.user.delete.keep")),
			html.Form(html.Method("post"), html.Action(q.to("/users/{id}/delete", u.ID)), html.Button(html.Type("submit"), html.ID("delete-now"), html.T("ui.user.delete.now"))),
		),
	)}})
}

func deleteUser(q *request) error {
	if _, err := q.DeleteUser(q.vars["id"]); err != nil {
		if errcode.Is(err, errcode.APINotFound) {
			return err
		}
		return q.deleteView(new(q.refusal(err)))
	}
	return q.done(q.to("/users"))
}

var tokenStates = []struct{ state, title, about string }{
	{string(accounts.UntilFirstAdmin), i18n.Key("ui.tokens.sign_in.until_first_admin"), i18n.Key("ui.tokens.sign_in.until_first_admin.about")},
	{string(accounts.Monitoring), i18n.Key("ui.tokens.sign_in.monitoring"), i18n.Key("ui.tokens.sign_in.monitoring.about")},
	{string(accounts.Always), i18n.Key("ui.tokens.sign_in.always"), i18n.Key("ui.tokens.sign_in.always.about")},
}

// tokensCard chooses what a token opens in the web interface (FR-016).
func (q *request) tokensCard() html.Node {
	now := q.SignInTokens().State
	return html.Div(html.Class("card"), html.ID("sign-in-tokens"), html.Header(html.H2(html.T("ui.tokens.sign_in"))), html.Form(
		html.Class("body form"), html.Method("post"), html.Action(q.to("/users/sign-in-tokens")), html.P(html.Class("secondary"), html.T("ui.tokens.sign_in.about")),
		html.FieldSet(html.Legend(html.Class("unseen"), html.T("ui.tokens.sign_in")), html.Ul(html.Class("checks"), html.Each(tokenStates, func(x struct{ state, title, about string }) html.Node {
			return html.Li(html.Label(html.Class("check"), html.Input(html.Type("radio"), html.Name("state"), html.Value(x.state), html.If(x.state == now, html.Checked)), html.Span(html.T(x.title), html.Span(html.Class("caption block"), html.T(x.about)))))
		}))),
		html.P(html.Button(html.Type("submit"), html.T("ui.users.save"))),
	))
}

func setSignInTokens(q *request) error {
	if _, err := q.SetSignInTokens(q.form.Get("state")); err != nil {
		return q.usersView(url.Values{}, new(q.refusal(err)))
	}
	return q.done(q.to("/users"))
}
