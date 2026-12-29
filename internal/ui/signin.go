// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"
	"time"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// keepScreen is how long a browser keeps the cookie of a monitoring screen,
// so that it survives a restart of the computer. The cookie of a person goes
// when the browser is closed; the server ends both.
const keepScreen = 365 * 24 * time.Hour

func signInPage(q *request) error { return q.signInForm(q.params.Get("next"), "", nil) }

// leadsTo is the page that a sign-in leads to, as a hidden field. Only one of
// this table is kept.
func (q *request) leadsTo(next string) html.Part {
	a, ok := q.s.pages.next(next)
	if !ok {
		return nil
	}
	return html.Input(html.Type("hidden"), html.Name("next"), html.Value(a.String()))
}

// signInForm shows the forms; why says that a sign-in was not accepted, with
// a token, a password or a provider. Neither is ever sent back, nor the name: it can
// be a password in the wrong field.
func (q *request) signInForm(next, with string, why *api.Refusal) error {
	status := http.StatusOK
	var alert html.Part
	if why != nil {
		status = why.Status
		alert = html.Div(html.Role("alert"), q.why(why))
	}
	count, unreadable, all := q.Accounts()
	body := []html.Part{}
	if unreadable != nil {
		body = append(body, notice("", "error", html.P(html.T("ui.sign_in.unreadable"))))
	}
	if count == 0 {
		if unreadable == nil {
			body = append(body, q.firstAccount())
		}
		body = append(body, q.tokenForm(next, all, true, alert, why != nil))
	} else {
		var ofPerson, ofToken html.Part = alert, nil
		switch with {
		case "token":
			ofPerson, ofToken = nil, alert
		case "provider":
			ofPerson = nil
			body = append(body, alert)
		}
		body = append(
			body, q.providerLinks(next), q.personForm(next, ofPerson, why != nil && with == "password"),
			html.Details(
				html.ID("use-token"), html.If(with == "token", html.Open), html.Summary(html.T("ui.sign_in.use_token")),
				q.tokenForm(next, all, false, ofToken, with == "token"),
			),
		)
	}
	return q.alone(status, html.T("ui.sign_in.title"), append(body, q.displayForm(next))...)
}

// createAdmin is the command that makes the first administrator.
const createAdmin = "sudo aztarn collector user create-admin admin"

// firstAccount says how the first administrator is made.
func (q *request) firstAccount() html.Node {
	return html.Div(
		html.ID("first-account"), html.Class("form"),
		html.P(html.T("ui.sign_in.first")),
		html.Pre(html.Class("raw"), html.Reached(), html.Role("region"), html.AriaLabel(html.T("ui.sign_in.first.command")), html.Data(createAdmin)),
		html.P(html.Class("caption"), html.T("ui.sign_in.first.after")),
	)
}

func (q *request) zoneField() html.Node {
	return html.Input(html.Type("hidden"), html.Name("zone"), html.DataAttr("zone", ""))
}

func (q *request) personForm(next string, alert html.Part, failed bool) html.Node {
	bad := html.If(failed, html.Aria("invalid", "true"))
	return html.Form(
		html.Class("form"), html.ID("person"), html.Method("post"), html.Action(q.to("/sign-in")), alert, q.leadsTo(next), q.zoneField(),
		html.Div(
			html.Class("field"), html.Label(html.For("name"), html.T("ui.sign_in.name")),
			html.Input(html.ID("name"), html.Name("name"), html.Type("text"), html.AutoComplete("username"), html.MaxLength(256), html.Required, html.AutoFocus, bad),
		),
		html.Div(
			html.Class("field"), html.Label(html.For("password"), html.T("ui.sign_in.password")),
			html.Input(html.ID("password"), html.Name("password"), html.Type("password"), html.AutoComplete("current-password"), html.Required, bad),
		),
		q.directories(), html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.sign_in.submit")),
	)
}

