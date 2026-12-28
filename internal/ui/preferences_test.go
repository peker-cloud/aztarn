// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	parse "golang.org/x/net/html"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/definitions"
	"github.com/peker-cloud/aztarn/internal/session"
)

// root is an attribute of the whole page.
func (x seen) root(name string) string {
	for n := range x.Node.Descendants() {
		if n.Type == parse.ElementNode && n.Data == "html" {
			v, _ := attr(n, name)
			return v
		}
	}
	return ""
}

func (x seen) chosen(id string) string {
	for _, o := range all(all(x.Node, "id", id)[0], "selected", "") {
		v, _ := attr(o, "value")
		return v
	}
	return ""
}

// Requirements: 005/FR-005, 005/FR-008, 005/FR-028
func TestPreferencesPage(t *testing.T) {
	s := open(t)
	id, secret := s.Token("ana", nil)
	_, other := s.Token("luis", nil)
	cookie, screen := s.signIn(secret, false), s.signIn(secret, true)
	page := s.see("/preferences", cookie)
	if page.status != http.StatusOK || page.root("lang") != "en" || page.root("data-theme") != "" || page.root("data-shortcuts") != "" || page.chosen("page_size") != "50" || !strings.Contains(page.one("preferences"), "ana") {
		t.Errorf("%d %q %s", page.status, page.root("lang"), page.one("preferences"))
	}
	form := url.Values{"language": {"es"}, "zone": {" America/Buenos_Aires "}, "theme": {"dark"}, "page_size": {"25"}, "assistance": {"metrics"}}
	if x, to := s.send("/preferences", cookie, form); x.status != http.StatusSeeOther || to != "/preferences?saved=1" {
		t.Fatalf("%d to %q", x.status, to)
	}
	page = s.see("/preferences?saved=1", cookie)
	if page.root("lang") != "es" || page.root("data-theme") != "dark" || page.root("data-shortcuts") != "off" || page.value("zone") != "America/Buenos_Aires" ||
		page.chosen("language") != "es" || page.chosen("theme") != "dark" || page.chosen("page_size") != "25" || page.chosen("assistance") != "metrics" {
		t.Errorf("%s", page.body)
	}
	if !strings.Contains(page.one("kept"), "Se guardaron") || !strings.Contains(page.one("example"), "12.345,6") || !strings.Contains(page.one("example"), "UTC-03:00") {
		t.Errorf("%q %q", page.one("kept"), page.one("example"))
	}
	// The same person elsewhere, also on a wall, and also where something is
	// refused. Somebody else has their own.
	for what, x := range map[string]seen{
		"another session": s.see("/live", s.signIn(secret, false)), "a monitoring screen": s.see("/live", screen), "an unknown page": s.see("/unknown", cookie), "refused": s.see("/search", screen),
	} {
		if x.root("lang") != "es" || x.root("data-theme") != "dark" {
			t.Errorf("%s: %q %q", what, x.root("lang"), x.root("data-theme"))
		}
	}
	if x := s.see("/live", s.signIn(other, false)); x.root("lang") != "en" || x.root("data-theme") != "" {
		t.Error("the preferences of somebody else")
	}

	// What is refused comes back with what was typed, and changes nothing.
	for field, bad := range map[string]string{"zone": "Mars/Base", "language": "fr", "theme": "blue", "page_size": "7", "assistance": "expert"} {
		v := url.Values{"language": {"en"}, "zone": {"UTC"}, "theme": {"light"}, "page_size": {"100"}, "shortcuts": {"on"}}
		v.Set(field, bad)
		x, _ := s.send("/preferences", cookie, v)
		if x.status != http.StatusBadRequest || !strings.Contains(x.one("why"), "AZ-1405") || x.root("lang") != "es" {
			t.Errorf("%s: %d %q", field, x.status, x.one("why"))
		}
		if field == "zone" && (x.value("zone") != bad || x.chosen("page_size") != "100") {
			t.Errorf("came back as %q", x.value("zone"))
		}
	}
	if got := s.Preferences.Get(&access.Identity{Kind: access.KindToken, ID: id}); got != (session.Choice{Language: "es", Zone: "America/Buenos_Aires", Theme: "dark", PageSize: 25, Assistance: "metrics"}) {
		t.Errorf("%+v", got)
	}

	// The revocation deletes them, and says so.
	_, ended, err := s.APITokens.Revoke(id, state.Actor{User: "root"}, nil)
	if err != nil || ended[access.EndedPreferences] != 1 {
		t.Errorf("%v %v", ended, err)
	}
}

