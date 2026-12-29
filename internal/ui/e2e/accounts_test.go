// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

var server = accounts.By{Actor: state.Actor{User: "root"}}

func recorded(accounts.Changed) error { return nil }

// enter signs somebody in with their name and password, and their code when
// they have a second factor.
func enter(p *browser.Page, r *webrig.Rig, who webrig.Person) {
	p.Go(r.URL + "/sign-in")
	p.Type("#name", who.Name)
	p.Type("#password", webrig.Password)
	p.Follow("#person button.primary")
	if who.Key != "" {
		p.Type("#code", r.Next(who.Key))
		p.Follow("#step button.primary")
	}
}

// From the password that the command prints to the live panel, in both
// languages and themes (SC-005).
//
// Requirements: 008/FR-002, 008/FR-006, 008/FR-016
func TestFirstAdministrator(t *testing.T) {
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
			r := webrig.Start(t, "")
			_, token := r.Token("wall", nil)
			p := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark, NoScript: !x.script, Height: 900})
			see := func(what string) {
				t.Helper()
				if x.script {
					browser.Accessible(t, p)
					shot(p, what+"-"+name)
				}
			}
			p.Go(r.URL + "/")
			if got := p.Text("#first-account"); !strings.Contains(got, "aztarn collector user create-admin") {
				t.Errorf("without accounts: %q", got)
			}
			see("sign-in-first")
			_, one, err := r.Accounts.CreateAdmin(t.Context(), server, "ann", recorded)
			if err != nil {
				t.Fatal(err)
			}
			p.Go(r.URL + "/")
			see("sign-in-account")
			p.Type("#name", "ann")
			p.Type("#password", "wrong")
			p.Follow("#person button.primary")
			if got := p.Text("[role=alert]"); !strings.Contains(got, "AZ-1701") {
				t.Errorf("refused with %q", got)
			}
			see("sign-in-account-refused")
			p.Type("#name", "ann")
			p.Type("#password", one)
			p.Follow("#person button.primary")
			at(t, p, r.URL+"/sign-in/password")
			see("setup-password")
			p.Type("#new", webrig.Password)
			p.Type("#again", webrig.Password)
			p.Follow("#step button.primary")
			at(t, p, r.URL+"/sign-in/enroll")
			see("setup-enroll")
			p.Click("#by-hand summary")
			key := p.Text("#factor-key")
			p.Type("#code", "000000")
			p.Follow("#step button.primary")
			if got := p.Text("[role=alert]"); !strings.Contains(got, "AZ-1704") {
				t.Errorf("a wrong code: %q", got)
			}
			p.Type("#code", r.Next(key))
			p.Follow("#step button.primary")
			if got := strings.Fields(p.Text("#codes")); len(got) != 10 {
				t.Errorf("codes %q", got)
			}
			see("setup-codes")
			p.Follow("#go-on")
			at(t, p, r.URL+"/live")
			if got := p.Text(".who"); !strings.Contains(got, "ann") {
				t.Errorf("signed in as %q", got)
			}
			p.Follow(".sidebar form button")

			// From now on a token opens only the monitoring screen.
			if x.script {
				p.Click("#use-token summary")
				see("sign-in-token")
			} else {
				p.Click("#use-token summary")
			}
			p.Type("#token", token)
			p.Follow("#with-token button")
			at(t, p, r.URL+"/live")
			p.Go(r.URL + "/search")
			if got := p.Text("[role=alert], .notice"); !strings.Contains(got, "AZ-1402") {
				t.Errorf("a token opens the search: %q", got)
			}
		})
	}
}

// Requirements: 008/FR-002, 008/FR-006
func TestSignInWithTheKeyboard(t *testing.T) {
	r := webrig.Start(t, "")
	ann := r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
	p := browser.Open(t, browser.Options{})
	p.Go(r.URL + "/search")
	p.Until(`document.activeElement.id === "name"`)
	p.Press("ann")
	p.Press("\t")
	p.Press(webrig.Password)
	p.Press("\r")
	p.Until(`location.pathname === "/sign-in/code" && document.activeElement.id === "code"`)
	p.Press(r.Next(ann.Key))
	p.Press("\r")
	p.Until(`location.pathname === "/search" && document.readyState === "complete"`)

	// Recovered from the server: the former password stops, and everything is
	// set up again.
	one, _, err := r.Accounts.Recover(t.Context(), "ann", recorded)
	if err != nil {
		t.Fatal(err)
	}
	p.Go(r.URL + "/account")
	at(t, p, r.URL+"/sign-in?next=%2Faccount")
	p.Type("#name", "ann")
	p.Type("#password", one)
	p.Follow("#person button.primary")
	p.Type("#new", "another good sentence")
	p.Type("#again", "another good sentence")
	p.Follow("#step button.primary")
	at(t, p, r.URL+"/sign-in/enroll?next=%2Faccount")
}

// Requirements: 008/FR-004, 008/FR-006, 008/FR-008, 008/FR-029
func TestUsersScreens(t *testing.T) {
	for _, x := range []struct {
		lang string
		dark bool
	}{{"en", false}, {"es", true}, {"en", true}, {"es", false}} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := webrig.Start(t, "")
			ann := r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
			r.Person("carl", accounts.Limits{Nodes: []string{"edge-a", "edge-b"}}, accounts.RoleOperator)
			p := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1000})
			see := func(what string) {
				t.Helper()
				browser.Accessible(t, p)
				shot(p, what+"-"+name)
			}
			enter(p, r, ann)
			p.Go(r.URL + "/account")
			see("account")
			p.Follow("#set-factor")
			see("account-factor")
			p.Go(r.URL + "/users")
			see("users")
			p.Click("#add summary")
			p.Type("#new-user #name", "bob")
			p.Click("#roles input[value=viewer]")
			see("users-add")
			p.Follow("#new-user button.primary")
			if got := p.Text("#one-time"); len(strings.TrimSpace(got)) < 20 {
				t.Errorf("the password %q", got)
			}
			see("user-password")
			p.Go(r.URL + "/users")
			p.Follow("#users tbody tr:nth-child(2) a")
			see("user")
			p.Follow("#disable")
			if got := p.Text("#kept"); got == "" {
				t.Error("nothing says that it was kept")
			}
			see("user-disabled")
			p.Follow("#delete")
			see("user-delete")
			p.Follow("#delete-now")
			at(t, p, r.URL+"/users?saved=1")
		})
	}
}
