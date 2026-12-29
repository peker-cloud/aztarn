// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build security

package security

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// Every text as the name of a role, of a person, of a token and of a group,
// and as what a provider says of somebody: in the pages of the access, in the
// result of a trial and in the audit.
//
// Requirements: 005/FR-004, 008/FR-006, 008/FR-018, 008/FR-027
func TestAccountTexts(t *testing.T) {
	org := webrig.NewSSO(t)
	r := webrig.Start(t, "", org.Config)
	org.Join(r)
	r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
	if err := r.Accounts.SetTokenSignIn(accounts.Always, func(_, _ accounts.TokenSignIn) error { return nil }); err != nil {
		t.Fatal(err)
	}
	_, secret := r.Token("person", nil)
	by := accounts.By{Actor: state.Actor{User: "root"}}
	var texts, pages []string
	for i, x := range corpus(t) {
		id := func(id string, err error) (string, bool) {
			if err != nil { // with characters that are not seen, or too long
				return "", false
			}
			return id, true
		}
		role, err := r.Accounts.CreateRole(by, accounts.RoleValues{Name: x, Permissions: []access.Permission{access.ViewCalls}}, func(accounts.ChangedRole) error { return nil })
		if at, ok := id(role.ID, err); ok {
			pages = append(pages, "/roles/"+at)
		}
		u, _, err := r.Accounts.CreateUser(t.Context(), by, accounts.UserValues{Name: fmt.Sprintf("person-%d", i), DisplayName: x, Roles: []string{accounts.RoleViewer}}, nil)
		if at, ok := id(u.ID, err); ok {
			pages = append(pages, "/users/"+at, "/users/"+at+"/delete")
		}
		k, _, err := r.APITokens.Create(access.NewToken{Name: x, Permissions: []access.Permission{access.ViewCalls}, By: state.Actor{User: x}}, nil)
		if at, ok := id(k.ID, err); ok {
			pages = append(pages, "/tokens/"+at)
		}
		m, err := r.Accounts.CreateMapping(by, accounts.MappingValues{Provider: webrig.OIDC, Group: x, Roles: []string{accounts.RoleViewer}}, nil)
		if at, ok := id(m.ID, err); ok {
			pages = append(pages, "/sso-mappings/"+at)
			texts = append(texts, x)
		}
	}
	if len(texts) < 25 {
		t.Fatalf("only %d texts are a group", len(texts))
	}
	pages = append(pages, "/users", "/roles", "/tokens", "/sso")
	p := browser.Open(t, browser.Options{})
	p.Allow("another host: " + org.OIDC.URL)
	signIn(p, r, secret)
	for _, path := range pages {
		p.Go(r.URL + path)
		clean(t, p, path)
		r.Clock.Forward(2 * time.Second)
	}
	for _, x := range texts {
		org.OIDC.Person("maria", []string{x, "other " + x})
		p.Leave(fmt.Sprintf(`location.href = %q`, r.URL+"/sso/"+webrig.OIDC+"?trial=1"))
		p.Until(`location.pathname === "/sso" && document.querySelector("#result") !== null && document.readyState === "complete"`)
		if !strings.Contains(p.Text("#groups"), x) {
			t.Errorf("%q is not in the result: %s", x, p.Text("#groups"))
		}
		clean(t, p, fmt.Sprintf("%q as a group", x))
		r.Clock.Forward(10 * time.Second)
	}
	from, to := r.Clock.Now().Add(-24*time.Hour).UTC(), r.Clock.Now().Add(time.Minute).UTC()
	p.Go(r.URL + "/audit?" + url.Values{"from": {from.Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)}, "action": {"sso.test"}}.Encode())
	if !strings.Contains(p.Text("main"), texts[len(texts)-1]) {
		t.Errorf("the audit does not have the groups: %s", p.Text("main"))
	}
	clean(t, p, "the audit")
}
