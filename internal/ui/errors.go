// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strconv"

	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// why says what happened, with the code and what to look at. The request ID
// finds it in the log.
func (q *request) why(x *api.Refusal) html.Node {
	c := x.Error.Code
	parts := []html.Part{
		html.P(html.B(html.Data(x.Error.Localized(q.loc)))),
		html.P(html.T(c.ExplanationKey())),
		html.P(html.T("err." + c.ID() + ".check")),
	}
	if x.Wait > 0 {
		parts = append(parts, html.P(html.T("ui.error.wait", strconv.Itoa(x.Wait))))
	}
	return notice("critical", "error", append(parts, html.P(html.Class("caption"), html.T("ui.error.request", q.ID)))...)
}

// errorPage explains an error, inside the frame for who is signed in.
func (q *request) errorPage(x *api.Refusal) error {
	title := html.T("ui.error.title")
	body := []html.Part{q.why(x)}
	var links []html.Part
	if x.Error.Code == errcode.NotForMonitoring { // another session may open it
		next, ok := q.s.pages.next(q.r.URL.RequestURI())
		links = append(links, html.A(html.Class("button"), html.Href(q.signIn(next, ok)), html.T("ui.sign_in.submit")))
	}
	links = append(links, html.A(html.Class("button"), html.Href(q.to("/")), html.T("ui.error.home")))
	body = append(body, html.P(append([]html.Part{html.Class("actions")}, links...)...))
	if q.Who == nil || q.settingUp() {
		return q.alone(x.Status, title, body...)
	}
	return q.show(x.Status, view{title: title, body: body})
}
