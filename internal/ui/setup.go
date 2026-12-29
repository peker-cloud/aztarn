// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"
	"strings"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// The steps of a sign-in after the password (008 R-05): the code of the
// second factor, another password, and a second factor. A session of the kind
// setup opens these pages, and nothing else.

func (q *request) settingUp() bool { return q.Session != nil && q.Session.Kind == session.Setup }

// stepAddress is the page of a step, which then leads to next.
func (q *request) stepAddress(s accounts.Step, next string) html.Address {
	path := map[accounts.Step]string{accounts.StepCode: "/sign-in/code", accounts.StepPassword: "/sign-in/password", accounts.StepEnroll: "/sign-in/enroll"}[s]
	if path == "" {
		path = "/sign-in"
	}
	a := q.to(path)
	if n, ok := q.s.pages.next(next); ok && n != q.to("/") {
		a = a.With("next", n.String())
	}
	return a
}

// entered goes on after a step: to the next one, or to the page that the
// person asked for.
func (q *request) entered(e api.Entry) error {
	if e.Cookie != "" {
		q.setCookie(e.Cookie, session.Normal)
	}
	next := q.form.Get("next")
	if e.Step != "" {
		return q.redirect(q.stepAddress(e.Step, next))
	}
	a, ok := q.s.pages.next(next)
	if !ok {
		a = q.to("/")
	}
	return q.redirect(a)
}

// wanted is where the person goes when everything is done.
func (q *request) wanted() string {
	if q.form != nil {
		return q.form.Get("next")
	}
	return q.params.Get("next")
}

// step shows a page of a step, or leads to the one that is due.
func (q *request) step(s accounts.Step, why *api.Refusal, title html.Text, parts ...html.Part) error {
	if due := q.Step(); due != s {
		return q.redirect(q.stepAddress(due, q.wanted()))
	}
	status := http.StatusOK
	form := []html.Part{html.Class("form"), html.ID("step"), html.Method("post"), html.Action(q.to(q.page.path)), q.leadsTo(q.wanted())}
	if why != nil {
		status = why.Status
		form = append(form, html.Div(html.Role("alert"), q.why(why)))
	}
	return q.alone(status, title, html.Form(append(form, parts...)...), html.Form(
		html.ID("leave"), html.Method("post"), html.Action(q.to("/sign-in/cancel")), html.Button(html.Type("submit"), html.Class("plain"), html.T("ui.setup.cancel")),
	))
}

// typedCode is the field of a code.
func typedCode(id string, label, about html.Text, failed, first bool) html.Node {
	return html.Div(
		html.Class("field"), html.Label(html.For(id), label),
		html.Input(html.ID(id), html.Name(id), html.Type("text"), html.AutoComplete("one-time-code"), html.MaxLength(64), html.Required, html.If(first, html.AutoFocus),
			html.Aria("describedby", id+"-about"), html.If(failed, html.Aria("invalid", "true"))),
		html.P(html.ID(id+"-about"), html.Class("caption"), about),
	)
}

func codePage(q *request) error { return q.codeView(nil) }

func (q *request) codeView(why *api.Refusal) error {
	return q.step(accounts.StepCode, why, html.T("ui.setup.code.title"),
		typedCode("code", html.T("ui.setup.code"), html.T("ui.setup.code.about"), why != nil, true),
		html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.setup.next")),
	)
}

func enterCode(q *request) error {
	e, err := q.EnterCode(q.Caller, q.form.Get("code"))
	switch {
	case errcode.Is(err, errcode.APINotFound): // another step is due
		return q.redirect(q.stepAddress(q.Step(), q.wanted()))
	case err != nil:
		return q.codeView(new(q.refusal(err)))
	}
	return q.entered(e)
}

// newPassword are the fields of a password that somebody chooses. The name
// is for password managers.
func (q *request) newPassword(failed, first bool) html.Node {
	bad := html.If(failed, html.Aria("invalid", "true"))
	return html.Group(
		html.Input(html.Type("text"), html.Name("username"), html.Value(q.Who.Name), html.AutoComplete("username"), html.Hidden),
		html.Div(
			html.Class("field"), html.Label(html.For("new"), html.T("ui.setup.password.new")),
			html.Input(html.ID("new"), html.Name("new"), html.Type("password"), html.AutoComplete("new-password"), html.Required, html.If(first, html.AutoFocus), html.Aria("describedby", "new-about"), bad),
			html.P(html.ID("new-about"), html.Class("caption"), html.T("ui.setup.password.about", accounts.MinPassword)),
		),
		html.Div(
			html.Class("field"), html.Label(html.For("again"), html.T("ui.setup.password.again")),
			html.Input(html.ID("again"), html.Name("again"), html.Type("password"), html.AutoComplete("new-password"), html.Required, bad),
		),
	)
}

