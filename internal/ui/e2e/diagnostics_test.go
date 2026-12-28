// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/analysis/lab"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

// next is the row of a message in the ladder, which has a head.
func next(seq string) string {
	n, _ := strconv.Atoi(seq)
	return strconv.Itoa(n + 1)
}

const crossing = "two-points-loss-between" // its loss of 4.8 % crosses the threshold

// silent is a call where the callee sends nothing for 30 s. On hold, both
// agreed on it.
func silent(t *testing.T, r *webrig.Rig, id string, hold, expired, late bool) string {
	t.Helper()
	lab.Start = r.Clock.Now().Add(-5 * time.Minute).UnixNano()
	l := lab.New(t)
	l.Rec.CallID, l.Nodes, l.Rec.Nodes = id, []string{"edge-a"}, []string{"edge-a"}
	l.Answered("0")
	from := int64(1000)
	if hold {
		l.Both("edge-a", 1000, 3000)
		l.ReInvite(3000, lab.Media(lab.A, 10000, "0", "sendonly"), lab.Media(lab.B, 20000, "0", "recvonly"))
		from = 3020
	} else {
		l.Both("edge-a", 1000, 1200) // the node sees both directions
		l.Detail.Flows = l.Detail.Flows[:0]
		l.Cover("edge-a", lab.A, lab.B, 1)
	}
	l.Stream("edge-a", lab.At(lab.A, 10000), lab.At(lab.B, 20000), lab.Caller, from, 31000, 0)
	l.Bye(31100)
	if late {
		h := l.Detail.Hops[len(l.Detail.Hops)-1]
		l.Detail.Hops = l.Detail.Hops[:len(l.Detail.Hops)-1]
		h.Seq = 0
		return r.Keep(l.Rec, l.Detail, expired, h)
	}
	return r.Keep(l.Rec, l.Detail, expired)
}

// inList has the text of a list of rules, which is closed at first.
func inList(p *browser.Page, id string) string {
	return browser.Eval[string](p, `document.getElementById("`+id+`")?.textContent ?? ""`)
}

