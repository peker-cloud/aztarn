// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// API tokens (008 FR-011, FR-024): the own ones, in the account, and those of
// everybody. Both have the same list, form and page of a token.

var (
	tokenLists     = append([]string{"permission"}, limitLists...)
	ownTokenFields = append([]string{"name", "ttl"}, tokenLists...)
	newTokenFields = append([]string{"owner"}, ownTokenFields...)
	tokenLives     = []struct{ ttl, title string }{
		{"30d", i18n.Key("ui.tokens.ttl.30d")}, {"90d", i18n.Key("ui.tokens.ttl.90d")}, {"180d", i18n.Key("ui.tokens.ttl.180d")}, {"365d", i18n.Key("ui.tokens.ttl.365d")},
	}
	tokenState = map[string]string{
		string(access.TokenValid): i18n.Key("ui.tokens.state.valid"), string(access.TokenExpired): i18n.Key("ui.tokens.state.expired"), string(access.TokenRevoked): i18n.Key("ui.tokens.state.revoked"),
	}
	tokenStopped = map[string]string{
		access.OwnerDisabled: i18n.Key("token.stopped.owner_disabled"), access.OwnerSetup: i18n.Key("token.stopped.owner_setup_pending"), access.OwnerUnconfirmed: i18n.Key("token.stopped.owner_unconfirmed"),
		access.OwnerWithdrawn: i18n.Key("token.stopped.owner_withdrawn"), access.OwnerDeleted: i18n.Key("token.stopped.owner_deleted"), access.OwnerUnreadable: i18n.Key("token.stopped.accounts_unreadable"),
	}
)

// tokenPlace is where a page about tokens is: the account or the list of all.
type tokenPlace struct {
	list, one string // paths
	own       bool
}

var (
	ownTokens = tokenPlace{"/account", "/account/tokens/{id}", true}
	allTokens = tokenPlace{"/tokens", "/tokens/{id}", false}
)

func (q *request) tokenPermissions(v url.Values, own bool) html.Node {
	return html.Each(permissionGroups, func(g struct {
		title string
		list  []access.Permission
	},
	) html.Node {
		list := slices.DeleteFunc(slices.Clone(g.list), func(p access.Permission) bool { return !q.Who.Can(p) })
		if len(list) == 0 {
			return html.Group()
		}
		return html.FieldSet(html.Legend(html.T(g.title)), html.Ul(html.Class("checks"), html.Each(list, func(p access.Permission) html.Node {
			return html.Li(html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("permission"), html.Value(string(p)), html.If(slices.Contains(v["permission"], string(p)), html.Checked)), permissionText(p)))
		})))
	})
}

func ttlField(chosen string) html.Node {
	return html.Div(html.Class("field"), html.Label(html.For("ttl"), html.T("ui.tokens.ttl")), html.Select(
		html.ID("ttl"), html.Name("ttl"), html.Each(tokenLives, func(x struct{ ttl, title string }) html.Node {
			return html.Option(html.Value(x.ttl), html.If(x.ttl == cmp.Or(chosen, "90d"), html.Selected), html.T(x.title))
		}),
	))
}

// ownerField chooses among the accounts, with nobody first.
func (q *request) ownerField(chosen string) html.Node {
	return html.Div(html.Class("field"), html.Label(html.For("owner"), html.T("ui.tokens.owner")), html.Select(
		html.ID("owner"), html.Name("owner"), html.Option(html.Value(""), html.T("ui.tokens.owner.none")),
		html.Each(q.Users().Users, func(u api.User) html.Node {
			return html.Option(html.Value(u.ID), html.If(u.ID == chosen, html.Selected), html.Data(u.Name))
		}),
	))
}

