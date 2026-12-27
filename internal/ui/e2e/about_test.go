// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const aboutOpen = `document.getElementById("about").open`

// Requirements: 005/FR-005, 005/FR-017, 005/FR-017a
func TestAbout(t *testing.T) {
	r := webrig.Start(t, "")
	source := fmt.Sprintf(`[...document.links].filter((x) => x.checkVisibility() && x.href === %q).length`, r.Config().Server.SourceURL)
	for _, x := range []struct {
		lang, by string
		dark     bool
	}{{"en", "Duke of Wellington", false}, {"en", "Duke of Wellington", true}, {"es", "Duque de Wellington", false}, {"es", "Duque de Wellington", true}} {
		name := fmt.Sprintf("%s-%t", x.lang, x.dark)
		t.Run(name, func(t *testing.T) {
			r.Clock.Forward(20 * time.Second)
			before := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark})
			before.Go(r.URL + "/sign-in")
			if browser.Eval[int](before, source) != 1 {
				t.Error("no link to the source code before signing in")
			}

			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark})
			p.Click("#open-about")
			p.Until(aboutOpen)
			if got := p.Text("#about"); !strings.Contains(got, x.by) || !strings.Contains(got, "https://peker.cloud") {
				t.Errorf("the dialog: %q", got)
			}
			if browser.Eval[int](p, source) != 2 {
				t.Error("no link to the source code in the dialog and the footer")
			}
			browser.Accessible(t, p)
			shot(p, "about-"+name)
			p.Press(kb.Escape)
			p.Until("!" + aboutOpen)
			p.Until(`document.activeElement.id === "open-about"`)
			p.Press(kb.Enter)
			p.Until(aboutOpen)
			p.Click("#about [data-close]")
			p.Until("!" + aboutOpen + ` && document.activeElement.id === "open-about"`)

			p.Go(r.URL + "/about")
			if got := p.Text("main"); !strings.Contains(got, x.by) {
				t.Errorf("the page: %q", got)
			}
			browser.Accessible(t, p)
			shot(p, "about-page-"+name)
			p.Follow("#about a[href='/license']")
			if got := p.Text("body"); !strings.Contains(got, "GNU AFFERO GENERAL PUBLIC LICENSE") {
				t.Error("no text of the license")
			}
		})
	}
	t.Run("no script", func(t *testing.T) {
		r.Clock.Forward(20 * time.Second)
		p := searching(t, r, browser.Options{NoScript: true})
		p.Follow("#open-about")
		at(t, p, r.URL+"/about")
	})
}
