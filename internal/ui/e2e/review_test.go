// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// The review of links, by two people at the same time: scenarios 3 and 4 of
// the story.
//
// Requirements: 007/FR-006, 007/FR-022, 007/FR-026
func TestReview(t *testing.T) {
	r := quick(t)
	for _, x := range []struct {
		lang                            string
		dark                            bool
		probable, confirmed, by, reject string
	}{
		{"en", false, "Probable, 82%", "confirmed by a person", "By ana-en", "rejected by a person"},
		{"es", true, "Probable, 82 %", "confirmado por una persona", "Por ana-es", "rechazado por una persona"},
	} {
		t.Run(x.lang, func(t *testing.T) {
			at := r.Clock.Now()
			legs := append(webrig.Transferred("moved-"+x.lang), webrig.Recorder("moved-"+x.lang))
			ids := r.PlayLegs(at, legs)
			r.EndLegs(at, legs)
			r.Resembles(at, ids[2], ids[3], 82)
			tab := func(who string, permissions []access.Permission) *browser.Page {
				p := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1300})
				_, secret := r.Token(who+"-"+x.lang, permissions)
				p.Go(r.URL + "/")
				signIn(p, secret)
				return p
			}
			ana, reader := tab("ana", nil), tab("reader", []access.Permission{access.ViewCalls})
			seen := func(p *browser.Page, shown string) {
				t.Helper()
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", shown, wide)
				}
				browser.Accessible(t, p)
				shot(p, "review-"+shown+"-"+x.lang)
				r.Clock.Forward(5 * time.Second)
			}
			row := `tr[data-row="` + ids[2] + " " + ids[3] + `"]`
			listed := func(p *browser.Page, state string) string {
				t.Helper()
				p.Go(r.URL + "/correlation?last=7d&state=" + state)
				r.Clock.Forward(5 * time.Second)
				return plain(browser.Eval[string](p, "document.querySelector(`"+row+"`)?.textContent ?? ''"))
			}
			legsOf := func(p *browser.Page, id string) int {
				open(p, r, id)
				return len(browser.Eval[[]string](p, legRows))
			}

			ana.Do(blur())
			ana.Press("gc")
			ana.Until(`location.pathname === "/correlation" && document.getElementById("choose") !== null`)
			if got := listed(ana, "pending"); !strings.Contains(got, plain(x.probable)) {
				t.Fatalf("%q", got)
			}
			ana.Click(row + " .answer summary")
			seen(ana, "pending")

			// 4: confirmed by one person, seen by another; method and confidence
			// stay.
			ana.Type(row+" textarea", "The same caller")
			ana.Follow(row + ` button[value="confirmed"]`)
			if got := listed(reader, "confirmed"); !strings.Contains(got, x.by) || !strings.Contains(got, x.confirmed) || !strings.Contains(got, plain(x.probable)) || !strings.Contains(got, "The same caller") {
				t.Errorf("confirmed: %q", got)
			}
			if n := browser.Eval[int](reader, `document.querySelectorAll(".review form").length`); n != 0 {
				t.Errorf("who may only look has %d forms", n)
			}
			if got := listed(reader, "pending"); got != "" {
				t.Errorf("it still waits: %q", got)
			}
			reader.Go(r.URL + "/correlation?last=7d&state=confirmed")
			reader.Follow(row + ` a[href*="/whole?"]`)
			if n := browser.Eval[int](reader, `document.querySelectorAll('input[name="leg"]:checked').length`); n != 2 {
				t.Errorf("%d legs in the flow", n)
			}

			// 3: rejected from the call, which has a leg less for everybody.
			if n := legsOf(ana, ids[2]); n != 4 {
				t.Fatalf("%d legs", n)
			}
			ana.Click("#evidence > summary")
			reject := `#evidence form[action*="` + ids[3] + `"] button[value="rejected"]`
			browser.Eval[bool](ana, "(document.querySelector(`"+reject+"`).closest('details').open = true)")
			browser.Eval[bool](ana, "(document.querySelector(`"+reject+"`).scrollIntoView({block: 'center'}), true)")
			seen(ana, "call")
			ana.Follow(reject)
			if n := len(browser.Eval[[]string](ana, legRows)); n != 3 {
				t.Errorf("%d legs without the rejected one", n)
			}
			if n := legsOf(reader, ids[3]); n != 0 {
				t.Errorf("%d legs from the rejected one", n)
			}
			reader.Click("#rejected summary")
			if got := plain(reader.Text("#rejected")); !strings.Contains(got, x.reject) || !strings.Contains(got, x.by) {
				t.Errorf("rejected: %q", got)
			}
			seen(reader, "rejected")
			ana.Click("#rejected summary")
			ana.Follow(`#rejected button[type="submit"]`)
			if n := legsOf(reader, ids[3]); n != 4 {
				t.Errorf("%d legs after undoing it", n)
			}
		})
	}
}

