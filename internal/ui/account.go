// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// My account (008 FR-002, FR-004): how the person signs in, and where they
// are signed in. What they prefer is in the preferences.

func accountPage(q *request) error { return q.accountView("", nil) }

// currentPassword is asked for again before a change of how somebody signs in.
func currentPassword(id string, failed bool) html.Node {
	return html.Div(
		html.Class("field"), html.Label(html.For(id), html.T("ui.account.current")),
		html.Input(html.ID(id), html.Name("current"), html.Type("password"), html.AutoComplete("current-password"), html.Required, html.If(failed, html.Aria("invalid", "true"))),
	)
}

// accountView is the page. why says, in the part that was sent, why it was
// not accepted.
func (q *request) accountView(part string, why *api.Refusal) error {
	me, err := q.Me()
	if err != nil {
		return err
	}
	status := http.StatusOK
	alert := func(of string) html.Part {
		if why == nil || of != part {
			return nil
		}
		status = why.Status
		return html.Div(html.ID("why"), html.Role("alert"), q.why(why))
	}
	body := []html.Part{q.saved(html.T("ui.account.saved")), html.Div(
		html.Class("card"), html.Header(html.H2(html.T("ui.account.who"))),
		html.Div(html.Class("body"), html.Dl(
			html.Class("pairs"), html.ID("me"),
			pair("ui.users.name", html.Data(me.Name)),
			html.If(me.DisplayName != nil, pair("ui.users.display_name", html.Data(deref(me.DisplayName)))),
			pair("ui.users.kind", q.accountKind(me.Provider)),
			pair("ui.users.roles", html.Data(q.roleNames(me.Roles))),
			html.If(limited(&me.Limits), pair("ui.users.limits", q.limitsText(&me.Limits))),
		)),
	)}
	if me.Provider == nil {
		body = append(body, q.passwordCard(alert("password"), part == "password"), q.factorCard(me, alert("factor"), part == "factor"))
	} else {
		body = append(body, notice("", "about", html.P(html.T("ui.account.of_provider", *me.Provider))))
	}
	var sent url.Values
	if part == "token" {
		sent = q.form
	}
	body = append(body, alert("token"), q.tokenCard(q.MyTokens().Tokens, ownTokens, sent), q.sessionsCard())
	return q.show(status, view{title: html.T("ui.account.title"), body: body})
}

func pair(title string, value ...html.Part) html.Node {
	return html.Group(html.Dt(html.T(title)), html.Dd(value...))
}

func (q *request) accountKind(provider *string) html.Node {
	if provider == nil {
		return html.T("ui.users.kind.local")
	}
	return html.T("ui.users.kind.provider", *provider)
}

