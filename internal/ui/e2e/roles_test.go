// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// alarming are the texts of a page that are red, besides why a form was
// refused: none of these pages has the
// error code of a call, which are the only ones.
const alarming = `[...document.querySelectorAll("main *")].filter((e) => {
  const [r, g, b] = getComputedStyle(e).color.match(/[\d.]+/g).map(Number);
  return !e.closest("#why") && e.childNodes.length && r > g + 70 && r > b + 70;
}).map((e) => e.outerHTML.slice(0, 120))`

// The four scenarios of the story: a role made from another one, what it
// lacks said by name, a change that its people have on their next page, and
// the last administrator; besides, two administrators at the same time.
//
// Requirements: 008/FR-007, 008/FR-008, 008/FR-010, 008/FR-019, 008/FR-029
func TestRolesScreens(t *testing.T) {
	for _, x := range []struct {
		lang string
		dark bool
	}{{"en", false}, {"es", true}, {"en", true}, {"es", false}} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := webrig.Start(t, "")
			ann := r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
			eve := r.Person("eve", accounts.Limits{}, accounts.RoleAdmin)
			o := browser.Options{Lang: x.lang, Dark: x.dark, Height: 1000}
			p := browser.Open(t, o)
			see := func(what string) {
				t.Helper()
				browser.Accessible(t, p)
				shot(p, what+"-"+name)
				if red := browser.Eval[[]string](p, alarming); len(red) > 0 {
					t.Errorf("%s: %q", what, red)
				}
			}
			enter(p, r, ann)
			p.Go(r.URL + "/roles")
			see("roles")
			p.Follow("#roles a[href$='/operator']")
			see("role-built-in")
			p.Follow("#clone")
			p.Type("#new-role #name", "Carrier support")
			see("role-clone")
			// Without the permission that others need, it says which.
			p.Click("#new-role input[value='calls.view']")
			p.Follow("#new-role button.primary")
			if why := p.Text("#why"); !strings.Contains(why, "AZ-1704") && !strings.Contains(why, "calls.view") {
				t.Errorf("what is missing: %q", why)
			}
			see("role-refused")
			p.Click("#new-role input[value='calls.view']")
			p.Follow("#new-role button.primary")
			role := p.URL()[strings.LastIndex(p.URL(), "/")+1:]
			role, _, _ = strings.Cut(role, "?")
			see("role")

			bob := r.Person("bob", accounts.Limits{}, role)
			his := browser.Open(t, o)
			enter(his, r, bob)
			his.Go(r.URL + "/live")
			his.Until(`document.querySelector("nav a[href='/deep-searches']")`)

			// Two administrators open it, and the second to save has to look.
			q := browser.Open(t, o)
			enter(q, r, eve)
			q.Go(r.URL + "/roles/" + role)
			p.Go(r.URL + "/roles/" + role)
			p.Click("#change-role input[value='deep_search']")
			p.Follow("#change-role button.primary")
			q.Click("#change-role input[value='findings.acknowledge']")
			q.Follow("#change-role button.primary")
			if why := q.Text("#why"); !strings.Contains(why, "AZ-1705") {
				t.Errorf("the second one: %q", why)
			}
			his.Go(r.URL + "/live")
			if browser.Eval[bool](his, `!!document.querySelector("nav a[href='/deep-searches']")`) {
				t.Error("bob still has what was withdrawn")
			}

			// One of the two can leave; the one that is left cannot.
			p.Go(r.URL + "/users/" + eve.ID)
			p.Follow("#disable")
			p.Go(r.URL + "/users/" + ann.ID)
			p.Follow("#disable")
			if why := p.Text("#why"); !strings.Contains(why, "AZ-1706") {
				t.Errorf("the last administrator: %q", why)
			}
			see("last-admin")
		})
	}
}