// The administrator says how much the screens may say. Who chose more sees the
// most that is allowed, and has the choice back when the limit goes.
//
// Requirements: 006/FR-012
func TestAssistanceWithinTheMaximum(t *testing.T) {
	s := open(t)
	_, secret := s.Token("ana", nil)
	cookie := s.signIn(secret, false)
	level := func(maximum string) {
		t.Helper()
		doc := *s.Definitions.Current().Document()
		doc.Assistance.Maximum = maximum
		if _, err := s.Definitions.Change(s.Definitions.Current().Document().Version, "root", &doc, func(_, _ *definitions.Document) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	offered := func() (out []string) {
		for n := range all(s.see("/preferences", cookie).Node, "id", "assistance")[0].Descendants() {
			if v, ok := attr(n, "value"); ok {
				out = append(out, v)
			}
		}
		return out
	}
	if got := offered(); !slices.Equal(got, []string{"", "off", "metrics", "findings", "suggestions"}) {
		t.Errorf("without a limit: %q", got)
	}
	choose := func(l string) int {
		x, _ := s.send("/preferences", cookie, url.Values{"assistance": {l}})
		return x.status
	}
	if got := choose("suggestions"); got != http.StatusSeeOther {
		t.Fatal(got)
	}
	level("metrics")
	if got := offered(); !slices.Equal(got, []string{"", "off", "metrics"}) {
		t.Errorf("over the maximum: %q", got)
	}
	if got := s.see("/preferences", cookie).chosen("assistance"); got != "metrics" {
		t.Errorf("shown as %q", got)
	}
	if got := choose("findings"); got != http.StatusBadRequest {
		t.Errorf("over the maximum: %d", got)
	}
	level("")
	if got := s.see("/preferences", cookie).chosen("assistance"); got != "suggestions" {
		t.Errorf("after the limit: %q", got)
	}
}

// Requirements: 005/FR-008, 005/FR-028
func TestDisplayBeforeSigningIn(t *testing.T) {
	s := open(t)
	_, secret := s.Token("person", nil)
	spanish := map[string]string{"Accept-Language": "es-AR,en;q=0.5"}
	get := func(cookie string, header map[string]string) seen {
		t.Helper()
		b := text(s.do(asked{path: "/sign-in?next=%2Fsearch", cookie: cookie, header: header}))
		return seen{Node: parsed(t, b), body: b}
	}
	for header, want := range map[string]string{"es-AR,en;q=0.5": "es", "fr,de": "en", "": "en"} {
		if got := get("", map[string]string{"Accept-Language": header}).root("lang"); got != want {
			t.Errorf("%q: %q", header, got)
		}
	}
	choose := func(v url.Values) *http.Response {
		t.Helper()
		return s.do(asked{method: http.MethodPost, path: "/sign-in/display", form: v})
	}
	r := choose(url.Values{"language": {"en"}, "theme": {"dark"}, "next": {"/search"}})
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/sign-in?next=%2Fsearch" || len(r.Cookies()) != 1 {
		t.Fatalf("%d %q %v", r.StatusCode, r.Header.Get("Location"), r.Cookies())
	}
	c := r.Cookies()[0]
	if c.Value != "en.dark" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.MaxAge <= 0 {
		t.Errorf("%+v", c)
	}
	kept := c.Name + "=" + c.Value
	if x := get(kept, spanish); x.root("lang") != "en" || x.root("data-theme") != "dark" || x.chosen("language") != "en" || x.chosen("theme") != "dark" {
		t.Errorf("not applied: %s", x.body)
	}
	// It goes on after signing in, until the person chooses.
	cookie := s.signIn(secret, false) + "; " + kept
	if x := s.see("/live", cookie); x.root("data-theme") != "dark" {
		t.Error("lost after signing in")
	}
	s.send("/preferences", cookie, url.Values{"theme": {"light"}, "language": {"es"}})
	if x := s.see("/live", cookie); x.root("data-theme") != "light" || x.root("lang") != "es" {
		t.Error("the choice of the person comes first")
	}
	for _, bad := range []string{"fr.blue", "<script>", "", "."} {
		if x := get(c.Name+"="+bad, spanish); x.root("lang") != "es" || x.root("data-theme") != "" {
			t.Errorf("%q: %q %q", bad, x.root("lang"), x.root("data-theme"))
		}
	}
	if r := choose(url.Values{"language": {"fr"}}); r.StatusCode != http.StatusBadRequest || len(r.Cookies()) != 0 {
		t.Errorf("%d %v", r.StatusCode, r.Cookies())
	}
	if r := choose(url.Values{"next": {"https://example.com/"}}); r.Header.Get("Location") != "/sign-in" || r.Cookies()[0].MaxAge >= 0 {
		t.Errorf("%q %v", r.Header.Get("Location"), r.Cookies())
	}
}

// Requirements: 005/FR-028
func TestPageSize(t *testing.T) {
	s := withCalls(t, anyRange)
	_, secret := s.Token("person", nil)
	cookie := s.signIn(secret, false)
	rows := func() int {
		t.Helper()
		x := s.see(find("", "from", "2025-12-01T00:00:00Z", "to", s.Clock.Now().UTC().Format(time.RFC3339)), cookie)
		ids, _ := x.rows()
		return len(ids)
	}
	all := rows()
	if all <= 25 {
		t.Fatalf("only %d calls", all)
	}
	s.send("/preferences", cookie, url.Values{"page_size": {"25"}})
	if got := rows(); got != 25 {
		t.Errorf("%d rows", got)
	}
	if x := s.see("/live", cookie); !strings.Contains(x.body, "size=25") {
		t.Error("the live panel has another size")
	}
}

// The help has the keys that the person can use, and each has a control.
//
// Requirements: 005/FR-007
func TestShortcutsHelp(t *testing.T) {
	s := open(t)
	_, any := s.Token("all", nil)
	_, few := s.Token("few", []access.Permission{access.ViewCalls})
	keys := func(x seen) (out []string) {
		for n := range all(x.Node, "id", "help")[0].Descendants() {
			if n.Type == parse.ElementNode && n.Data == "dt" {
				out = append(out, strings.Join(strings.Fields(words(n)), " "))
			}
		}
		return out
	}
	everything, screen, less := keys(s.see("/live", s.signIn(any, false))), keys(s.see("/live", s.signIn(any, true))), keys(s.see("/live", s.signIn(few, false)))
	for _, want := range []string{"/", "g then l", "g then s", "g then d", "g then n", "j or ↓", "k or ↑", "Enter", "→ or ←", "r", "Esc", "?"} {
		if !slices.Contains(everything, want) {
			t.Errorf("no %q in %q", want, everything)
		}
	}
	for what, x := range map[string]struct{ have, not []string }{"a screen": {screen, []string{"g then s", "r", "Enter"}}, "without permissions": {less, []string{"g then d", "r"}}} {
		for _, k := range x.not {
			if slices.Contains(x.have, k) || !slices.Contains(x.have, "?") {
				t.Errorf("%s: %q in %q", what, k, x.have)
			}
		}
	}
}