// Requirements: 006/FR-008, 006/FR-011, 006/FR-012, 006/FR-013, 006/FR-014, 006/FR-024, 006/FR-034
func TestDiagnostics(t *testing.T) {
	r := withCalls(t)
	oneWay, onHold := silent(t, r, "one-way@example.com", false, false, false), silent(t, r, "hold@example.com", true, false, false)
	late, expired := silent(t, r, "late@example.com", false, false, true), silent(t, r, "expired@example.com", false, true, false)
	for _, x := range []struct {
		lang                                                         string
		dark                                                         bool
		rule, severity, loss, standard, none, why, afterwards, ended string
	}{
		{"en", false, "One-way media", "Warning", "Packet loss", "(default)", "There are no findings.", "no node counted media of this call", "arrived after the analysis", "cannot be read any more"},
		{"es", true, "Media unidireccional", "Advertencia", "Pérdida de paquetes", "(predeterminado)", "No hay hallazgos.", "ningún nodo contó media", "llegaron después del análisis", "ya no se puede leer"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark, Height: 1300})
			look := func(uuid, shown string) string {
				t.Helper()
				open(p, r, uuid)
				browser.Accessible(t, p)
				browser.Eval[bool](p, `(document.getElementById("diagnostics").scrollIntoView(), true)`)
				shot(p, "diagnostics-"+shown+"-"+name)
				if n := browser.Eval[int](p, colored); n != 0 {
					t.Errorf("%s: %d colors for thresholds that nobody set", shown, n)
				}
				return p.Text("#diagnostics")
			}
			// 2 and 8: with the values of the first day, in neutral colors.
			got := look(oneWay, "one-way")
			if !strings.Contains(got, x.rule) || !strings.Contains(p.Text("#findings .severity"), x.severity) || !strings.Contains(got, x.standard) {
				t.Errorf("one-way media: %q", got)
			}
			// 1: silence that both agreed on is no finding.
			if got = look(onHold, "hold"); !strings.Contains(inList(p, "not-met")+inList(p, "not-evaluated"), x.rule) || browser.Eval[bool](p, `document.querySelector('.finding[data-rule="media.one-way"]') !== null`) {
				t.Errorf("on hold: %q", got)
			}
			// 6 and 7: only signaling. It says what was not looked at, and why.
			if got = look(r.Calls["signaling-only"][0].String(), "signaling-only"); !strings.Contains(got, x.none) || !strings.Contains(inList(p, "not-evaluated"), x.why) || inList(p, "not-met") == "" || browser.Eval[int](p, `document.querySelectorAll("#diagnostics details[open]").length`) != 0 {
				t.Errorf("only signaling: %q", got)
			}
			if got = look(late, "late"); !strings.Contains(p.Text("#late-messages"), x.afterwards) || !strings.Contains(p.Text("#late-messages"), "1") {
				t.Errorf("late messages: %q", got)
			}

			// Without its detail the finding stays, without links.
			p.Go(r.URL + "/calls/" + expired)
			if got = p.Text("#diagnostics"); !strings.Contains(got, x.rule) || !strings.Contains(got, x.ended) || browser.Eval[int](p, `document.querySelectorAll("#diagnostics .evidence a, #evaluate").length`) != 0 {
				t.Errorf("expired: %q", got)
			}
			browser.Accessible(t, p)
			r.Clock.Forward(5 * time.Second)

			// The evidence is reached in the page itself.
			look(r.Calls[crossing][0].String(), "loss")
			before := p.URL()
			p.Click("#findings a[data-stream]")
			p.Until(`document.querySelector("#streams tr[aria-current]") !== null`)
			if p.URL() != before || !browser.Eval[bool](p, `document.querySelector("#streams tr[aria-current]").textContent.includes("4.8%") || document.querySelector("#streams tr[aria-current]").textContent.includes("4,8")`) {
				t.Errorf("the stream is %q", p.Text("#streams tr[aria-current]"))
			}
			open(p, r, r.Calls["ack-timeout"][0].String())
			seq := browser.Eval[string](p, `document.querySelector("#findings a[data-message]").dataset.message`)
			p.Click("#findings a[data-message]")
			p.Until(`document.querySelector('.hop[tabindex="0"]')?.ariaRowIndex === "` + next(seq) + `"`)
			if got := sent(t, p, "m"); got != seq {
				t.Errorf("the message is %q, want %q", got, seq)
			}

			// 5: another profile, beside what is stored.
			open(p, r, r.Calls["loss-in-one-minute"][0].String())
			browser.Eval[bool](p, `(document.getElementById("profile").value = "strict", true)`)
			p.Follow("#evaluate button")
			if stored, now := p.Text("#stored"), p.Text("#now"); !strings.Contains(stored, x.none) || !strings.Contains(now, x.loss) {
				t.Errorf("stored %q, now %q", stored, now)
			}
			browser.Accessible(t, p)
			shot(p, "diagnostics-again-"+name)
			if got = look(r.Calls["loss-in-one-minute"][0].String(), "after"); !strings.Contains(got, x.none) {
				t.Errorf("evaluating changed what is stored: %q", got)
			}

			// 4: suggestions are apart, and only with their level.
			if browser.Eval[bool](p, `document.getElementById("suggestions") !== null`) {
				t.Error("suggestions with the level findings")
			}
			prefer(p, r, map[string]string{"assistance": "suggestions"})
			look(r.Calls[crossing][0].String(), "suggestions")
			if browser.Eval[bool](p, `document.getElementById("suggestions").open || document.querySelector("#findings #suggestions") !== null`) {
				t.Error("the suggestions are not apart")
			}
			p.Click("#suggestions summary")
			browser.Accessible(t, p)
			shot(p, "diagnostics-suggestions-open-"+name)
			prefer(p, r, map[string]string{"assistance": "off"})
			open(p, r, r.Calls[crossing][0].String())
			if got := p.Text("main"); strings.Contains(got, x.standard) || browser.Eval[bool](p, `document.querySelector("#diagnostics, .crossed") !== null`) {
				t.Errorf("without assistance: %q", got)
			}
		})
	}

	// 8: after an administrator confirms the thresholds, what crosses them
	// has the color of its severity.
	t.Run("confirmed", func(t *testing.T) {
		_, secret := r.Token("administrator", []access.Permission{access.ViewCalls, access.ManageRules})
		p := browser.Open(t, browser.Options{Height: 1300})
		p.Go(r.URL + "/rules")
		signIn(p, secret)
		p.Follow("#confirm-all button")
		if p.Text("#kept") == "" {
			t.Fatalf("not confirmed: %s", p.Text("main"))
		}
		r.Clock.Forward(time.Minute)
		open(p, r, silent(t, r, "after@example.com", false, false, false))
		if n := browser.Eval[int](p, `document.querySelectorAll('.finding.warning[data-rule="media.one-way"]').length`); n != 1 {
			t.Errorf("the finding has the color of %q", browser.Eval[string](p, `document.querySelector(".finding").className`))
		}
		browser.Accessible(t, p)
		shot(p, "diagnostics-confirmed")
		// Info has no color of its own, and is not red.
		open(p, r, r.Calls[crossing][0].String())
		if browser.Eval[bool](p, `document.querySelector(".finding.critical, .crossed.critical") !== null`) {
			t.Error("info is shown as critical")
		}
	})
}