// newToken is the form of a new token. sent is one that was not accepted.
func (q *request) newToken(at tokenPlace, sent url.Values) html.Node {
	v := sent
	if v == nil {
		v = url.Values{"permission": {string(access.ViewCalls)}}
	}
	action, about := q.to("/tokens"), html.T("ui.tokens.add.about")
	if at.own {
		action, about = q.to("/account/tokens"), html.T("ui.tokens.add.own")
	}
	return html.Details(
		html.ID("add-token"), html.If(sent != nil, html.Open), html.Summary(html.Class("button"), html.Icon("plus"), html.T("ui.tokens.add")),
		html.Form(
			html.Class("form"), html.ID("new-token"), html.Method("post"), html.Action(action), html.P(html.Class("secondary"), about),
			html.Div(
				html.Class("line top"), textField("name", html.T("ui.tokens.name"), html.T("ui.tokens.name.about"), v.Get("name"), html.Required, html.MaxLength(64)),
				ttlField(v.Get("ttl")), html.If(!at.own, q.ownerField(v.Get("owner"))),
			),
			q.tokenPermissions(v, at.own), q.limitFields(v, false),
			html.P(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.tokens.add.submit"))),
		),
	)
}

func (q *request) tokenOwner(t *api.APIToken) html.Node {
	switch {
	case t.Owner == nil:
		return html.T("ui.tokens.owner.nobody")
	case t.Owner.Name == nil:
		return html.Code(html.Data(t.Owner.ID))
	case q.may(manageUsers):
		return html.A(html.Href(q.to("/users/{id}", t.Owner.ID)), html.Data(*t.Owner.Name))
	}
	return html.Data(*t.Owner.Name)
}

// tokenNow is the state of a token, with why it does nothing or when it stops.
func (q *request) tokenNow(t *api.APIToken) []html.Part {
	out := []html.Part{html.Span(html.Class("dot" + map[bool]string{false: " off"}[t.Effective != nil])), html.Data(" "), html.T(tokenState[t.State])}
	caption := func(x html.Node) { out = append(out, html.Span(html.Class("caption block"), x)) }
	now := q.s.o.Clock.Now()
	switch {
	case t.Stopped != nil:
		caption(html.T("ui.tokens.stopped", html.T(tokenStopped[*t.Stopped]).In(q.loc)))
	case t.Effective != nil && t.ExpiresAt.Sub(now) <= access.TokenNotice:
		caption(html.T("ui.tokens.soon"))
	}
	if t.StopsAt != nil && t.Effective != nil && t.StopsAt.Sub(now) <= access.TokenNotice {
		caption(html.T("ui.tokens.stops", q.format.Time(*t.StopsAt)))
	}
	return out
}

// tokenTable lists tokens. Those that ended are apart: nobody has to do
// anything with them.
func (q *request) tokenTable(id, title string, list []api.APIToken, at tokenPlace) html.Node {
	f := q.format
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", title), html.Table(
		html.ID(id), html.Aria("labelledby", title),
		html.THead(html.Tr(
			col(html.T("ui.tokens.name")), html.If(!at.own, col(html.T("ui.tokens.owner"))), col(html.T("ui.tokens.state")), col(html.T("ui.roles.permissions")), col(html.T("ui.users.limits")),
			col(html.T("ui.tokens.used")), col(html.T("ui.tokens.expires")),
		)),
		html.TBody(html.Each(list, func(t api.APIToken) html.Node {
			return html.Tr(
				html.Td(html.A(html.Href(q.to(at.one, t.ID)), html.B(html.Data(t.Name))), html.Span(html.Class("caption block"), html.Data(t.ID))), html.If(!at.own, html.Td(q.tokenOwner(&t))),
				html.Td(q.tokenNow(&t)...), html.Td(html.Class("limits"), html.Data(joined(t.Permissions))), html.Td(html.Class("limits"), q.limitsText(&t.Limits)),
				html.Td(html.Class("time"), known(t.LastUsedAt, f.Time)), html.Td(html.Class("time"), html.Data(f.Time(t.ExpiresAt))),
			)
		})),
	))
}

func over(t *api.APIToken) bool { return t.State != string(access.TokenValid) }

