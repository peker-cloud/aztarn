// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
)

// The scenarios of the findings: a list that begins with what is pending, an
// acknowledgement for everybody, and a rule that is suppressed for a time.
//
// Requirements: 006/FR-015, 006/FR-016, 006/FR-033, 006/FR-034
func TestFindings(t *testing.T) {
	r := withCalls(t)
	const loss = `.finding[data-rule="media.loss"]`
	for _, x := range []struct {
		lang                                          string
		dark                                          bool
		pending, acknowledged, active, planned, ended string
	}{
		{"en", false, "Pending", "Acknowledged by ana-en", "active", "planned", "ended by a person"},
		{"es", true, "Pendiente", "Reconocido por ana-es", "activa", "planificada", "terminada por una persona"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			o := browser.Options{Lang: x.lang, Dark: x.dark, Height: 1300}
			tab := func(who string, permissions []access.Permission) *browser.Page {
				p := browser.Open(t, o)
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
				if n := browser.Eval[int](p, `document.querySelectorAll(".finding:not(.default)").length`); n != 0 {
					t.Errorf("%s: %d colors for thresholds that nobody set", shown, n)
				}
				browser.Accessible(t, p)
				shot(p, "findings-"+shown+"-"+name)
				r.Clock.Forward(5 * time.Second)
			}
			call := r.Calls[crossing][0].String()
			listed := func(p *browser.Page, state string) string {
				t.Helper()
				p.Go(r.URL + "/findings?" + url.Values{"last": {"399d"}, "rule": {"media.loss"}, "state": {state}}.Encode())
				r.Clock.Forward(5 * time.Second)
				return plain(browser.Eval[string](p, fmt.Sprintf(`document.querySelector('tr[data-row="%s"]')?.textContent ?? ""`, call)))
			}

			// 1: from the keys, what is pending, and from there to the call.
			ana.Do(blur())
			ana.Press("gf")
			ana.Until(`location.pathname === "/findings" && document.getElementById("choose") !== null`)
			seen(ana, "recent")
			if got := listed(reader, "pending"); !strings.Contains(got, x.pending) || !strings.Contains(got, "4.8") && !strings.Contains(got, "4,8") {
				t.Errorf("pending: %q", got)
			}
			ana.Go(r.URL + "/findings?last=399d")
			seen(ana, "list")
			ana.Follow(`tr[data-row="` + call + `"] a`)
			at(t, ana, r.URL+"/calls/"+call)

			// 2: acknowledged by one person, seen by another.
			ana.Click(loss + " .acknowledge summary")
			into(ana, "note-media.loss", "The operator has the case open")
			browser.Eval[bool](ana, `(document.getElementById("diagnostics").scrollIntoView(), true)`)
			seen(ana, "acknowledge")
			ana.Follow(loss + " .acknowledge button")
			if got := ana.Text(loss); !strings.Contains(got, x.acknowledged) || !strings.Contains(got, "has the case open") {
				t.Errorf("in the panel: %q", got)
			}
			if got := listed(reader, "pending"); got != "" {
				t.Errorf("it is still pending: %q", got)
			}
			if got := listed(reader, "acknowledged"); !strings.Contains(got, x.acknowledged) {
				t.Errorf("acknowledged: %q", got)
			}
			seen(reader, "acknowledged")
			reader.Go(r.URL + "/calls/" + call)
			if n := browser.Eval[int](reader, `document.querySelectorAll("#diagnostics form.acknowledge, #diagnostics .suppress").length`); n != 0 {
				t.Errorf("who may only look has %d forms", n)
			}
			ana.Follow(loss + " form.acknowledge button")
			if got := listed(reader, "pending"); got == "" {
				t.Error("not pending again")
			}

			// 3: a rule that is suppressed for the node of the call, and a call
			// that ends then.
			ana.Go(r.URL + "/calls/" + call)
			ana.Click(loss + " .suppress summary")
			into(ana, "suppress-reason-media.loss", "Maintenance of the link")
			seen(ana, "suppress")
			ana.Follow(loss + " .suppress button")
			if got := ana.Text("#suppressions"); !strings.Contains(got, x.active) || !strings.Contains(got, "Maintenance of the link") {
				t.Errorf("suppressed: %q", got)
			}
			ana.Click("#suppressions .suppress summary")
			into(ana, "suppress-from", r.Clock.Now().UTC().Add(72*time.Hour).Format("2006-01-02T15:04"))
			into(ana, "suppress-rule", "media.one-way")
			browser.Eval[bool](ana, `(document.getElementById("suppressions").scrollIntoView(), true)`)
			seen(ana, "suppressions")
			ana.Follow("#suppressions .suppress button")
			if got := ana.Text("#suppressions"); !strings.Contains(got, x.planned) {
				t.Errorf("planned: %q", got)
			}
			ana.Follow(`tr[data-state="active"] button`)
			ana.Follow(`tr[data-state="planned"] button`)
			if got := ana.Text("#suppressions"); !strings.Contains(got, x.ended) || browser.Eval[int](ana, `document.querySelectorAll('tr[data-state="active"], tr[data-state="planned"]').length`) != 0 {
				t.Errorf("ended: %q", got)
			}
		})
	}
}

// What a person wrote in a form that was refused is still there.
//
// Requirements: 006/FR-016
func TestSuppressionRefused(t *testing.T) {
	r := withCalls(t)
	p := searching(t, r, browser.Options{Lang: "en", Height: 1300})
	p.Go(r.URL + "/rules")
	p.Click("#suppressions .suppress summary")
	into(p, "suppress-reason", "Kept")
	browser.Eval[bool](p, `(document.getElementById("suppress-from").type = "text", document.getElementById("suppress-from").value = "soon", true)`)
	p.Allow("400")
	p.Follow("#suppressions .suppress button")
	if got := browser.Eval[string](p, `document.getElementById("suppress-reason").value`); got != "Kept" || p.Text("#why") == "" {
		t.Errorf("%q, %q", got, p.Text("#why"))
	}
	browser.Accessible(t, p)
}
