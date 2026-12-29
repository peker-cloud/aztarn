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
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/errcode"
	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/session"
	"github.com/peker-cloud/aztarn/internal/ui/format"
	"github.com/peker-cloud/aztarn/internal/ui/html"
)

// Preferences (FR-028): kept with the identity of a person. Before signing
// in, the language and the theme are in a cookie that says nothing of who.

const (
	displayCookie = "aztarn-display"
	keepDisplay   = 365 * 24 * time.Hour
)

var (
	preferenceFields = []string{"language", "zone", "theme", "page_size", "shortcuts", "assistance"}
	displayFields    = []string{"language", "theme", "next"}
)

// choose decides how this request is answered: what the person prefers, then
// what this browser was told before signing in, then what the browser says.
func (q *request) choose() {
	q.choice = session.DefaultChoice
	if q.Who != nil {
		q.choice = q.s.o.Preferences.Get(q.Who)
	}
	lang, theme := q.display()
	q.theme = cmp.Or(q.choice.Theme, theme)
	q.loc = i18n.For(cmp.Or(q.choice.Language, lang, language(q.r.Header.Values("Accept-Language"))))
	q.format = format.New(q.loc.Lang(), q.location())
}

// display reads the cookie. Whatever is not known in it is nothing.
func (q *request) display() (lang, theme string) {
	c, err := q.r.Cookie(displayCookie)
	if err != nil {
		return "", ""
	}
	lang, theme, _ = strings.Cut(c.Value, ".")
	if !slices.Contains(i18n.Languages, lang) {
		lang = ""
	}
	if !slices.Contains(session.Themes, theme) {
		theme = ""
	}
	return lang, theme
}

// zone is the one of the times of a page; empty when it is not known.
func (q *request) zone() string {
	if q.Session == nil {
		return ""
	}
	return cmp.Or(q.choice.Zone, q.Session.Zone)
}

func (q *request) location() *time.Location {
	if l, err := time.LoadLocation(q.zone()); err == nil {
		return l
	}
	return time.UTC
}

// The names of the languages are the same in every catalog, so that each
// person finds their own.
var languageNames = map[string]string{"en": i18n.Key("ui.language.en"), "es": i18n.Key("ui.language.es")}

var themeNames = map[string]string{"light": i18n.Key("ui.theme.light"), "dark": i18n.Key("ui.theme.dark")}

func selectLanguage(now string, fallback html.Text) html.Node {
	return html.Select(html.ID("language"), html.Name("language"), html.Option(html.Value(""), fallback), html.Each(i18n.Languages, func(l string) html.Node {
		return html.Option(html.Value(l), html.Lang(l), html.If(l == now, html.Selected), html.T(languageNames[l]))
	}))
}

func selectTheme(now string, fallback html.Text) html.Node {
	return html.Select(html.ID("theme"), html.Name("theme"), html.Option(html.Value(""), fallback), html.Each(session.Themes, func(x string) html.Node {
		return html.Option(html.Value(x), html.If(x == now, html.Selected), html.T(themeNames[x]))
	}))
}

var levelNames = map[string]string{
	definitions.LevelOff: i18n.Key("ui.assistance.off"), definitions.LevelMetrics: i18n.Key("ui.assistance.metrics"),
	definitions.LevelFindings: i18n.Key("ui.assistance.findings"), definitions.LevelSuggestions: i18n.Key("ui.assistance.suggestions"),
}

// assistance is the level at which this person reads the calls.
func (q *request) assistance() string { return q.Assistance().Level(q.choice.Assistance) }

func (q *request) selectAssistance(now string) html.Node {
	a := q.Assistance()
	without := html.T("ui.preferences.assistance.default", html.T(levelNames[a.Level("")]).In(q.loc))
	return html.Select(
		html.ID("assistance"), html.Name("assistance"), html.Aria("describedby", "assistance-about"), html.Option(html.Value(""), without),
		html.Each(a.Allowed(), func(l string) html.Node {
			return html.Option(html.Value(l), html.If(l == now, html.Selected), html.T(levelNames[l]))
		}),
	)
}

// displayForm is the choice before signing in. It is a form of its own: a
// token that somebody types does not travel with it.
func (q *request) displayForm(next string) html.Node {
	lang, theme := q.display()
	return html.Form(
		html.Class("line display"), html.ID("display"), html.Method("post"), html.Action(q.to("/sign-in/display")), html.AriaLabel(html.T("ui.sign_in.display")),
		html.If(next != "", html.Input(html.Type("hidden"), html.Name("next"), html.Value(next))),
		html.Div(html.Class("field"), html.Label(html.For("language"), html.T("ui.preferences.language")), selectLanguage(lang, html.T("ui.preferences.of_browser"))),
		html.Div(html.Class("field"), html.Label(html.For("theme"), html.T("ui.preferences.theme")), selectTheme(theme, html.T("ui.preferences.of_system"))),
		html.Button(html.Type("submit"), html.T("ui.preferences.apply")),
	)
}