// tokenCard has the tokens that are valid, and those that ended closed below.
func (q *request) tokenCard(list []api.APIToken, at tokenPlace, sent url.Values) html.Node {
	ended := slices.DeleteFunc(slices.Clone(list), func(t api.APIToken) bool { return !over(&t) })
	valid := slices.DeleteFunc(slices.Clone(list), func(t api.APIToken) bool { return over(&t) })
	table := html.Div(html.Class("empty"), html.P(html.T("ui.tokens.none")))
	if len(valid) > 0 {
		table = q.tokenTable("tokens", "tokens-title", valid, at)
	}
	return html.Div(
		html.Class("card"), html.ID("api-tokens"), html.Header(html.H2(html.ID("tokens-title"), html.T("ui.tokens.title")), q.newToken(at, sent)), table,
		html.If(len(ended) > 0, html.Details(
			html.Class("body"), html.ID("ended-tokens"), html.Summary(html.ID("ended-title"), html.T("ui.tokens.ended", q.format.Number(int64(len(ended))))), q.tokenTable("ended", "ended-title", ended, at),
		)),
	)
}

func tokensPage(q *request) error { return q.tokensView(nil, nil) }

// tokensView has the tokens without an owner first: somebody has to say whose
// they are, or that they are of a program.
func (q *request) tokensView(sent url.Values, why *api.Refusal) error {
	list, status := q.Tokens().Tokens, http.StatusOK
	slices.SortStableFunc(list, func(a, b api.APIToken) int {
		name := func(t *api.APIToken) string {
			if t.Owner == nil {
				return ""
			}
			return strings.ToLower(cmp.Or(deref(t.Owner.Name), t.Owner.ID))
		}
		return cmp.Or(strings.Compare(name(&a), name(&b)), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	var said html.Part = q.saved(html.T("ui.tokens.saved"))
	if why != nil {
		status, said = why.Status, html.Div(html.ID("why"), html.Role("alert"), q.why(why))
	}
	free := 0
	for i := range list {
		if list[i].Owner == nil && !over(&list[i]) {
			free++
		}
	}
	return q.show(status, view{title: html.T("ui.tokens.title"), body: []html.Part{
		q.accessPages(), said, html.If(free > 0, notice("", "about", html.P(html.ID("without-owner"), html.T("ui.tokens.without_owner", q.format.Number(int64(free)))))), q.tokenCard(list, allTokens, sent),
	}})
}

// typedToken is what a form of a new token has.
func (q *request) typedToken() (name string, permissions []string, l api.Limits, ttl string) {
	return strings.TrimSpace(q.form.Get("name")), append([]string{}, q.form["permission"]...), q.typedLimits(), q.form.Get("ttl")
}

func createToken(q *request) error {
	name, permissions, limits, ttl := q.typedToken()
	r := api.TokenRequest{Name: name, Permissions: permissions, Limits: limits, TTL: ttl}
	if id := q.form.Get("owner"); id != "" {
		r.Owner = &id
	}
	x, err := q.CreateToken(r)
	if err != nil {
		return q.tokensView(q.form, new(q.refusal(err)))
	}
	return q.tokenOnce(x, allTokens)
}

func createMyToken(q *request) error {
	name, permissions, limits, ttl := q.typedToken()
	x, err := q.CreateMyToken(api.OwnTokenRequest{Name: name, Permissions: permissions, Limits: limits, TTL: ttl})
	if err != nil {
		return q.accountView("token", new(q.refusal(err)))
	}
	return q.tokenOnce(x, ownTokens)
}

// tokenOnce shows a secret that is nowhere else.
func (q *request) tokenOnce(x *api.CreatedToken, at tokenPlace) error {
	t := &x.APIToken
	return q.show(http.StatusOK, view{title: html.T("ui.tokens.once.title", t.Name), body: []html.Part{
		notice("notice-level", "key", html.P(html.B(html.T("ui.tokens.once"))), html.P(html.T("ui.tokens.once.about", q.format.Time(t.ExpiresAt)))),
		html.Div(
			html.Class("card"), html.Header(html.H2(html.ID("token-title"), html.Data(t.Name)), copyButton("token-text")),
			html.Div(html.Class("body form"), html.Pre(html.Class("raw"), html.ID("token-text"), html.Reached(), html.Role("region"), html.Aria("labelledby", "token-title"), html.DataAttr("once", ""), html.Data(x.Token)), html.P(html.T("ui.tokens.once.use"))),
		),
		html.P(html.A(html.Class("button"), html.Href(q.to(at.one, t.ID)), html.DataAttr("key", "Escape"), html.Icon("left"), html.T("ui.tokens.open", t.Name))),
	}})
}

func tokenPage(q *request) error   { return q.tokenView(allTokens, nil) }
func myTokenPage(q *request) error { return q.tokenView(ownTokens, nil) }

func (q *request) tokenAt(at tokenPlace) (*api.APIToken, error) {
	list := q.MyTokens
	if !at.own {
		list = q.Tokens
	}
	for _, t := range list().Tokens {
		if t.ID == q.vars["id"] {
			return &t, nil
		}
	}
	return nil, errcode.New(errcode.APINotFound)
}

func (q *request) tokenView(at tokenPlace, why *api.Refusal) error {
	t, err := q.tokenAt(at)
	if err != nil {
		return err
	}
	f, status := q.format, http.StatusOK
	var said html.Part = q.saved(html.T("ui.tokens.saved"))
	if why != nil {
		status, said = why.Status, html.Div(html.ID("why"), html.Role("alert"), q.why(why))
	}
	facts := html.Dl(
		html.Class("pairs"), html.ID("facts"), pair("ui.tokens.state", q.tokenNow(t)...), html.If(!at.own, pair("ui.tokens.owner", q.tokenOwner(t))),
		pair("ui.roles.permissions", html.Data(joined(t.Permissions))), pair("ui.users.limits", q.limitsText(&t.Limits)), html.If(t.Owner != nil && t.Effective != nil, pair("ui.tokens.effective", q.effective(t)...)),
		pair("ui.tokens.used", known(t.LastUsedAt, f.Time)), pair("ui.tokens.expires", html.Data(f.Time(t.ExpiresAt))), html.If(t.StopsAt != nil, pair("ui.tokens.stops_at", known(t.StopsAt, f.Time))),
		pair("ui.tokens.created", html.Data(f.Time(t.CreatedAt)+" · "+t.CreatedBy)), html.If(t.RenewedAt != nil, pair("ui.tokens.renewed", known(t.RenewedAt, f.Time))),
		html.If(t.RevokedAt != nil, pair("ui.tokens.revoked", known(t.RevokedAt, f.Time))), pair("ui.users.id", html.Code(html.Data(t.ID))),
	)
	body := []html.Part{said, html.Div(
		html.Class("card"), html.Header(html.H2(html.T("ui.tokens.about")), html.A(html.Class("button"), html.Href(q.to(at.list)), html.DataAttr("key", "Escape"), html.Icon("left"), html.T(map[bool]string{true: i18n.Key("ui.account.title"), false: i18n.Key("ui.tokens.title")}[at.own]))),
		html.Div(html.Class("body"), facts),
	)}
	if t.State != string(access.TokenRevoked) {
		if !at.own {
			body = append(body, q.ownerCard(t))
		}
		act := func(id, title, about string, more ...html.Part) html.Node {
			return html.Div(html.Class("card"), html.ID(id+"-card"), html.Header(html.H2(html.T(title))), html.Form(append(append(
				[]html.Part{html.Class("body form"), html.Method("post"), html.Action(q.to(at.one+"/action", t.ID)), hidden("do", id), html.P(html.T(about))}, more...),
				html.P(html.Button(html.Type("submit"), html.ID(id), html.T(title))),
			)...))
		}
		body = append(body, act("renew", i18n.Key("ui.tokens.renew"), i18n.Key("ui.tokens.renew.about"), html.Div(html.Class("line"), ttlField(""))), act("revoke", i18n.Key("ui.tokens.revoke"), i18n.Key("ui.tokens.revoke.about")))
	}
	return q.show(status, view{title: html.T("ui.tokens.one", t.Name), body: body})
}

// effective is what a token and its owner can do both.
func (q *request) effective(t *api.APIToken) []html.Part {
	if t.Effective == nil {
		return nil
	}
	out := []html.Part{html.Data(cmp.Or(joined(t.Effective.Permissions), "–"))}
	for i := range t.Effective.Limits {
		out = append(out, html.Span(html.Class("caption block"), q.limitsText(&t.Effective.Limits[i])))
	}
	return out
}

// ownerCard gives a token to somebody in two steps: the first says what the
// token would not be able to do any more.
func (q *request) ownerCard(t *api.APIToken) html.Node {
	id, chosen := q.params.Get("owner"), q.params.Has("owner")
	now := ""
	if t.Owner != nil {
		now = t.Owner.ID
	}
	if !chosen {
		id = now
	}
	body := []html.Part{
		html.Class("body form"), html.P(html.Class("secondary"), html.T("ui.tokens.owner.about")),
		html.Form(html.Class("line"), html.ID("choose-owner"), html.Method("get"), html.Action(q.to("/tokens/{id}", t.ID)), q.ownerField(id), html.Button(html.Type("submit"), html.T("ui.tokens.owner.see"))),
	}
	if chosen && id != now {
		if says := q.wouldLose(t, id); says != nil {
			body = append(body, html.Div(html.ID("would-lose"), html.Role("status"), notice("", "about", says...)), html.Form(
				html.ID("give"), html.Method("post"), html.Action(q.to("/tokens/{id}/owner", t.ID)), hidden("user", id), html.Button(html.Type("submit"), html.Class("primary"), html.ID("give-now"), html.T("ui.tokens.owner.give")),
			))
		}
	}
	return html.Div(html.Class("card"), html.ID("owner-card"), html.Header(html.H2(html.T("ui.tokens.owner"))), html.Div(body...))
}

func (q *request) wouldLose(t *api.APIToken, id string) []html.Part {
	if id == "" {
		return []html.Part{html.P(html.T("ui.tokens.owner.to_none"))}
	}
	u, err := q.User(id)
	if err != nil {
		return nil
	}
	has := q.permissionsOf(u)
	lost := slices.DeleteFunc(slices.Clone(t.Permissions), func(p access.Permission) bool { return slices.Contains(has, p) })
	out := []html.Part{html.P(html.B(html.T("ui.tokens.owner.to", t.Name, u.Name)))}
	if u.State != string(accounts.Active) {
		out = append(out, html.P(html.T("ui.tokens.stopped", html.T("token.stopped.owner_disabled").In(q.loc))))
	}
	if len(lost) > 0 {
		out = append(out, html.P(html.T("ui.tokens.owner.loses", joined(lost))))
	} else {
		out = append(out, html.P(html.T("ui.tokens.owner.keeps")))
	}
	if limited(&u.Limits) {
		out = append(out, html.P(html.T("ui.tokens.owner.limits", q.limitsText(&u.Limits))))
	}
	return append(out, html.P(html.T("ui.tokens.owner.passes", u.Name)))
}

// permissionsOf are those that the roles of an account give.
func (q *request) permissionsOf(u *api.User) (out []access.Permission) {
	for _, id := range u.Roles {
		if r, err := q.Role(id); err == nil {
			out = append(out, r.Permissions...)
		}
	}
	if limited(&u.Limits) {
		out = slices.DeleteFunc(out, access.OfInstallation)
	}
	return out
}

func giveToken(q *request) error {
	if _, err := q.SetTokenOwner(q.vars["id"], q.form.Get("user")); err != nil {
		if errcode.Is(err, errcode.APINotFound) {
			return err
		}
		return q.tokenView(allTokens, new(q.refusal(err)))
	}
	return q.done(q.to("/tokens/{id}", q.vars["id"]))
}

func actOnToken(q *request) error   { return q.tokenAction(allTokens) }
func actOnMyToken(q *request) error { return q.tokenAction(ownTokens) }

func (q *request) tokenAction(at tokenPlace) error {
	id := q.vars["id"]
	renew, revoke := q.RenewToken, q.RevokeToken
	if at.own {
		renew, revoke = q.RenewMyToken, q.RevokeMyToken
	}
	var err error
	switch q.form.Get("do") {
	case "renew":
		var x *api.CreatedToken
		if x, err = renew(id, q.form.Get("ttl")); err == nil {
			return q.tokenOnce(x, at)
		}
	case "revoke":
		_, err = revoke(id)
	default:
		return invalid("unknown action")
	}
	if errcode.Is(err, errcode.APINotFound) {
		return err
	}
	if err != nil {
		return q.tokenView(at, new(q.refusal(err)))
	}
	return q.done(q.to(at.one, id))
}
