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

func signInPage(q *request) error { return q.signInForm(q.params.Get("next"), nil) }

// signInForm shows the form; why says that a sign-in was not accepted. The
// token that was typed is never sent back.
func (q *request) signInForm(next string, why *api.Refusal) error {
	status := http.StatusOK
	token := []html.Part{
		html.ID("token"), html.Name("token"), html.Type("password"), html.AutoComplete("off"), html.Required, html.AutoFocus, html.Aria("describedby", "token-help"),
	}
	form := []html.Part{html.Class("form"), html.Method("post"), html.Action(q.to("/sign-in"))}
	if why != nil {
		status = why.Status
		token = append(token, html.Aria("invalid", "true"))
		form = append(form, html.Div(html.Role("alert"), q.why(why)))
	}
	// Only a page of this table is kept.
	a, ok := q.s.pages.next(next)
	if next = ""; ok {
		next = a.String()
		form = append(form, html.Input(html.Type("hidden"), html.Name("next"), html.Value(next)))
	}
	return q.alone(status, html.T("ui.sign_in.title"), html.Form(append(
		form,
		html.Input(html.Type("hidden"), html.Name("zone"), html.DataAttr("zone", "")),
		html.Div(
			html.Class("field"), html.Label(html.For("token"), html.T("ui.sign_in.token")), html.Input(token...),
			html.P(html.ID("token-help"), html.Class("caption"), html.T("ui.sign_in.token.help")),
		),
		html.Div(
			html.Class("field"),
			html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("monitoring"), html.Value("1"), html.Aria("describedby", "monitoring-help"),
				html.If(q.form.Get("monitoring") != "", html.Checked)), html.T("ui.sign_in.monitoring")),
			html.P(html.ID("monitoring-help"), html.Class("caption"), html.T("ui.sign_in.monitoring.help")),
		),
		html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.sign_in.submit")),
	)...), q.displayForm(next))
}

func signIn(q *request) error {
	kind := session.Normal
	if q.form.Get("monitoring") != "" {
		kind = session.Monitoring
	}
	text, err := q.SignIn(q.Caller, q.form.Get("token"), kind, q.form.Get("zone"))
	if err != nil {
		return q.signInForm(q.form.Get("next"), new(q.refusal(err)))
	}
	c := q.cookie(text)
	if kind == session.Monitoring {
		c.MaxAge = int(keepScreen.Seconds())
	}
	http.SetCookie(q.w, c)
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
