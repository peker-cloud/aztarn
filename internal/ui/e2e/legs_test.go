// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const (
	legRows = `[...document.querySelectorAll("table.legs tbody tr")].map((tr) => tr.lastElementChild.textContent)`
	// the leg and the name of each message that is drawn
	flowOf = `[...document.querySelectorAll(".hop:not(.more)")].map((x) => x.querySelector(".leg").textContent + " " + x.querySelector(".name").textContent)`
	// each message as the API has it
	flowInAPI = `fetch("/api/v1/calls/" + document.getElementById("whole").dataset.uuid + "/group/flow").then((x) => x.json()).then((f) => f.messages.map((m) => (f.legs.indexOf(m.leg) + 1) + " " + (m.method ?? m.status + " (" + m.cseq_method + ")")))`
)

// Requirements: 007/FR-004, 007/FR-016, 007/FR-024, 007/FR-026
func TestWholeCall(t *testing.T) {
	r := quick(t)
	at := r.Clock.Now()
	legs := append(webrig.Transferred("moved"), webrig.Recorder("moved"))
	ids := r.PlayLegs(at, legs)
	r.EndLegs(at, legs)
	r.Resembles(at, ids[2], ids[3], 82)
	for _, x := range []struct {
		lang                                      string
		dark                                      bool
		this, sure, probable, order, busy, second string
	}{
		{"en", false, "This call", "Deterministic", "Probable, 82%", "Order between legs: by time. Largest correction: 0 ms.", "486 (INVITE)", "Leg 2, INVITE"},
		{"en", true, "This call", "Deterministic", "Probable, 82%", "Order between legs: by time. Largest correction: 0 ms.", "486 (INVITE)", "Leg 2, INVITE"},
		{"es", false, "Esta llamada", "Determinístico", "Probable, 82 %", "Orden entre legs: por hora. Mayor corrección: 0 ms.", "486 (INVITE)", "Leg 2, INVITE"},
		{"es", true, "Esta llamada", "Determinístico", "Probable, 82 %", "Orden entre legs: por hora. Mayor corrección: 0 ms.", "486 (INVITE)", "Leg 2, INVITE"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark})
			for i, id := range ids {
				open(p, r, id)
				rows := browser.Eval[[]string](p, legRows)
				if len(rows) != 4 || !strings.HasPrefix(rows[i], x.this) {
					t.Fatalf("from leg %d: %q", i+1, rows)
				}
				for n, text := range rows {
					want := x.sure
					if n != i && (n == 3 || i == 3) {
						want = x.probable
					}
					if n != i && !strings.HasPrefix(text, want) {
						t.Errorf("from leg %d, leg %d: %q", i+1, n+1, text)
					}
				}
				if wide := browser.Eval[[]string](p, strings.Replace(inside, ".scroll *", ".scroll *, .ladder *", 1)); len(wide) != 0 {
					t.Errorf("wider than the window: %q", wide)
				}
			}
			open(p, r, ids[0])
			p.Click("#evidence summary")
			p.Click("#methods summary")
			browser.Accessible(t, p)
			shot(p, "legs-"+name)

			// One action from any leg.
			p.Follow("#whole")
			p.Until(drawn)
			want := browser.Eval[[]string](p, flowInAPI)
			if got := browser.Eval[[]string](p, flowOf); !slices.Equal(got, want) || len(got) != 21 {
				t.Errorf("%q, want %q", got, want)
			}
			if got := p.Text("#order"); got != x.order {
				t.Errorf("order %q", got)
			}
			if odd := browser.Eval[[]string](p, notRed); len(odd) != 0 {
				t.Errorf("red is for error codes: %q", odd)
			}
			if wide := browser.Eval[[]string](p, strings.Replace(inside, ".scroll *", ".scroll *, .ladder *", 1)); len(wide) != 0 {
				t.Errorf("wider than the window: %q", wide)
			}
			if said := browser.Eval[[]string](p, `[...document.querySelectorAll(".hop .unseen")].map((x) => x.textContent)`); !slices.ContainsFunc(said, func(s string) bool { return strings.HasPrefix(s, x.second) }) {
				t.Errorf("a reader does not hear the leg: %q", said)
			}
			browser.Accessible(t, p)
			shot(p, "whole-"+name)

			// The captured text of a message of another leg.
			n := readings(r)
			p.Press("jjj")
			p.Until(`document.activeElement.matches(".hop")`)
			p.Press(kb.Enter)
			p.Until(`document.querySelector("#raw pre")?.textContent.includes("Call-ID: moved-")`)
			if got := readings(r) - n; got != 1 {
				t.Errorf("%d readings", got)
			}
			if sent(t, p, "m") == "" {
				t.Error("the address does not have the message")
			}
			browser.Accessible(t, p)
			shot(p, "whole-raw-"+name)
			p.Press(kb.Escape)
			p.Until(`document.getElementById("raw").hidden`)

			// Two of the legs.
			p.Click(`input[name=leg][value="` + ids[1] + `"]`)
			p.Click(`input[name=leg][value="` + ids[3] + `"]`)
			p.Follow("#choice button")
			p.Until(drawn)
			if got := browser.Eval[[]string](p, flowOf); len(got) != 12 || slices.ContainsFunc(got, func(s string) bool { return s[0] == '2' || s[0] == '4' }) {
				t.Errorf("two legs: %q", got)
			}
			p.Press(kb.Escape)
			p.Until(`document.getElementById("call")?.dataset.uuid === "` + ids[0] + `"`)
		})
	}
}

