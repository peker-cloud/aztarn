// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build ssolab

package main

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-ldap/ldap/v3"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/api"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// leave takes somebody out of the group.
func (l *lab) leave(name string) error {
	r := ldap.NewModifyRequest(group("ops"), nil)
	r.Delete("member", []string{person(name)})
	return l.conn.Modify(r)
}

type visitor struct {
	*http.Client
	t *testing.T
	r *webrig.Rig
}

func (p *visitor) read(res *http.Response, err error) (*url.URL, int, string) {
	p.t.Helper()
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return res.Request.URL, res.StatusCode, string(b)
}

func (p *visitor) in() bool {
	p.t.Helper()
	p.r.Clock.Forward(time.Second)
	at, status, _ := p.read(p.Get(p.r.URL + "/account"))
	return status == http.StatusOK && at.Path == "/account"
}

var form = regexp.MustCompile(`<form[^>]*action="([^"]+)"`)

// Section 8 of the quickstart, with real servers.
//
// Requirements: 008/FR-003, 008/FR-012, 008/FR-017, 008/FR-018
func TestWithRealProviders(t *testing.T) {
	port, err := free()
	if err != nil {
		t.Fatal(err)
	}
	public := "http://127.0.0.1:" + port
	l, stop, err := start(t.Context(), t.TempDir(), public)
	t.Cleanup(stop)
	if err != nil {
		t.Fatal(err)
	}
	r := webrig.Start(t, "", func(c *config.Config) {
		c.UI.SessionIdle, c.UI.SessionMax = config.Duration(24*time.Hour), config.Duration(30*24*time.Hour)
		c.SSO.PublicURL = public
		c.SSO.OIDC = []config.OIDC{{Name: "corp", Issuer: l.issuer, ClientID: clientID, ClientSecretFile: l.secretFile, Scopes: []string{"openid", "profile", "groups", "offline_access"}}}
		c.SSO.LDAP = []config.LDAP{{
			Name: "directory", URL: l.ldapURL, CAFile: l.caFile, BindDN: admin, BindPasswordFile: l.secretFile,
			UserBase: "ou=people," + base, Groups: "search", GroupBase: "ou=groups," + base,
		}}
	})
	r.Map("corp", "ops", accounts.Limits{Trunks: []string{"carrier-1"}}, accounts.RoleOperator)
	r.Map("directory", group("ops"), accounts.Limits{}, accounts.RoleViewer)
	local := r.Person("local", accounts.Limits{}, accounts.RoleViewer)
	open := func() *visitor {
		jar, _ := cookiejar.New(nil)
		return &visitor{&http.Client{Jar: jar}, t, r}
	}
	oidc := func(name string) (*visitor, int, string) {
		t.Helper()
		p := open()
		at, status, page := p.read(p.Get(r.URL + "/sso/corp"))
		action := form.FindStringSubmatch(page)
		if status != http.StatusOK || action == nil {
			t.Fatalf("%s: %d %s", at, status, page)
		}
		to, err := at.Parse(strings.ReplaceAll(action[1], "&amp;", "&"))
		if err != nil {
			t.Fatal(err)
		}
		_, status, page = p.read(p.PostForm(to.String(), url.Values{"login": {name}, "password": {password}}))
		return p, status, page
	}
	directory := func(name, password string) (*visitor, int, string) {
		t.Helper()
		p := open()
		_, status, page := p.read(p.PostForm(r.URL+"/sign-in", url.Values{"with": {"directory"}, "name": {name}, "password": {password}}))
		return p, status, page
	}
	account := func(provider string) accounts.Entry {
		t.Helper()
		for _, u := range r.Accounts.Users() {
			if u.Name == "maria" && u.Provider == provider {
				return u
			}
		}
		t.Fatalf("no account of %s", provider)
		return accounts.Entry{}
	}
	token := func(owner string) string {
		t.Helper()
		x, _, err := r.APITokens.Create(access.NewToken{Name: "script", Owner: owner, Permissions: []access.Permission{access.ViewCalls}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return x.ID
	}
	works := func(id string) bool { _, ok := r.APITokens.Identity(id); return ok }

	// A person of a mapped group, and one of none.
	a, _, page := oidc("maria")
	if !a.in() {
		t.Fatal(page)
	}
	if u := account("corp"); !slices.Equal(u.Roles, []string{accounts.RoleOperator}) || !slices.Equal(u.Limits.Trunks, []string{"carrier-1"}) {
		t.Errorf("%+v", u)
	}
	b, _, page := directory("maria", password)
	if !b.in() {
		t.Fatal(page)
	}
	if p, status, page := oidc("nadia"); p.in() || status != http.StatusForbidden || !strings.Contains(page, "AZ-1713") {
		t.Errorf("OIDC without a group: %d", status)
	}
	if p, status, page := directory("nadia", password); p.in() || status != http.StatusForbidden || !strings.Contains(page, "AZ-1713") {
		t.Errorf("LDAP without a group: %d", status)
	}
	if p, status, _ := directory("maria", "another one"); p.in() || status != http.StatusUnauthorized {
		t.Errorf("another password: %d", status)
	}
	ofOIDC, ofLDAP := token(account("corp").ID), token(account("directory").ID)

	// A check with nothing changed, and one without the group.
	r.Clock.Forward(time.Hour)
	at := r.Clock.Now()
	for _, provider := range []string{"corp", "directory"} {
		r.Until("a check of "+provider, func() bool { return !account(provider).GroupsCheckedAt.Before(at.Add(-time.Minute)) })
	}
	if !a.in() || !b.in() {
		t.Fatal("a session ended at a check that confirms it")
	}
	if err := l.leave("maria"); err != nil {
		t.Fatal(err)
	}
	r.Clock.Forward(time.Hour)
	r.Until("the end of the sessions", func() bool { return !a.in() && !b.in() })
	if works(ofLDAP) || works(ofOIDC) {
		t.Error("the tokens work without the group")
	}

	// 31 days without a sign-in, and a new one.
	p, _, _ := oidc("pedro")
	if !p.in() {
		t.Fatal("pedro is not signed in")
	}
	var pedro accounts.Entry
	for _, u := range r.Accounts.Users() {
		if u.Name == "pedro" {
			pedro = u
		}
	}
	id := token(pedro.ID)
	_, _, _ = p.read(p.PostForm(r.URL+"/sign-out", nil))
	r.Clock.Forward(31 * 24 * time.Hour)
	if works(id) {
		t.Error("the token works 31 days after")
	}
	if p, _, page := oidc("pedro"); !p.in() || !works(id) {
		t.Errorf("a new sign-in does not bring the token back: %s", page)
	}

	// Both stop.
	stop()
	r.Clock.Forward(time.Hour)
	r.Until("their state", func() bool {
		return !slices.ContainsFunc(r.SignOn.Providers(), func(p api.Provider) bool { return p.State != "silent" })
	})
	q := open()
	if _, _, _ = q.read(q.PostForm(r.URL+"/sign-in", url.Values{"name": {local.Name}, "password": {webrig.Password}})); !q.in() {
		t.Error("a local account cannot sign in")
	}
}