// Similarity is off until somebody turns it on, two candidates that are as
// good as each other are not linked, and a proposal changes nothing until it
// is applied: scenarios 1, 2 and 5 of the story.
//
// Requirements: 007/FR-003, 007/FR-005, 007/FR-007
func TestSimilarity(t *testing.T) {
	for _, x := range []struct{ lang, saw, ambiguous, withdrawn string }{
		{"en", "Score 99%", "several candidates resemble it equally", "withdrawn: another leg resembles it as much or more"},
		{"es", "Puntaje 99 %", "varios candidatos se parecen por igual", "retirado: otro leg se parece tanto o más"},
	} {
		t.Run(x.lang, func(t *testing.T) {
			r := quick(t)
			p := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.lang == "es", Height: 1400})
			_, secret := r.Token("ana-"+x.lang, nil)
			p.Go(r.URL + "/")
			signIn(p, secret)
			seen := func(shown string) {
				t.Helper()
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", shown, wide)
				}
				browser.Accessible(t, p)
				shot(p, "similarity-"+shown+"-"+x.lang)
				r.Clock.Forward(5 * time.Second)
			}
			play := func(name string, sides int) (ids []string) {
				at := r.Clock.Now()
				legs := webrig.Resembling(name, sides)
				ids = r.PlayLegs(at, legs)
				r.EndLegs(at, legs)
				return ids
			}
			legsOf := func(id string) int {
				open(p, r, id)
				return len(browser.Eval[[]string](p, legRows))
			}

			// 1: off.
			if n := legsOf(play("off", 2)[0]); n != 0 {
				t.Errorf("%d legs with the method off", n)
			}
			p.Go(r.URL + "/correlation/settings")
			p.Click("#method_similarity")
			p.Follow("#save")
			r.Clock.Forward(5 * time.Second)
			ids := play("on", 2)
			if n := legsOf(ids[0]); n != 2 {
				t.Fatalf("%d legs with the method on", n)
			}
			p.Click("#evidence > summary")
			if got := plain(p.Text("#evidence")); !strings.Contains(got, plain(x.saw)) {
				t.Errorf("%q", got)
			}
			seen("link")

			// 2: the leg that comes in resembles two that go out.
			if n := legsOf(play("two", 3)[0]); n != 0 {
				t.Errorf("%d legs with two candidates", n)
			}
			// Said by the method, or by the link when it was linked before the
			// second candidate ended.
			if got := plain(browser.Eval[string](p, `document.body.textContent`)); !strings.Contains(got, x.ambiguous) && !strings.Contains(got, x.withdrawn) {
				t.Errorf("it does not say that there are two candidates: %q", browser.Eval[string](p, `document.getElementById("legs")?.textContent ?? ""`))
			}

			// 5: a proposal.
			r.Reviewed(r.Clock.Now(), 80, 60)
			r.Clock.Forward(time.Minute)
			p.Go(r.URL + "/correlation/settings")
			p.Follow("#to-similarity")
			seen("weights")
			before := r.Definitions.Current().Correlation().Similarity
			p.Follow("#propose")
			seen("proposal")
			if r.Definitions.Current().Correlation().Similarity != before {
				t.Error("a proposal changed something")
			}
			p.Follow("#apply")
			after := r.Definitions.Current().Correlation().Similarity
			if after == before || browser.Eval[string](p, `document.getElementById("weight_numbers").value`) == "25" {
				t.Errorf("it was not applied: %+v", after)
			}
			p.Follow(`#earlier tr[data-version="0"] button`)
			if r.Definitions.Current().Correlation().Similarity != before {
				t.Error("the initial values did not come back")
			}
			seen("earlier")
		})
	}
}