func (q *request) passwordCard(alert html.Part, failed bool) html.Node {
	return html.Div(
		html.Class("card"), html.Header(html.H2(html.T("ui.account.password"))),
		html.Form(
			html.Class("body form narrow"), html.ID("change-password"), html.Method("post"), html.Action(q.to("/account/password")), alert,
			html.P(html.Class("secondary"), html.T("ui.account.password.about")),
			currentPassword("current", failed), q.newPassword(failed, false),
			html.P(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.account.password.submit"))),
		),
	)
}

func (q *request) factorCard(me *api.Me, alert html.Part, failed bool) html.Node {
	parts := []html.Part{html.Class("body form narrow"), html.ID("second-factor"), alert}
	if !me.SecondFactor {
		return html.Div(html.Class("card"), html.Header(html.H2(html.T("ui.account.factor"))), html.Div(append(
			parts, html.P(html.T("ui.account.factor.off")),
			html.P(html.A(html.Class("button"), html.ID("set-factor"), html.Href(q.to("/account/second-factor")), html.T("ui.account.factor.set"))),
		)...))
	}
	parts = append(
		parts, html.P(html.T("ui.account.factor.on", q.format.Number(int64(q.CodesLeft())))),
		html.P(html.A(html.Class("button"), html.ID("set-factor"), html.Href(q.to("/account/second-factor")), html.T("ui.account.factor.replace"))),
		html.Details(html.ID("codes-again"), html.Summary(html.T("ui.account.codes")), html.Form(
			html.Class("form"), html.Method("post"), html.Action(q.to("/account/recovery-codes")),
			html.P(html.Class("secondary"), html.T("ui.account.codes.about")), currentPassword("current-codes", failed),
			html.P(html.Button(html.Type("submit"), html.T("ui.account.codes.submit"))),
		)),
	)
	if q.FactorRequired() {
		parts = append(parts, html.P(html.Class("caption"), html.T("ui.account.factor.required")))
	} else {
		parts = append(parts, html.Details(html.ID("remove-factor"), html.Summary(html.T("ui.account.factor.remove")), html.Form(
			html.Class("form"), html.Method("post"), html.Action(q.to("/account/second-factor/remove")), currentPassword("current-remove", failed),
			html.P(html.Button(html.Type("submit"), html.T("ui.account.factor.remove"))),
		)))
	}
	return html.Div(html.Class("card"), html.Header(html.H2(html.T("ui.account.factor"))), html.Div(parts...))
}

func (q *request) sessionsCard() html.Node {
	list := q.MySessions().Sessions
	var others html.Part
	if len(list) > 1 {
		others = html.Form(html.Method("post"), html.Action(q.to("/account/sessions/end")), html.Button(html.Type("submit"), html.ID("end-others"), html.T("ui.account.sessions.others")))
	}
	return html.Div(html.Class("card"), html.Header(html.H2(html.ID("sessions-title"), html.T("ui.account.sessions")), others), q.sessionTable(list, func(x *api.Session) html.Node {
		if x.Current {
			return html.T("ui.account.sessions.this")
		}
		return html.Form(html.Method("post"), html.Action(q.to("/account/sessions/end")), hidden("id", x.ID), html.Button(html.Type("submit"), html.T("ui.account.sessions.end")))
	}))
}

// sessionTable lists the sessions of somebody.
func (q *request) sessionTable(list []api.Session, action func(*api.Session) html.Node) html.Node {
	f := q.format
	return html.Div(html.Class("scroll"), html.Role("region"), html.Reached(), html.Aria("labelledby", "sessions-title"), html.Table(
		html.ID("sessions"), html.Aria("labelledby", "sessions-title"),
		html.THead(html.Tr(col(html.T("ui.account.sessions.began")), col(html.T("ui.account.sessions.used")), col(html.T("ui.account.sessions.from")), html.If(action != nil, col(html.T("ui.nodes.actions"))))),
		html.TBody(html.Each(list, func(x api.Session) html.Node {
			var end html.Part
			if action != nil {
				end = html.Td(action(&x))
			}
			return html.Tr(html.Td(html.Class("time"), html.Data(f.Time(x.BeganAt))), html.Td(html.Class("time"), html.Data(f.Time(x.LastUsedAt))), html.Td(html.Code(html.Data(x.From))), end)
		})),
	))
}

// done leads to the account, which says that the change is kept.
func (q *request) done(a html.Address) error { return q.redirect(a.With("saved", "1")) }

func changePassword(q *request) error {
	p, err := q.chosen()
	if err == nil {
		err = q.ChangeMyPassword(q.form.Get("current"), p)
	}
	if err != nil {
		return q.accountView("password", new(q.refusal(err)))
	}
	return q.done(q.to("/account"))
}

func factorPage(q *request) error { return q.factorView(nil) }

func (q *request) factorView(why *api.Refusal) error {
	if me, err := q.Me(); err != nil {
		return err
	} else if me.Provider != nil {
		return q.redirect(q.to("/account"))
	}
	scan, err := q.scan()
	if err != nil {
		return err
	}
	status := http.StatusOK
	form := []html.Part{html.Class("card body form narrow"), html.ID("factor"), html.Method("post"), html.Action(q.to("/account/second-factor"))}
	if why != nil {
		status = why.Status
		form = append(form, html.Div(html.ID("why"), html.Role("alert"), q.why(why)))
	}
	return q.show(status, view{title: html.T("ui.account.factor"), body: []html.Part{html.Form(append(
		form, scan, typedCode("code", html.T("ui.setup.enroll.code"), html.T("ui.setup.enroll.code.about"), why != nil, false), currentPassword("current", why != nil),
		html.Div(html.Class("actions"), html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.setup.enroll.submit")), html.A(html.Class("button"), html.Href(q.to("/account")), html.DataAttr("key", "Escape"), html.T("ui.back"))),
	)...)}})
}

func setFactor(q *request) error {
	codes, err := q.EnrolMyFactor(q.form.Get("current"), q.form.Get("code"))
	if err != nil {
		return q.factorView(new(q.refusal(err)))
	}
	return q.showCodes(codes)
}

func (q *request) showCodes(codes []string) error {
	return q.show(http.StatusOK, view{title: html.T("ui.codes.title"), body: []html.Part{
		html.Div(html.Class("card body narrow"), q.codesOnce(codes)),
		html.P(html.A(html.Class("button"), html.Href(q.to("/account")), html.T("ui.account.back"))),
	}})
}

func removeFactor(q *request) error {
	if err := q.RemoveMyFactor(q.form.Get("current")); err != nil {
		return q.accountView("factor", new(q.refusal(err)))
	}
	return q.done(q.to("/account"))
}

func newCodes(q *request) error {
	codes, err := q.MyNewCodes(q.form.Get("current"))
	if err != nil {
		return q.accountView("factor", new(q.refusal(err)))
	}
	return q.showCodes(codes)
}

func endMySession(q *request) error {
	if id := q.form.Get("id"); id != "" {
		if _, err := q.EndMySession(id); err != nil {
			return err
		}
	} else {
		q.EndMyOtherSessions()
	}
	return q.done(q.to("/account"))
}

// roleNames are the names of roles by their IDs.
func (q *request) roleNames(ids []string) string {
	if len(ids) == 0 {
		return "–"
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id
		if r, err := q.Role(id); err == nil {
			out[i] = q.roleName(r)
		}
	}
	return strings.Join(out, ", ")
}

var builtInRoles = map[string]string{
	"viewer": i18n.Key("ui.role.viewer"), "operator": i18n.Key("ui.role.operator"), "listener": i18n.Key("ui.role.listener"), "admin": i18n.Key("ui.role.admin"),
}

// roleName is the name of a role; those of Aztarn have one in each language.
func (q *request) roleName(r *api.Role) string {
	if key := builtInRoles[r.ID]; key != "" && r.BuiltIn {
		return html.T(key).In(q.loc)
	}
	return r.Name
}

func limited(l *api.Limits) bool { return len(l.Tenants)+len(l.Trunks)+len(l.Nodes) > 0 }

// limitsText says to what somebody is limited.
func (q *request) limitsText(l *api.Limits) html.Node {
	if !limited(l) {
		return html.T("ui.users.limits.none")
	}
	var out []string
	for _, x := range []struct {
		key  string
		list []string
	}{{i18n.Key("ui.users.limits.tenants"), l.Tenants}, {i18n.Key("ui.users.limits.trunks"), l.Trunks}, {i18n.Key("ui.users.limits.nodes"), l.Nodes}} {
		if n := len(x.list); n > shownLimits {
			out = append(out, html.T(x.key, strings.Join(x.list[:shownLimits], ", ")+" +"+strconv.Itoa(n-shownLimits)).In(q.loc))
		} else if n > 0 {
			out = append(out, html.T(x.key, strings.Join(x.list, ", ")).In(q.loc))
		}
	}
	return html.Data(strings.Join(out, " · "))
}

// shownLimits is how many names of each limit a text has.
const shownLimits = 5

// person tells whether the one who asks has an account.
func (q *request) person() bool { return q.Who != nil && q.Who.Kind == access.KindUser }
