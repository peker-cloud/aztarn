// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/http"

	"github.com/peker-cloud/aztarn"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

const (
	author     = "Benjamín Peker"
	authorSite = "https://peker.cloud"
)

func license(q *request) error {
	return q.Send(http.StatusOK, "text/plain; charset=utf-8", aztarn.License)
}

// aboutPage is the dialog as a page, for who opens it by its address or
// without JavaScript.
func aboutPage(q *request) error {
	return q.show(http.StatusOK, view{title: html.T("ui.about.title"), body: []html.Part{
		html.Div(html.Class("card body about"), html.ID("about"), q.about("")),
	}})
}

// aboutDialog is on every page but its own.
func (q *request) aboutDialog() html.Part {
	if q.page != nil && q.page.path == "/about" {
		return nil
	}
	return html.Dialog(
		html.ID("about"), html.Class("about"), html.Aria("labelledby", "about-title"),
		q.about("about-title"),
		html.P(html.Class("actions"), html.Button(html.Type("button"), html.DataAttr("close", ""), html.T("ui.close"))),
	)
}

// about is what FR-017 asks for. id is that of its title.
func (q *request) about(id string) html.Node {
	made := q.s.o.Build
	commit, date := html.T("ui.about.unknown"), html.T("ui.about.unknown")
	if made.Commit != "" {
		commit = html.Data(made.Commit)
	}
	if !made.Date.IsZero() {
		date = html.Data(q.format.Date(made.Date))
	}
	return html.Div(
		html.Div(
			html.Class("head"), html.Img(html.Class("mark"), html.Src(q.asset("aztarn-icon.svg")), html.Alt(html.Data(""))),
			html.H2(html.If(id != "", html.ID(id)), html.T("ui.about.name")),
		),
		html.Dl(
			html.Class("pairs"),
			html.Div(html.Dt(html.T("ui.about.version")), html.Dd(html.DataAttr("value", "version"), html.Data(storage.BinaryVersion()))),
			html.Div(html.Dt(html.T("ui.about.commit")), html.Dd(
				html.DataAttr("value", "commit"), commit,
				html.If(made.Modified, html.Group(html.Br(), html.Span(html.Class("caption"), html.T("ui.about.modified")))),
			)),
			html.Div(html.Dt(html.T("ui.about.date")), html.Dd(html.DataAttr("value", "date"), date)),
		),
		html.Blockquote(html.P(html.T("ui.about.quotation")), html.P(html.Class("caption"), html.T("ui.about.quotation.by"))),
		html.P(html.T("ui.about.free"), html.Data(" · "), html.A(html.Href(q.to("/license")), html.T("ui.about.license"))),
		html.P(q.source()),
		html.P(html.T("ui.about.made_by", author), html.Data(" · "), html.A(html.Href(html.External(authorSite)), html.Data(authorSite))),
	)
}
