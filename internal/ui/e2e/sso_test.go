// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/ldap"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// An administrator maps a group from the result of a test, and people of the
// organization enter with OIDC and with a directory.
//
// Requirements: 008/FR-017, 008/FR-018, 008/FR-027
func TestAccountsOfTheOrganization(t *testing.T) {
	for _, x := range []struct {
		lang         string
		dark, script bool
	}{{"en", false, true}, {"es", true, true}, {"en", true, true}, {"es", false, true}, {"en", false, false}} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		if !x.script {
			name += "-no-script"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			org := webrig.NewSSO(t)
			r := webrig.Start(t, "", org.Config)
			org.Join(r)
			ann := r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
			p := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark, Zone: "Europe/Madrid", NoScript: !x.script, Height: 1000})
			p.Allow("another host: " + org.OIDC.URL + "/authorize") // only following the link
			see := func(what string) {
				t.Helper()
				if x.script {
					browser.Accessible(t, p)
					shot(p, what+"-"+name)
				}
			}
			p.Go(r.URL + "/sign-in")
			see("sign-in-providers")
			p.Type("#name", ann.Name)
			p.Type("#password", webrig.Password)
			p.Leave(`document.querySelector("#with").value = ""; document.querySelector("#person").requestSubmit()`)
			p.Type("#code", r.Next(ann.Key))
			p.Follow("#step button.primary")

			// The groups of a person of the directory lead to their mapping.
			org.LDAP.Person("carla", "noc")
			p.Go(r.URL + "/sso")
			see("sso")
			p.Type("#test-"+webrig.LDAP, "carla")
			p.Follow("#providers tr:has(#test-" + webrig.LDAP + ") button")
			see("sso-test")
			p.Follow("#groups a")
			p.Click("#roles input[value=viewer]")
			see("sso-add")
			p.Follow("#new-mapping button.primary")
			p.Follow("#mappings tbody a")
			see("sso-mapping")

			// The trial of OIDC says what somebody would get.
			r.Map(webrig.OIDC, "ops", accounts.Limits{}, accounts.RoleOperator)
			org.OIDC.Person("maria", []string{"ops"})
			p.Go(r.URL + "/sso")
			p.Leave(`document.querySelector("a[href*='trial=1']").click()`)
			p.Until(`location.pathname === "/sso" && document.querySelector("#result") !== null && document.readyState === "complete"`)
			if got := p.Text("#result"); !strings.Contains(got, "maria") {
				t.Errorf("the trial: %q", got)
			}
			see("sso-trial")
			p.Follow(".sidebar form button")

			p.Go(r.URL + "/sign-in?next=%2Fsearch")
			p.Leave(`document.querySelector("#providers a").click()`)
			p.Until(`location.pathname === "/search" && document.readyState === "complete"`)
			if got := p.Text(".who"); !strings.Contains(got, "maria") {
				t.Errorf("signed in as %q", got)
			}
			for _, u := range r.Accounts.Users() {
				if u.Name == "maria" {
					if l := r.Sessions.List(access.Ref{Kind: access.KindUser, ID: u.ID}); len(l) != 1 || (l[0].Zone == "Europe/Madrid") != x.script {
						t.Errorf("%+v", l)
					}
				}
			}
			p.Follow(".sidebar form button")

			p.Type("#name", "carla")
			p.Type("#password", ldap.Password)
			p.Follow("#person button.primary")
			if got := p.Text(".who"); !strings.Contains(got, "carla") {
				t.Errorf("signed in as %q", got)
			}
			p.Follow(".sidebar form button")
			org.LDAP.Person("dan")
			p.Type("#name", "dan")
			p.Type("#password", ldap.Password)
			p.Follow("#person button.primary")
			if got := p.Text("[role=alert]"); !strings.Contains(got, "AZ-1713") {
				t.Errorf("without a mapping: %q", got)
			}
			see("sign-in-no-group")
		})
	}
}