func chooseDisplay(q *request) error {
	c := session.DefaultChoice
	c.Language, c.Theme = q.form.Get("language"), q.form.Get("theme")
	if err := c.Check(); err != nil {
		return err
	}
	k := &http.Cookie{
		Name: displayCookie, Value: c.Language + "." + c.Theme, Path: "/", HttpOnly: true, Secure: q.Secure, SameSite: http.SameSiteLaxMode, MaxAge: int(keepDisplay.Seconds()),
	}
	if c.Language == "" && c.Theme == "" {
		k.MaxAge = -1
	}
	http.SetCookie(q.w, k)
	next, ok := q.s.pages.next(q.form.Get("next"))
	return q.redirect(q.signIn(next, ok))
}

func preferencesPage(q *request) error {
	c := q.choice
	v := url.Values{"language": {c.Language}, "zone": {c.Zone}, "theme": {c.Theme}, "page_size": {strconv.Itoa(c.PageSize)}, "assistance": {c.Assistance}}
	if c.Assistance != "" {
		v.Set("assistance", q.assistance()) // the maximum can be lower now
	}
	if c.Shortcuts {
		v.Set("shortcuts", "on")
	}
	var said html.Part
	if q.params.Has("saved") {
		said = html.Div(html.ID("kept"), html.Role("status"), notice("", "ok", html.P(html.T("ui.preferences.kept"))))
	}
	return q.preferencesView(http.StatusOK, v, said)
}

func savePreferences(q *request) error {
	size, err := strconv.Atoi(cmp.Or(q.form.Get("page_size"), strconv.Itoa(session.DefaultChoice.PageSize)))
	if err != nil {
		size = 0 // which is not accepted
	}
	level := q.form.Get("assistance")
	if level != "" && !slices.Contains(q.Assistance().Allowed(), level) {
		err = errcode.New(errcode.PreferenceInvalid, errcode.Say(i18n.Key("preferences.error.assistance")))
	} else {
		err = q.s.o.Preferences.Set(q.Who, session.Choice{
			Language: q.form.Get("language"), Zone: strings.TrimSpace(q.form.Get("zone")), Theme: q.form.Get("theme"), PageSize: size, Shortcuts: q.form.Get("shortcuts") != "",
			Assistance: level,
		})
	}
	if errcode.Is(err, errcode.PreferenceInvalid) {
		x := q.refusal(err)
		return q.preferencesView(x.Status, q.form, html.Div(html.ID("why"), html.Role("alert"), q.why(&x)))
	}
	if err != nil {
		return err
	}
	return q.redirect(q.to("/preferences").With("saved", "1"))
}

