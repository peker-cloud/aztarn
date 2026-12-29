// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// Requirements: 008/FR-017, 008/FR-018, 008/FR-027
func TestProvidersPage(t *testing.T) {
	x := webrig.NewSSO(t)
	x.LDAP.Person("carla", "noc")
	s := open(t, x.Config)
	x.Join(s.Rig)
	boss, viewer := s.enter(s.Person("boss", accounts.Limits{}, accounts.RoleAdmin)), s.enter(s.Person("viewer", accounts.Limits{}, accounts.RoleViewer))
	if r := s.do(asked{path: "/sso", cookie: viewer}); r.StatusCode != http.StatusForbidden {
		t.Errorf("a viewer: %d", r.StatusCode)
	}
	page := s.see("/sso", boss).body
	for _, want := range []string{"Example ID", "Example directory", "/sso/corp?trial=1", `id="no-mappings"`} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q", want)
		}
	}
	for _, never := range []string{x.OIDC.URL, x.LDAP.URL, "cn=reader"} {
		if strings.Contains(page, never) {
			t.Errorf("the page has %q", never)
		}
	}
	test := func(name string) string {
		return text(s.post("/sso-providers/"+webrig.LDAP+"/test", boss, url.Values{"name": {name}}))
	}
	if page := test("carla"); !strings.Contains(page, "carla") || !strings.Contains(page, "cannot enter") || !strings.Contains(page, "group=cn%3Dnoc") {
		t.Errorf("without a mapping: %s", page)
	}
	if page := test("no<body>"); !strings.Contains(page, "Nobody can sign in as no&lt;body&gt;") {
		t.Error(page)
	}
	if page := test(""); !strings.Contains(page, "Example directory answers.") {
		t.Error(page)
	}

	// A mapping from the group of the test, a refusal, a change and its end.
	group := "cn=noc," + "ou=groups,dc=example,dc=com"
	if page := s.see("/sso?provider=directory&group="+url.QueryEscape(group), boss).body; !strings.Contains(page, `value="`+group+`"`) || !strings.Contains(page, `<details id="add" open`) {
		t.Errorf("the group is not in the form: %s", page)
	}
	if r := s.post("/sso-mappings", boss, url.Values{"provider": {webrig.LDAP}, "group": {group}}); r.StatusCode != http.StatusBadRequest || !strings.Contains(text(r), `value="`+group+`"`) {
		t.Errorf("without a role: %d", r.StatusCode)
	}
	if r := s.post("/sso-mappings", boss, url.Values{"provider": {webrig.LDAP}, "group": {group}, "role": {accounts.RoleViewer}, "trunk": {"carrier-1"}}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("%d %s", r.StatusCode, text(r))
	}
	m := s.Accounts.Mappings()[0]
	at := "/sso-mappings/" + m.ID
	if page := s.see(at, boss).body; !strings.Contains(page, group) || !strings.Contains(page, "carrier-1") {
		t.Error(page)
	}
	if r := s.post(at, boss, url.Values{"version": {"1"}, "role": {accounts.RoleOperator}}); r.StatusCode != http.StatusSeeOther {
		t.Errorf("%d %s", r.StatusCode, text(r))
	}
	if r := s.post(at, boss, url.Values{"version": {"1"}, "role": {accounts.RoleViewer}}); r.StatusCode != http.StatusConflict {
		t.Errorf("an old version: %d", r.StatusCode)
	}
	if r := s.post(at+"/delete", boss, nil); r.StatusCode != http.StatusSeeOther || len(s.Accounts.Mappings()) != 0 {
		t.Errorf("%d", r.StatusCode)
	}
	if r := s.do(asked{path: at, cookie: boss}); r.StatusCode != http.StatusNotFound {
		t.Errorf("a mapping that is not there: %d", r.StatusCode)
	}
}

// Requirements: 008/FR-003, 008/FR-017
func TestSignInPageOffersTheProviders(t *testing.T) {
	x := webrig.NewSSO(t)
	s := open(t, x.Config)
	x.Join(s.Rig)
	s.Person("local", accounts.Limits{}, accounts.RoleViewer)
	r := s.do(asked{path: "/sign-in?next=%2Fsearch"})
	page := text(r)
	for _, want := range []string{"Sign in with Example ID", `href="/sso/corp?next=%2Fsearch"`, "Example directory", "Aztarn (local account)"} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q in %s", want, page)
		}
	}
	// The way to the provider keeps what proves who began it in a cookie that
	// only the way back gets.
	r = s.do(asked{path: "/sso/corp"})
	if r.StatusCode != http.StatusSeeOther || !strings.HasPrefix(r.Header.Get("Location"), x.OIDC.URL) || len(r.Cookies()) != 1 {
		t.Fatalf("%d %v", r.StatusCode, r.Header)
	}
	if c := r.Cookies()[0]; !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/sso/corp/callback" || c.MaxAge != 600 {
		t.Errorf("%+v", c)
	}
	for path, status := range map[string]int{
		"/sso/directory": 404, "/sso/other": 404, "/sso/other/callback": 404, "/sso/corp?what=1": 400,
		"/sso/corp/callback": 409, "/sso/corp/callback?state=x&code=y&session_state=z": 409,
	} {
		if r := s.do(asked{path: path}); r.StatusCode != status || strings.Contains(r.Header.Get("Set-Cookie"), "aztarn-session") {
			t.Errorf("%s: %d", path, r.StatusCode)
		}
	}
	if r := s.post("/sign-in", "", url.Values{"with": {"corp"}, "name": {"a"}, "password": {"b"}}); r.StatusCode != http.StatusBadRequest {
		t.Errorf("a provider that is not a directory: %d", r.StatusCode)
	}
}