// tokenForm says what a token opens today (008 FR-016).
func (q *request) tokenForm(next string, all, only bool, alert html.Part, failed bool) html.Node {
	field := []html.Part{
		html.ID("token"), html.Name("token"), html.Type("password"), html.AutoComplete("off"), html.Required, html.If(only, html.AutoFocus),
		html.Aria("describedby", "token-help"), html.If(failed, html.Aria("invalid", "true")),
	}
	form := []html.Part{
		html.Class("form"), html.ID("with-token"), html.Method("post"), html.Action(q.to("/sign-in")), alert, q.leadsTo(next), q.zoneField(),
		html.Div(
			html.Class("field"), html.Label(html.For("token"), html.T("ui.sign_in.token")), html.Input(field...),
			html.P(html.ID("token-help"), html.Class("caption"), html.T("ui.sign_in.token.help")),
		),
	}
	submit := html.T("ui.sign_in.submit")
	if all {
		form = append(form, html.Div(
			html.Class("field"),
			html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("monitoring"), html.Value("1"), html.Aria("describedby", "monitoring-help")), html.T("ui.sign_in.monitoring")),
			html.P(html.ID("monitoring-help"), html.Class("caption"), html.T("ui.sign_in.monitoring.help")),
		))
	} else {
		submit = html.T("ui.sign_in.token.open")
		form = append(form, html.P(html.ID("token-opens"), html.T("ui.sign_in.token.monitoring")), html.Input(html.Type("hidden"), html.Name("monitoring"), html.Value("1")))
	}
	class := "primary"
	if !only {
		class = ""
	}
	return html.Form(append(form, html.Button(html.Type("submit"), html.Class(class), submit))...)
}

func signIn(q *request) error {
	if q.form.Has("name") || q.form.Has("password") {
		var e api.Entry
		var err error
		if with := q.form.Get("with"); with != "" {
			e, err = q.EnterDirectory(q.Caller, with, q.form.Get("name"), q.form.Get("password"), q.form.Get("zone"))
		} else {
			e, err = q.EnterPassword(q.Caller, q.form.Get("name"), q.form.Get("password"), q.form.Get("zone"))
		}
		if err != nil {
			return q.signInForm(q.form.Get("next"), "password", new(q.refusal(err)))
		}
		return q.entered(e)
	}
	kind := session.Normal
	if q.form.Get("monitoring") != "" {
		kind = session.Monitoring
	}
	text, err := q.SignIn(q.Caller, q.form.Get("token"), kind, q.form.Get("zone"))
	if err != nil {
		return q.signInForm(q.form.Get("next"), "token", new(q.refusal(err)))
	}
	q.setCookie(text, kind)
	next, ok := q.s.pages.next(q.form.Get("next"))
	if ok && kind == session.Monitoring {
		p, _, _ := q.s.pages.find(http.MethodGet, next.Path())
		ok = p.monitoring
	}
	if !ok {
		next = q.to("/")
	}
	return q.redirect(next)
}

func (q *request) setCookie(text string, kind session.Kind) {
	c := q.cookie(text)
	if kind == session.Monitoring {
		c.MaxAge = int(keepScreen.Seconds())
	}
	http.SetCookie(q.w, c)
}

func signOut(q *request) error {
	q.SignOut(q.Caller)
	c := q.cookie("")
	c.MaxAge = -1
	http.SetCookie(q.w, c)
	return q.redirect(q.to("/sign-in"))
}

// cookie is that of a session. No script can read it, and no other site can
// make the browser send it (R-04).
func (q *request) cookie(text string) *http.Cookie {
	c := &http.Cookie{Name: api.CookieLocal, Value: text, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode}
	if q.Secure {
		c.Name, c.Secure = api.CookieSecure, true
	}
	return c
}

// home leads to the first page that a person may open.
func home(q *request) error {
	if list := q.s.pages.navigation(q.Who, q.monitoring()); len(list) > 0 {
		return q.redirect(q.to(list[0].path))
	}
	return q.show(http.StatusOK, view{title: html.T("ui.home.title"), body: []html.Part{html.Div(html.Class("card empty"), html.P(html.T("ui.home.empty")))}})
}
