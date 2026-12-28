// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const alignedRows = `[...document.querySelectorAll("#aligned tbody tr")].map((x) => (x.dataset.state ?? x.dataset.part) + " " + x.querySelector(".sign > [aria-hidden]").textContent)`

func box(r *webrig.Rig, name string) string {
	return fmt.Sprintf(`.choice[value="%s"]`, r.Calls[name][0])
}

// The two scenarios of the story, in both languages and themes.
//
// Requirements: 005/FR-005, 005/FR-012, 005/FR-027
func TestCompare(t *testing.T) {
	r := withCalls(t)
	for _, x := range []struct {
		lang                string
		dark                bool
		only, absent, title string
	}{
		{"en", false, "Only in the second", "Not in this message", "Compare two calls"},
		{"en", true, "Only in the second", "Not in this message", "Compare two calls"},
		{"es", false, "Solo en la segunda", "No está en este mensaje", "Comparar dos llamadas"},
		{"es", true, "Solo en la segunda", "No está en este mensaje", "Comparar dos llamadas"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark})
			prefer(p, r, map[string]string{"page_size": "200"}) // every call in one page

			// 1: two calls of the list, and never a third one.
			p.Go(everything(r, ""))
			p.Until(`document.getElementById("compare-button").disabled`)
			p.Click(box(r, "early-media"))
			p.Click(box(r, "codec-change"))
			if !browser.Eval[bool](p, `!document.getElementById("compare-button").disabled && [...document.querySelectorAll(".choice")].every((x) => x.checked !== x.disabled)`) {
				t.Error("a third call can be chosen")
			}
			browser.Accessible(t, p)
			shot(p, "compare-list-"+name)
			n := readings(r)
			p.Follow("#compare-button")
			if !strings.HasPrefix(p.URL(), r.URL+"/compare?a=") || p.Text("h1") != x.title {
				t.Fatalf("at %s, %q", p.URL(), p.Text("h1"))
			}
			if got := readings(r) - n; got != 2 {
				t.Errorf("%d readings", got)
			}
			rows := browser.Eval[[]string](p, alignedRows)
			for _, want := range []string{"equal =", "sdp ≠", "only_second +"} {
				if !slices.Contains(rows, want) {
					t.Errorf("no %q in %q", want, rows)
				}
			}
			if got := p.Text("#aligned"); !strings.Contains(got, "PCMA/8000") || !strings.Contains(got, x.absent) || !strings.Contains(got, "INVITE") {
				t.Errorf("the messages are %q", got)
			}
			if got := browser.Eval[string](p, `document.querySelector('[data-state="only_second"] .sign').title`); !strings.HasPrefix(got, x.only) {
				t.Errorf("the sign says %q", got)
			}
			fits := func(what string) {
				t.Helper()
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", what, wide)
				}
				browser.Accessible(t, p)
				shot(p, "compare-"+what+"-"+name)
			}
			fits("calls")

			// 2: what every call has of its own, when it is asked for.
			const own = `document.getElementById("aligned").textContent.includes("tag=")`
			if browser.Eval[bool](p, own) {
				t.Error("tags, without asking for them")
			}
			p.Follow("#all")
			if !browser.Eval[bool](p, own) {
				t.Error("no tags after asking for them")
			}
			fits("all")
			p.Follow("#all")
			if browser.Eval[bool](p, own) {
				t.Error("the tags stay")
			}
			first := `document.querySelector("#summary thead a").href`
			was := browser.Eval[string](p, first)
			p.Follow("#swap")
			if browser.Eval[string](p, first) == was {
				t.Error("the sides are the same")
			}
			r.Clock.Forward(20 * time.Second)
		})
	}
}

// Requirements: 005/FR-006, 005/FR-012, 005/FR-027
func TestCompareWithKeyboardAndWithoutScript(t *testing.T) {
	r := withCalls(t)
	t.Run("keyboard", func(t *testing.T) {
		p := searching(t, r, browser.Options{})
		prefer(p, r, map[string]string{"page_size": "200"})
		p.Go(everything(r, ""))
		list := p.URL() // with its dates
		for _, name := range []string{"busy", "early-media"} {
			p.Do(focusOn(box(r, name)))
			p.Press(" ")
		}
		p.Press("k") // from a checkbox too
		p.Until(`document.activeElement.matches("[data-row]")`)
		if n := browser.Eval[int](p, `document.querySelectorAll(".choice:checked").length`); n != 2 {
			t.Fatalf("%d chosen", n)
		}
		p.Follow("#compare-button")
		if rows := browser.Eval[[]string](p, alignedRows); !slices.Contains(rows, "only_first −") {
			t.Errorf("no message of only the first in %q", rows)
		}
		p.Follow("#all")
		p.Until(`performance.getEntriesByType("paint").length > 0`) // the browser drops the keys of before
		p.Press(kb.Escape)
		p.Until(`location.pathname === "/search" && document.querySelector("[data-row]")`)
		if p.URL() != list {
			t.Errorf("back at %s", p.URL())
		}
	})
	t.Run("no script", func(t *testing.T) {
		r.Clock.Forward(10 * time.Second)
		p := searching(t, r, browser.Options{NoScript: true})
		prefer(p, r, map[string]string{"page_size": "200"})
		p.Go(everything(r, ""))
		p.Follow("#compare-button")
		if got := p.Text("main"); !strings.Contains(got, "two different calls") {
			t.Errorf("without a choice: %q", got)
		}
		p.Go(everything(r, ""))
		p.Click(box(r, "busy"))
		p.Click(box(r, "early-media"))
		p.Follow("#compare-button")
		if len(browser.Eval[[]string](p, alignedRows)) == 0 {
			t.Error("nothing compared")
		}
	})
	for _, width := range []int{390, 1024, 1920} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			r.Clock.Forward(10 * time.Second)
			p := searching(t, r, browser.Options{Width: width})
			p.Go(r.URL + "/compare?a=" + r.Calls["busy"][0].String() + "&b=" + r.Calls["codec-change"][0].String())
			if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
				t.Errorf("wider than the window: %q", wide)
			}
			browser.Accessible(t, p)
			shot(p, fmt.Sprintf("compare-%d", width))
		})
	}
}
