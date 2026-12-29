// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/storage"
	"github.com/peker-cloud/aztarn/internal/ui/assets"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

func (q *request) asset(name string) html.Address {
	return q.to("/assets/{hash}/{file}", assets.Hash(), name)
}

// view is a page inside the frame.
type view struct {
	title  html.Text
	body   []html.Part
	script string    // a file of assets/js, besides app.js
	side   html.Part // of the sidebar, below the navigation
}

// show sends a page inside the frame, for who is signed in.
func (q *request) show(status int, v view) error {
	class := "window"
	if q.page != nil && q.page.wide {
		class = "window wide"
	}
	content := append([]html.Part{html.Class("content"), html.ID("content")}, q.notices()...)
	var modules []html.Address
	if v.script != "" {
		modules = append(modules, q.asset(v.script))
	}
	return q.document(status, html.Document{Title: v.title, Modules: modules, Body: []html.Part{
		html.A(html.Class("skip"), html.Href(q.here().At("content")), html.T("ui.skip")),
		html.Div(
			html.Class(class),
			html.Div(html.Class("sidebar"), q.brand(), q.navigation(), v.side, q.savedList(), q.footer()),
			html.Div(
				html.Header(html.Class("toolbar"), html.H1(html.Class("title"), v.title)),
				html.Main(append(content, v.body...)...),
			),
		),
		html.P(html.ID("said"), html.Class("unseen"), html.Role("status")),
		q.help(), q.aboutDialog(),
	}})
}

// here is the address of this page, or the first one when it is not one that
// can be asked for again.
func (q *request) here() html.Address {
	if a, ok := q.s.pages.next(q.r.URL.RequestURI()); ok {
		return a
	}
	return q.to("/")
}

func (q *request) brand() html.Node {
	return html.A(html.Class("brand"), html.Href(q.to("/")), html.Img(html.Src(q.asset("aztarn-icon.svg")), html.Alt(html.Data(""))), html.T("ui.brand"))
}

// navigation lists the pages that this person may open.
func (q *request) navigation() html.Part {
	list := q.s.pages.navigation(q.Who, q.monitoring())
	if len(list) == 0 {
		return nil
	}
	return html.Nav(html.AriaLabel(html.T("ui.navigation")), html.Ul(html.Each(list, func(p *page) html.Node {
		link := []html.Part{html.Href(q.to(p.path)), html.Icon(p.navigation.icon), html.T(cmp.Or(p.navigation.title, p.title))}
		if p.group == "alerts" {
			n := q.activeAlerts()
			link = append(link, html.Span(html.ID("alert-count"), html.Class("count"), html.If(n == 0, html.Hidden), html.Span(html.Class("unseen"), html.T("ui.alerts.count"), html.Data(" ")), html.Span(html.Data(q.format.Number(int64(n))))))
		}
		if p == q.page || q.page != nil && p.group != "" && p.group == q.page.group {
			link = append(link, html.Aria("current", "page"))
		}
		if p.navigation.keys != "" {
			link = append(link, html.DataAttr("key", p.navigation.keys))
		}
		return html.Li(html.A(link...))
	})))
}

func (q *request) footer() html.Node {
	return html.Footer(
		html.P(html.Class("who"), html.Icon(map[bool]string{true: "users", false: "key"}[q.person()]), html.Span(html.Class("unseen"), html.T("ui.signed_in_as")), html.Span(html.Data(q.Who.Name))),
		html.If(q.person(), html.A(html.Class("item"), html.ID("open-account"), html.Href(q.to("/account")), html.If(q.page != nil && q.page.path == "/account", html.Aria("current", "page")), html.Icon("key"), html.T("ui.account.title"))),
		html.A(html.Class("item"), html.Href(q.to("/preferences")), html.If(q.page != nil && q.page.path == "/preferences", html.Aria("current", "page")), html.Icon("preferences"), html.T("ui.preferences.title")),
		html.A(html.ID("open-help"), html.Href(q.to("/preferences").At("keys")), html.DataAttr("dialog", "help"), html.DataAttr("key", "?"), html.T("ui.keys.title")),
		html.A(html.ID("open-about"), html.Href(q.to("/about")), html.If(q.page != nil && q.page.path == "/about", html.Aria("current", "page")), html.DataAttr("dialog", "about"), html.T("ui.about.title")),
		q.source(),
		html.Form(html.Method("post"), html.Action(q.to("/sign-out")), html.Button(html.Type("submit"), html.Class("plain"), html.Icon("sign-out"), html.T("ui.sign_out"))),
	)
}

// source is the link that the license asks for (FR-017a).
func (q *request) source() html.Node {
	return html.A(html.Href(html.External(q.s.o.Build.SourceURL(q.s.o.SourceURL, storage.BinaryVersion()))), html.T("ui.source"))
}

// notices are what a person has to know on every page.
func (q *request) notices() []html.Part {
	now, end := q.s.o.Clock.Now(), q.Who.ExpiresAt
	out := q.systemNotices()
	if q.Who.Kind != access.KindToken || end.Sub(now) > access.TokenNotice {
		return out
	}
	return append(out, notice("warning", "warning", html.T("ui.token.expires", q.Who.Name, q.format.Date(end), q.Who.ID)))
}

// notice says something with an icon and words.
func notice(class, icon string, parts ...html.Part) html.Node {
	return html.Div(html.Class("notice "+class), html.Icon(icon), html.Div(parts...))
}

// alone sends a page without the frame.
func (q *request) alone(status int, title html.Text, parts ...html.Part) error {
	card := append([]html.Part{
		html.Class("card"),
		html.Img(html.Class("mark"), html.Src(q.asset("aztarn-icon.svg")), html.Alt(html.Data(""))),
		html.H1(title),
	}, parts...)
	card = append(card, html.Footer(q.source()))
	return q.document(status, html.Document{Title: title, Body: []html.Part{
		html.Div(html.Class("alone"), html.Main(card...)),
	}})
}