// chosen is the password of the form, typed twice.
func (q *request) chosen() (string, error) {
	p := q.form.Get("new")
	if p != q.form.Get("again") {
		return "", errcode.New(errcode.PasswordNotAccepted, html.T("ui.setup.password.differ").In(q.loc))
	}
	return p, nil
}

func passwordPage(q *request) error { return q.passwordView(nil) }

func (q *request) passwordView(why *api.Refusal) error {
	return q.step(accounts.StepPassword, why, html.T("ui.setup.password.title"),
		html.P(html.T("ui.setup.password.why")), q.newPassword(why != nil, true),
		html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.setup.next")),
	)
}

func enterPassword(q *request) error {
	p, err := q.chosen()
	var e api.Entry
	if err == nil {
		e, err = q.EnterNewPassword(q.Caller, p)
	}
	switch {
	case errcode.Is(err, errcode.APINotFound):
		return q.redirect(q.stepAddress(q.Step(), q.wanted()))
	case err != nil:
		return q.passwordView(new(q.refusal(err)))
	}
	return q.entered(e)
}

// scan is the QR code of a second factor, with its key as text.
func (q *request) scan() (html.Node, error) {
	x, err := q.Enrolment()
	if err != nil {
		return nil, err
	}
	path, side, err := x.QR()
	if err != nil {
		return nil, err
	}
	return html.Group(
		html.P(html.T("ui.setup.enroll.scan")),
		html.Shape(side, path, html.Class("qr"), html.AriaLabel(html.T("ui.setup.enroll.qr"))),
		html.Details(
			html.ID("by-hand"), html.Summary(html.T("ui.setup.enroll.by_hand")),
			html.P(html.Class("key-text"), html.Code(html.ID("factor-key"), html.Data(x.Key))),
			html.P(html.Class("caption"), html.T("ui.setup.enroll.settings")),
		),
	), nil
}

func enrollPage(q *request) error { return q.enrollView(nil) }

func (q *request) enrollView(why *api.Refusal) error {
	if q.Step() != accounts.StepEnroll {
		return q.step(accounts.StepEnroll, why, html.Text{})
	}
	scan, err := q.scan()
	if err != nil {
		return err
	}
	return q.step(accounts.StepEnroll, why, html.T("ui.setup.enroll.title"),
		html.P(html.T("ui.setup.enroll.why")), scan,
		typedCode("code", html.T("ui.setup.enroll.code"), html.T("ui.setup.enroll.code.about"), why != nil, why != nil),
		html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.setup.enroll.submit")),
	)
}

func enterEnrolment(q *request) error {
	e, codes, err := q.EnterEnrolment(q.Caller, q.form.Get("code"))
	switch {
	case errcode.Is(err, errcode.APINotFound):
		return q.redirect(q.stepAddress(q.Step(), q.wanted()))
	case err != nil:
		return q.enrollView(new(q.refusal(err)))
	}
	if e.Cookie != "" {
		q.setCookie(e.Cookie, session.Normal)
	}
	next, ok := q.s.pages.next(q.wanted())
	if !ok {
		next = q.to("/")
	}
	return q.alone(http.StatusOK, html.T("ui.codes.title"), q.codesOnce(codes),
		html.P(html.ID("said"), html.Class("unseen"), html.Role("status")),
		html.P(html.A(html.Class("button"), html.ID("go-on"), html.Href(next), html.T("ui.codes.go_on"))))
}

// codesOnce shows recovery codes. They are in this answer and nowhere else.
func (q *request) codesOnce(codes []string) html.Node {
	return html.Div(
		html.Class("form"), notice("notice-level", "key", html.P(html.B(html.T("ui.codes.once"))), html.P(html.T("ui.codes.about"))),
		html.Pre(html.Class("raw codes"), html.ID("codes"), html.DataAttr("once", ""), html.Reached(), html.Role("region"), html.AriaLabel(html.T("ui.codes.title")), html.Data(strings.Join(codes, "\n"))),
		html.P(copyButton("codes")),
	)
}