// A leg that begins while somebody looks appears by itself.
//
// Requirements: 007/FR-001, 007/FR-024
func TestLegsInProgress(t *testing.T) {
	r := quick(t)
	at := r.Clock.Now()
	legs := webrig.Transferred("live")
	first := r.PlayLegs(at, legs[:1])
	p := searching(t, r, browser.Options{})
	_, secret := r.Token("another", nil)
	whole := browser.Open(t, browser.Options{})
	open(p, r, first[0])
	p.Until(`document.getElementById("live").textContent.startsWith("In progress")`)
	if browser.Eval[int](p, `document.querySelectorAll("table.legs tbody tr").length`) != 0 {
		t.Fatal("legs before there are any")
	}
	whole.Go(r.URL + "/calls/" + first[0] + "/whole")
	signIn(whole, secret)
	whole.Until(drawn)
	whole.Until(`document.getElementById("live").textContent.startsWith("In progress")`)
	rest := r.PlayLegs(at, legs[1:])
	p.Until(legRows + `.length === 3`)
	browser.Accessible(t, p)
	shot(p, "legs-live")
	whole.Until(`document.querySelectorAll("table.legs tbody tr").length === 3 && ` + flowOf + `.length === 11`)
	r.EndLegs(at, legs)
	whole.Until(`document.getElementById("live").textContent === "The call ended."`)
	whole.Until(flowOf + `.length === 15`)
	if browser.Eval[string](p, `document.querySelector("table.legs tbody tr:nth-child(2) a").pathname`) != "/calls/"+rest[0] {
		t.Error("the second leg does not lead to its call")
	}
}

// Requirements: 007/FR-024
func TestWholeCallWithoutScript(t *testing.T) {
	r := quick(t)
	at := r.Clock.Now()
	legs := webrig.Transferred("plain")
	ids := r.PlayLegs(at, legs)
	r.EndLegs(at, legs)
	p := searching(t, r, browser.Options{NoScript: true})
	p.Go(r.URL + "/calls/" + ids[1])
	p.Follow("#whole")
	if n := browser.Eval[int](p, `document.querySelectorAll("#list tbody tr").length`); n != 15 {
		t.Errorf("%d messages", n)
	}
	p.Follow("#list tbody tr:nth-child(3) a")
	if !strings.Contains(p.Text("pre.raw"), "Call-ID: plain-2@example.com") {
		t.Errorf("the third message %q", p.Text("pre.raw"))
	}
}
