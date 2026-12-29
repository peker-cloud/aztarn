// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/tenants"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

func patient(c *config.Config) {
	c.Timeouts.CloseGrace = config.Duration(time.Second)
	c.Timeouts.NoMedia, c.Timeouts.Unanswered = config.Duration(5*time.Hour), config.Duration(5*time.Hour)
	c.NonInvite.StoreFull = true
}

// The page where an administrator defines them, in both languages and themes.
//
// Requirements: 008/FR-009, 008/FR-014, 008/FR-020
func TestTenantsScreens(t *testing.T) {
	for _, x := range []struct {
		lang string
		dark bool
	}{{"en", false}, {"es", true}, {"en", true}, {"es", false}} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := webrig.Start(t, "", patient)
			tenants.Fill(t, r)
			ann := r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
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
			p.Go(r.URL + "/tenants")
			see("tenants")
			if text := p.Text("#shared-calls"); text == "" {
				t.Error("it does not say who sees the calls of two")
			}
			p.Follow("#tenants a[href*='" + tenants.TenantA + "']")
			see("tenant")

			// Without the trunk that both share, the calls are of one.
			p.Click("#tenant input[value='" + tenants.TrunkA + "']")
			p.Follow("#tenant button[formaction*='preview']")
			if n := p.Text("#preview [data-preview='" + tenants.TenantB + "'] td:nth-child(2)"); n != "4" {
				t.Errorf("the other one would have %q", n)
			}
			see("tenant-preview")
			p.Click("#tenant input[value='" + tenants.TrunkA + "']")
			p.Follow("#tenant button.primary")
			at(t, p, r.URL+"/tenants?saved=1")

			// Two administrators would only find this in the search.
			p.Follow("#tenants [data-tenant=none] td:last-child a")
			if browser.Eval[int](p, `document.querySelectorAll("[data-row]").length`) != 0 {
				t.Error("every call has a tenant")
			}

			// The limits of a person.
			p.Go(r.URL + "/users")
			p.Click("#add summary")
			p.Click("#limits summary")
			see("user-limits")
			p.Type("#new-user #name", "bea")
			p.Click("#roles input[value=viewer]")
			p.Click("#limits input[name=tenant][value='" + tenants.TenantB + "']")
			p.Follow("#new-user button.primary")
			p.Go(r.URL + "/users")
			if !strings.Contains(p.Text("#users"), "Customer ZQB") && !strings.Contains(p.Text("#users"), tenants.TenantB) {
				t.Errorf("the limit is not in the list: %q", p.Text("#users"))
			}
		})
	}
}

// The seven scenarios of the story, with somebody of each customer.
//
// Requirements: 008/FR-009, 008/FR-014, 008/FR-020, 008/FR-022
func TestCustomersApart(t *testing.T) {
	r := webrig.Start(t, "", patient)
	d := tenants.Fill(t, r)
	ids := map[string]string{}
	of := func(name, tenant, lang string) *browser.Page {
		who := r.Person(name, accounts.Limits{Tenants: []string{tenant}}, "operator")
		ids[name] = who.ID
		p := browser.Open(t, browser.Options{Lang: lang, Height: 1000})
		enter(p, r, who)
		return p
	}
	ann, bea := of("ann", tenants.TenantA, "en"), of("bea", tenants.TenantB, "es")
	has := func(p *browser.Page, id string) bool {
		return browser.Eval[bool](p, "!!"+row(id))
	}

	// 1. The call of the other one, by its address, does not exist.
	ann.Allow("404")
	answer := func(uuid string) string { // without the ID of the request
		ann.Go(r.URL + "/calls/" + uuid)
		return regexp.MustCompile(`[0-9A-Z]{26}`).ReplaceAllString(ann.Text("main"), "")
	}
	missing := answer(d.B.Stored)
	if answer("018f0000-0000-7000-8000-000000000001") != missing || strings.Contains(strings.ToLower(missing), tenants.Mark) {
		t.Errorf("it is another answer: %q", missing)
	}

	// 3. A leg outside the access is only told.
	ann.Go(r.URL + "/calls/" + d.A.Stored + "/whole")
	if text := ann.Text("main"); !strings.Contains(text, "outside what you can see") {
		t.Errorf("nothing says that there is another leg: %.900q", text)
	}
	shot(ann, "tenant-legs")

	// 4. Since when there is data. 5. The calls of nobody are not there.
	ann.Go(r.URL + "/search?last=24h")
	if ann.Text("#data-since") == "" || !has(ann, d.A.Stored) || !has(ann, d.Shared.Stored) || has(ann, d.B.Stored) {
		t.Error("the search of ann")
	}
	browser.Accessible(t, ann)
	shot(ann, "tenant-search")
	bea.Go(r.URL + "/search?last=24h")
	if has(bea, d.A.Stored) || !has(bea, d.Shared.Stored) || !has(bea, d.B.Stored) {
		t.Error("the search of bea")
	}

	// 6. Both see the shared one whole, without the names of the other.
	for _, x := range []struct {
		p           *browser.Page
		other, name string
	}{{ann, "Carrier ZQB", "Other trunk"}, {bea, "Carrier A", "Otra troncal"}} {
		x.p.Go(r.URL + "/calls/" + d.Shared.Stored)
		text := x.p.Text("main")
		if strings.Contains(text, x.other) || !strings.Contains(text, x.name) || !strings.Contains(text, "198.51.100.20") || !strings.Contains(text, "192.0.2.10") {
			t.Errorf("the shared call: %.900q", text)
		}
	}
	shot(ann, "tenant-shared-call")

	// 2. The panels, side by side, while calls begin.
	for _, p := range []*browser.Page{ann, bea} {
		p.Go(r.URL + "/live")
		p.Until(connected)
	}
	a, b := d.Call("a"), d.Call("b")
	ann.Until("!!" + row(a.UUID))
	bea.Until("!!" + row(b.UUID))
	if has(ann, b.UUID) || has(bea, a.UUID) || has(ann, d.B.Live) || !has(ann, d.Shared.Live) || !has(bea, d.Shared.Live) {
		t.Error("a panel has a call of the other one")
	}
	if text := browser.Eval[string](ann, "document.documentElement.outerHTML"); strings.Contains(strings.ToLower(text), tenants.Mark) {
		t.Error("the page of ann has something of the other one")
	}
	shot(ann, "tenant-live")

	// 7. Other limits while the panel is open.
	began := time.Now()
	r.Limit(ids["ann"], accounts.Limits{Tenants: []string{tenants.TenantB}})
	ann.Until("!!" + row(b.UUID) + " && !" + row(a.UUID))
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the limits took %s", took)
	}
}

// Requirements: 008/FR-014
func TestInstallationWithoutTenants(t *testing.T) {
	r := webrig.Start(t, "")
	ann := r.Person("ann", accounts.Limits{}, accounts.RoleAdmin)
	one := ring(r, "one@example.com")
	p := browser.Open(t, browser.Options{Lang: "en"})
	enter(p, r, ann)
	for _, path := range []string{"/live", "/search?last=1h", "/calls/" + one, "/findings", "/quality", "/concurrency", "/trunks", "/nodes", "/rules", "/deep-searches", "/correlation", "/system", "/account"} {
		p.Go(r.URL + path)
		if text := strings.ToLower(p.Text("main")); strings.Contains(text, "tenant") {
			t.Errorf("%s speaks of tenants: %.300q", path, text)
		}
	}
	p.Go(r.URL + "/tenants")
	browser.Accessible(t, p)
	if p.Text("main .empty") == "" {
		t.Error("the page does not say that there is none")
	}
	shot(p, "tenants-none")
}
