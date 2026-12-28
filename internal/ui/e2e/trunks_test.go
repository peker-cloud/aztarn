// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// into fills a field without the keys.
func into(p *browser.Page, id, value string) {
	browser.Eval[bool](p, fmt.Sprintf(`(document.getElementById(%q).value = %q, true)`, id, value))
}

func rowOf(p *browser.Page, attribute, name string) string {
	return plain(browser.Eval[string](p, fmt.Sprintf(`document.querySelector('tr[data-%s="%s"]')?.textContent ?? ""`, attribute, name)))
}

// The scenarios of trunks and numbers: defining them with a preview, a call
// that goes through two, and a rule that is not enabled for one.
//
// Requirements: 006/FR-009, 006/FR-022, 006/FR-023, 006/FR-030, 006/FR-031, 006/FR-032, 006/FR-034
func TestTrunks(t *testing.T) {
	for _, x := range []struct {
		lang                                string
		dark                                bool
		none, unsaved, overlap, now, absent string
	}{
		{"en", false, "No trunk is defined", "Nothing is saved yet", "carrier-a, everything (Outgoing)", "Saved now: Theirs", "Without a trunk"},
		{"es", true, "No hay troncales definidas", "Todavía no se guardó nada", "carrier-a, everything (Salientes)", "Guardado ahora: Theirs", "Sin troncal"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			r := webrig.Start(t, "", func(c *config.Config) { c.Timeouts.CloseGrace = config.Duration(time.Second) })
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1300})
			seen := func(p *browser.Page, shown string) {
				t.Helper()
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", shown, wide)
				}
				browser.Accessible(t, p)
				shot(p, "trunks-"+shown+"-"+name)
				r.Clock.Forward(5 * time.Second)
			}
			call := func(id, to string, hops int) string {
				at := r.Clock.Now()
				r.Play(webrig.Message{At: at, First: "INVITE sip:" + to + "@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE", To: "<sip:" + to + "@example.com>"})
				if hops > 1 {
					r.Play(webrig.Message{At: at.Add(10 * time.Millisecond), First: "INVITE sip:" + to + "@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE", To: "<sip:" + to + "@example.com>", Src: webrig.Bob, Dst: "203.0.113.30:5060"})
				}
				return r.Live(id, hops)
			}
			end := func(id string) {
				at := r.Clock.Now()
				r.Play(
					webrig.Message{At: at, First: "SIP/2.0 486 Busy Here", CallID: id, CSeq: "1 INVITE", Src: webrig.Bob, Dst: webrig.Alice},
					webrig.Message{At: at.Add(time.Millisecond), First: "ACK sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 ACK"},
				)
			}
			stored := func(query string) int {
				n := 0
				r.Until("the call in "+query, func() bool {
					r.Clock.Forward(5 * time.Second)
					p.Go(r.URL + "/search?last=1h&q=" + query)
					n = browser.Eval[int](p, `document.querySelectorAll("tbody tr[data-row]").length`)
					return n > 0
				})
				return n
			}

			call("before@example.com", "05550002", 1)
			end("before@example.com")
			stored("to:05550002")
			p.Do(blur())
			p.Press("gt")
			p.Until(`location.pathname === "/trunks" && document.readyState === "complete"`)
			if got := p.Text("main"); !strings.Contains(got, x.none) {
				t.Errorf("without trunks: %q", got)
			}
			seen(p, "none")

			// 3: before saving, what would match and how it would be written.
			define := func(name, label, matches, numbers string) {
				p.Go(r.URL + "/trunks/edit")
				into(p, "name", name)
				into(p, "label", label)
				into(p, "addresses", matches)
				into(p, "numbers", numbers)
			}
			define("everything", "", "0.0.0.0/0 port=5060", "")
			into(p, "priority", "1")
			p.Follow("#save")
			define("carrier-a", "Carrier A", "198.51.100.0/24", "callee prefix=0 remove=1 add=99")
			p.Follow("#see")
			if got := p.Text("#preview"); !strings.Contains(got, x.unsaved) || !strings.Contains(plain(got), x.overlap) {
				t.Errorf("the preview is %q", got)
			}
			if got := rowOf(p, "preview", "carrier-a"); !strings.Contains(got, "05550002 → 995550002") {
				t.Errorf("the numbers are %q", got)
			}
			seen(p, "preview")
			p.Follow("#save")
			if got := rowOf(p, "trunk", "carrier-a"); !strings.Contains(got, "Carrier A") {
				t.Errorf("the trunk is %q", got)
			}
			define("customer", "", "192.0.2.0/24\n203.0.113.0/24", "")
			p.Follow("#save")
			seen(p, "list")

			// 1, 2 and 5: new calls have both trunks and the number written in
			// one form; those from before stay as they were.
			uuid := call("after@example.com", "05550003", 1)
			p.Go(r.URL + "/live")
			p.Until(`document.querySelectorAll("#rows tr").length === 1`)
			if got := browser.Eval[string](p, fmt.Sprintf(`document.querySelector('#rows tr[data-row="%s"]').textContent`, uuid)); !strings.Contains(got, "customer → Carrier A") {
				t.Errorf("the live call is %q", got)
			}
			// One that the script writes.
			another := call("third@example.com", "05550004", 1)
			p.Until(fmt.Sprintf(`document.querySelector('#rows tr[data-row="%s"]')?.textContent.includes("customer → Carrier A")`, another))
			seen(p, "live")
			p.Go(r.URL + "/calls/" + uuid)
			if got := p.Text(`[data-value="trunks"]`); got != "customer → Carrier A" {
				t.Errorf("the call has %q", got)
			}
			end("after@example.com")
			for _, query := range []string{"trunk:customer", "trunk:carrier-a", "trunk.in:customer", "trunk.out:carrier-a", "to:995550003"} {
				if n := stored(query); n != 1 {
					t.Errorf("%s: %d calls", query, n)
				}
			}
			if got := p.Text("tbody"); !strings.Contains(got, "customer → Carrier A") || !strings.Contains(got, "05550003") {
				t.Errorf("the stored call is %q", got)
			}
			if n := stored("trunk:none"); n != 1 {
				t.Errorf("%d calls without a trunk", n)
			}

			// 3 of the findings: a rule that is not enabled for a trunk.
			off := map[string]string{"en": "not enabled for this call, its node or its trunks", "es": "no está habilitada para esta llamada, su nodo o sus troncales"}[x.lang]
			evaluated := func(uuid string) string {
				p.Go(r.URL + "/calls/" + uuid)
				return plain(browser.Eval[string](p, `document.getElementById("not-evaluated")?.textContent ?? "no list"`))
			}
			if got := evaluated(uuid); strings.Count(got, off) != 1 {
				t.Errorf("before: %q", got)
			}
			p.Go(r.URL + "/rules/sip.auth-loop?scope=trunk:carrier-a")
			into(p, "enabled", "off")
			p.Follow("#rule button.primary")
			uuid = call("disabled@example.com", "05550005", 1)
			end("disabled@example.com")
			stored("to:995550005")
			if got := evaluated(uuid); strings.Count(got, off) != 2 {
				t.Errorf("not enabled for the trunk: %q", got)
			}

			// Two people change the same trunk.
			other := browser.Open(t, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1300})
			_, secret := r.Token("other", []access.Permission{access.ViewCalls, access.ManageSettings})
			other.Go(r.URL + "/trunks/edit?trunk=carrier-a")
			signIn(other, secret)
			p.Go(r.URL + "/trunks/edit?trunk=carrier-a")
			into(p, "label", "Theirs")
			p.Follow("#save")
			into(other, "label", "Mine")
			other.Allow("412")
			other.Follow("#save")
			if got := plain(other.Text("#label-now")); got != x.now || browser.Eval[string](other, `document.getElementById("label").value`) != "Mine" {
				t.Errorf("changed meanwhile: %q", got)
			}
			seen(other, "changed")
			other.Follow("#save")
			if got := rowOf(other, "trunk", "carrier-a"); !strings.Contains(got, "Mine") {
				t.Errorf("after saving again: %q", got)
			}
			if got := rowOf(other, "trunk", "none"); !strings.Contains(got, x.absent) {
				t.Errorf("without a trunk: %q", got)
			}

			p.Go(r.URL + "/numbers")
			into(p, "destinations", "one: 99\nwrong")
			p.Allow("400")
			p.Follow("#save")
			if got := p.Text("#not-accepted"); !strings.Contains(got, "destinations:2") {
				t.Errorf("a wrong line: %q", got)
			}
			seen(p, "numbers")
			into(p, "destinations", "one: 99")
			p.Follow("#see")
			seen(p, "numbers-preview")
			p.Follow("#save")
			if browser.Eval[string](p, `document.getElementById("destinations").value`) != "one: 99" {
				t.Error("the group was not saved")
			}
		})
	}
}

// Requirements: 006/FR-034
func TestTrunksOnSmallScreens(t *testing.T) {
	r := quick(t)
	for _, width := range []int{390, 1024, 1920} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			p := searching(t, r, browser.Options{Width: width, Lang: "es"})
			for i, path := range []string{"/trunks", "/trunks/edit?network=192.0.2.10", "/numbers"} {
				p.Go(r.URL + path)
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%d %s: wider than the window: %q", width, path, wide)
				}
				browser.Accessible(t, p)
				shot(p, fmt.Sprintf("trunks-%d-%d", width, i))
				r.Clock.Forward(5 * time.Second)
			}
		})
	}
}