func (q *request) preferencesView(status int, v url.Values, said html.Part) error {
	about := func(id string, t html.Text) html.Node { return html.P(html.ID(id+"-about"), html.Class("caption"), t) }
	sizes := []html.Part{html.ID("page_size"), html.Name("page_size"), html.Aria("describedby", "page_size-about")}
	for _, n := range session.PageSizes {
		text := strconv.Itoa(n)
		sizes = append(sizes, html.Option(html.Value(text), html.If(text == v.Get("page_size"), html.Selected), html.Data(text)))
	}
	now := q.s.o.Clock.Now()
	form := html.Form(
		html.Class("card body form"), html.ID("preferences"), html.Method("post"), html.Action(q.to("/preferences")),
		html.P(html.Class("secondary"), html.T(map[bool]string{true: i18n.Key("ui.preferences.about.person"), false: i18n.Key("ui.preferences.about")}[q.person()], q.Who.Name)),
		html.Div(
			html.Class("line top"),
			html.Div(html.Class("field about"), html.Label(html.For("language"), html.T("ui.preferences.language")), selectLanguage(v.Get("language"), html.T("ui.preferences.of_browser"))),
			html.Div(html.Class("field about"), html.Label(html.For("theme"), html.T("ui.preferences.theme")), selectTheme(v.Get("theme"), html.T("ui.preferences.of_system"))),
		),
		html.Div(
			html.Class("line top"),
			html.Div(
				html.Class("field about"), html.Label(html.For("zone"), html.T("ui.preferences.zone")),
				html.Input(html.ID("zone"), html.Name("zone"), html.Type("text"), html.Value(v.Get("zone")), html.List("zones"), html.MaxLength(64), html.AutoComplete("off"), html.Placeholder(html.Data(q.Session.Zone)), html.Aria("describedby", "zone-about")),
				html.DataList(html.ID("zones")),
				about("zone", html.T("ui.preferences.zone.about", q.Session.Zone)),
			),
			html.Div(html.Class("field about"), html.Label(html.For("page_size"), html.T("ui.preferences.page_size")), html.Select(sizes...), about("page_size", html.T("ui.preferences.page_size.about"))),
		),
		html.Div(
			html.Class("field about"), html.Label(html.For("assistance"), html.T("ui.preferences.assistance")), q.selectAssistance(v.Get("assistance")),
			about("assistance", html.T("ui.preferences.assistance.about")),
		),
		html.Label(html.Class("check"), html.Input(html.Type("checkbox"), html.Name("shortcuts"), html.Value("on"), html.If(v.Get("shortcuts") != "", html.Checked)), html.T("ui.preferences.shortcuts")),
		html.P(html.ID("example"), html.Class("caption"), html.T("ui.preferences.example", q.format.Time(now), q.format.Decimal(12345.6, 1))),
		html.P(html.Button(html.Type("submit"), html.Class("primary"), html.T("ui.preferences.save"))),
	)
	return q.show(status, view{title: html.T("ui.preferences.title"), script: "preferences.js", body: []html.Part{
		said, form,
		html.Div(html.Class("card"), html.ID("keys"), html.Header(html.H2(html.T("ui.keys.title"))), html.Div(html.Class("body"), q.keys())),
	}})
}

// shortcut is a line of the help. Each one has a control on the page too.
type shortcut struct {
	keys []html.Text // one after the other, or one of them
	or   bool
	what html.Text
}

func (q *request) shortcuts() []shortcut {
	key := func(s ...string) (out []html.Text) {
		for _, x := range s {
			out = append(out, html.Data(x))
		}
		return out
	}
	out := []shortcut{{keys: key("/"), what: html.T("ui.keys.search")}}
	for _, p := range q.s.pages.navigation(q.Who, q.monitoring()) {
		if p.navigation.keys != "" {
			out = append(out, shortcut{keys: key(strings.Fields(p.navigation.keys)...), what: html.T("ui.keys.open", html.T(p.title).In(q.loc))})
		}
	}
	j, k, raw := "j", "k", "r"
	out = append(
		out, shortcut{keys: key(j, "↓"), or: true, what: html.T("ui.keys.next")}, shortcut{keys: key(k, "↑"), or: true, what: html.T("ui.keys.previous")},
		shortcut{keys: []html.Text{html.T("ui.key.home"), html.T("ui.key.end")}, or: true, what: html.T("ui.keys.ends")},
	)
	if !q.monitoring() {
		out = append(out, shortcut{keys: []html.Text{html.T("ui.key.enter")}, what: html.T("ui.keys.enter")}, shortcut{keys: key("→", "←"), or: true, what: html.T("ui.keys.fold")})
		if q.may(access.Rule{Permission: access.ViewRaw}) {
			out = append(out, shortcut{keys: key(raw), what: html.T("ui.keys.raw")})
		}
		out = append(out, shortcut{keys: []html.Text{html.T("ui.key.escape")}, what: html.T("ui.keys.back")})
	}
	return append(out, shortcut{keys: key("?"), what: html.T("ui.keys.help")})
}

// keys is the table of the shortcuts.
func (q *request) keys() html.Node {
	return html.Div(
		html.If(!q.choice.Shortcuts, html.P(html.T("ui.keys.off"))),
		html.Dl(html.Class("pairs keys"), html.Each(q.shortcuts(), func(s shortcut) html.Node {
			term := []html.Part{}
			for i, k := range s.keys {
				if i > 0 {
					between := html.T("ui.keys.then")
					if s.or {
						between = html.T("ui.keys.or")
					}
					term = append(term, html.Data(" "), between, html.Data(" "))
				}
				term = append(term, html.Kbd(k))
			}
			return html.Group(html.Dt(term...), html.Dd(s.what))
		})),
	)
}

// help is the overlay of the shortcuts, on every page.
func (q *request) help() html.Node {
	return html.Dialog(
		html.ID("help"), html.Aria("labelledby", "help-title"), html.H2(html.ID("help-title"), html.T("ui.keys.title")), q.keys(),
		html.P(html.Class("actions"), html.Button(html.Type("button"), html.DataAttr("close", ""), html.T("ui.close"))),
	)
}
