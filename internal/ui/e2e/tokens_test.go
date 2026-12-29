// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

var tokenText = regexp.MustCompile(`^aztapi_[0-9a-f]{16}_[A-Za-z0-9_-]+$`)

// From one token that a team shares to accounts, and a token of a person.
//
// Requirements: 008/FR-011, 008/FR-016, 008/FR-024
func TestTokensScreens(t *testing.T) {
	for _, x := range []struct {
		lang string
		dark bool
	}{{"en", false}, {"es", true}, {"en", true}, {"es", false}} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := webrig.Start(t, "", patient)
			shared, _ := r.Token("operations", []access.Permission{access.ViewCalls, access.ViewRaw, access.ManageNodes})
			r.Token("wall display", []access.Permission{access.ViewCalls})
			ann := r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
			maria := r.Person("maria", accounts.Limits{Nodes: []string{"edge-a"}}, accounts.RoleViewer)
			p := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1000})
			see := func(what string) {
				t.Helper()
				browser.Accessible(t, p)
				shot(p, what+"-"+name)
				if red := browser.Eval[[]string](p, alarming); len(red) > 0 {
					t.Errorf("%s: %q", what, red)
				}
			}
			enter(p, r, ann)
			p.Go(r.URL + "/tokens")
			see("tokens")
			p.Click("#add-token summary")
			see("token-new")

			// The owner, after seeing what the token loses.
			p.Go(r.URL + "/tokens/" + shared)
			browser.Eval[any](p, `(() => { const s = document.querySelector("#owner"); s.value = [...s.options].find(o => o.text === "maria").value; return null })()`)
			p.Follow("#choose-owner button")
			if p.Text("#would-lose") == "" {
				t.Error("it does not say what the token loses")
			}
			see("token-owner")
			p.Follow("#give-now")
			at(t, p, r.URL+"/tokens/"+shared+"?saved=1")

			// Maria finds it in her account, and makes another one.
			p.Follow("form[action='/sign-out'] button")
			enter(p, r, maria)
			p.Go(r.URL + "/account")
			if n := browser.Eval[int](p, `document.querySelectorAll("#tokens tbody tr").length`); n != 1 {
				t.Errorf("%d tokens", n)
			}
			see("account-tokens")
			p.Click("#add-token summary")
			p.Type("#name", "nightly report")
			p.Follow("#new-token button.primary")
			see("token-once")
			secret := p.Text("#token-text")
			if !tokenText.MatchString(secret) {
				t.Fatalf("%q", secret)
			}
			p.Go(r.URL + "/account")
			if browser.Eval[bool](p, `document.documentElement.outerHTML.includes(`+"`"+secret[24:]+"`"+`)`) {
				t.Error("the secret is shown again")
			}

			// Two weeks before the end, the list says it.
			r.Clock.Forward(80 * 24 * time.Hour)
			enter(p, r, maria)
			p.Go(r.URL + "/account")
			if browser.Eval[int](p, `document.querySelectorAll("#tokens .caption.block").length`) < 3 {
				t.Error("it does not say that a token ends soon")
			}
		})
	}
}
