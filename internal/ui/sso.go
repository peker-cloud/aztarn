// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"
	"net/url"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/sso/oidc"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// Signing in with the account of the organization (008 R-11, R-12). A
// provider of OIDC has a button that leads to it, and a directory is a choice
// of the form with the name and the password.

// stateCookie is what the browser keeps while the person is at a provider.
// It is sent when the provider returns them, which the cookie of a session is
// not.
const stateCookie = "aztarn-sso"

func (q *request) providersOf(kind string) (out []api.Provider) {
	for _, p := range q.Visit.Providers() {
		if p.Kind == kind {
			out = append(out, p)
		}
	}
	return out
}

func (q *request) providerLinks(next string) html.Part {
	list := q.providersOf(api.ProviderOIDC)
	if len(list) == 0 {
		return nil
	}
	return html.Div(html.Class("form"), html.ID("providers"), html.Each(list, func(p api.Provider) html.Node {
		to := q.to("/sso/{name}", p.Name)
		if a, ok := q.s.pages.next(next); ok {
			to = to.With("next", a.String())
		}
		return html.Group(
			html.A(html.Class("button"), html.Href(to), html.DataAttr("zone", ""), html.T("ui.sign_in.with", p.Label)),
			html.Group(silent(&p)...),
		)
	}))
}

// silent says that a provider does not answer.
func silent(p *api.Provider) []html.Node {
	if p.State != api.ProviderSilent {
		return nil
	}
	return []html.Node{html.P(html.Class("caption"), html.T("ui.sign_in.silent", p.Label))}
}

// directories chooses where the name and the password are looked up.
func (q *request) directories() html.Part {
	list := q.providersOf(api.ProviderLDAP)
	if len(list) == 0 {
		return nil
	}
	options := []html.Part{html.ID("with"), html.Name("with")}
	said := []html.Part{}
	for _, p := range list {
		options = append(options, html.Option(html.Value(p.Name), html.Data(p.Label)))
		for _, n := range silent(&p) {
			said = append(said, n)
		}
	}
	options = append(options, html.Option(html.Value(""), html.T("ui.sign_in.local")))
	return html.Div(append([]html.Part{html.Class("field"), html.Label(html.For("with"), html.T("ui.sign_in.account_of")), html.Select(options...)}, said...)...)
}

// goToProvider sends the browser to the provider.
func goToProvider(q *request) error {
	name, trial := q.vars["name"], q.params.Get("trial") != ""
	address, state, err := q.GoToProvider(name, q.params.Get("next"), q.params.Get("zone"), trial)
	if err != nil {
		if trial {
			return err
		}
		return q.signInForm(q.params.Get("next"), "provider", new(q.refusal(err)))
	}
	http.SetCookie(q.w, q.stateCookie(name, state, int(oidc.StateFor.Seconds())))
	q.w.Header().Set("Location", address)
	return q.Send(http.StatusSeeOther, typeHTML, nil)
}

func (q *request) stateCookie(name, state string, seconds int) *http.Cookie {
	return &http.Cookie{
		Name: stateCookie, Value: state, Path: q.to("/sso/{name}/callback", name).String(), MaxAge: seconds,
		HttpOnly: true, Secure: q.Secure, SameSite: http.SameSiteLaxMode,
	}
}

// comeBack is where a provider returns people to. The browser does not send
// the cookie of the session with what follows a link of another site, so the
// answer is a page that goes on by itself.
func comeBack(q *request) error {
	name, kept := q.vars["name"], ""
	if c, err := q.r.Cookie(stateCookie); err == nil {
		kept = c.Value
	}
	x, err := q.ComeBack(q.Caller, name, kept, q.params)
	if kept != "" {
		http.SetCookie(q.w, q.stateCookie(name, "", -1))
	}
	if err != nil {
		return q.signInForm(x.Next, "provider", new(q.refusal(err)))
	}
	to, ok := q.s.pages.next(x.Next)
	if !ok {
		to = q.to("/")
	}
	if x.Trial != "" {
		to = q.to("/sso").With("trial", x.Trial)
	} else {
		q.setCookie(x.Cookie, session.Normal)
	}
	return q.goOn(to)
}

// goOn is a page that loads another one of Aztarn at once.
func (q *request) goOn(to html.Address) error {
	return q.document(http.StatusOK, html.Document{
		Title: html.T("ui.again.title"), Again: to,
		Body: []html.Part{html.Main(html.Class("alone"), html.P(html.A(html.Href(to), html.T("ui.again.link"))))},
	})
}

// onlyKnown leaves aside the parameters that another site added.
func onlyKnown(all url.Values, names []string) url.Values {
	out := url.Values{}
	for _, n := range names {
		if all.Has(n) {
			out.Set(n, all.Get(n))
		}
	}
	return out
}
