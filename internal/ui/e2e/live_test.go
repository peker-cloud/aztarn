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

const (
	rowsNow   = `[...document.querySelectorAll("#rows tr")].map((x) => x.dataset.row)`
	connected = `document.getElementById("current").hidden && document.getElementById("moving").classList.contains("live")`
)

// ring starts a call, and returns its ID in the list.
func ring(r *webrig.Rig, id string) string {
	r.Play(webrig.Message{At: r.Clock.Now(), First: "INVITE sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE"})
	return r.Live(id, 1)
}

func reply(r *webrig.Rig, id, first, cseq string) {
	r.Play(webrig.Message{At: r.Clock.Now(), First: first, CallID: id, CSeq: cseq, Src: webrig.Bob, Dst: webrig.Alice})
}

func watching(t *testing.T, r *webrig.Rig, o browser.Options) *browser.Page {
	t.Helper()
	p := searching(t, r, o)
	p.Go(r.URL + "/live")
	if !o.NoScript {
		p.Until(connected)
	}
	return p
}

func row(id string) string { return fmt.Sprintf(`document.querySelector('[data-row="%s"]')`, id) }

// Requirements: 005/FR-003, 005/FR-005, 005/FR-006, 005/FR-010, 005/FR-028
func TestLive(t *testing.T) {
	r := quick(t)
	one := ring(r, "one@example.com")
	reply(r, "one@example.com", "SIP/2.0 200 OK", "1 INVITE")
	r.Live("one@example.com", 2)
	r.PlayMedia(webrig.Media{Node: "node-a", CallID: "one@example.com", Src: "192.0.2.10:4000", Dst: "198.51.100.20:4000", At: r.Clock.Now(), SSRC: 0xABCD, Packets: 1234, CNAME: "a@example.com"})
	for _, x := range []struct {
		lang, state, ended string
		dark               bool
	}{{"en", "Established", "Ended", false}, {"es", "Establecida", "Finalizada", true}} {
		t.Run(x.lang, func(t *testing.T) {
			p := watching(t, r, browser.Options{Lang: x.lang, Dark: x.dark})
			p.Until(row(one) + `.textContent.includes("` + x.state + `")`)
			if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
				t.Errorf("wider than the window: %q", wide)
			}
			browser.Accessible(t, p)
			shot(p, "live-"+x.lang)

			// A new call comes by itself, and its end takes it away.
			id := "new-" + x.lang + "@example.com"
			two := ring(r, id)
			p.Until(rowsNow + `.join() === "` + two + `,` + one + `"`)
			p.Until(`document.getElementById("active").textContent === "2"`)

			// With the focus in the list the rows keep their place.
			p.Do(focusOn(`[data-row="` + one + `"]`))
			reply(r, id, "SIP/2.0 487 Request Terminated", "1 INVITE")
			p.Until(row(two) + `.classList.contains("over") && ` + row(two) + `.textContent.includes("` + x.ended + `")`)
			three := ring(r, "more-"+x.lang+"@example.com")
			p.Until(`!document.getElementById("show").hidden && /1/.test(document.getElementById("show").textContent)`)
			if got := browser.Eval[[]string](p, rowsNow); !slices.Equal(got, []string{two, one}) {
				t.Errorf("the rows moved: %q", got)
			}
			browser.Accessible(t, p)
			shot(p, "live-held-"+x.lang)
			p.Click("#show")
			p.Until(rowsNow + `.join() === "` + three + `,` + one + `"`)
			reply(r, "more-"+x.lang+"@example.com", "SIP/2.0 486 Busy Here", "1 INVITE")
			p.Until(rowsNow + `.join() === "` + one + `"`)
		})
	}
}

// Requirements: 005/FR-010, 005/FR-029
func TestLiveChartOpensTheSearch(t *testing.T) {
	r := quick(t)
	ring(r, "busy@example.com")
	reply(r, "busy@example.com", "SIP/2.0 486 Busy Here", "1 INVITE")
	r.Until("the call to be stored", func() bool { return r.Metrics.Histogram("collector_write_batch_records").Count() > 0 })
	ring(r, "going@example.com")
	p := watching(t, r, browser.Options{Width: 1920, Height: 1080})
	p.Until(`document.querySelector("#chart rect.failed") && document.querySelector("#chart rect.going")`)
	shot(p, "live-chart")
	href := browser.Eval[string](p, `document.querySelector("#chart rect.failed").dataset.href`)
	if link := browser.Eval[bool](p, `[...document.querySelectorAll("#minutes a")].some((a) => a.getAttribute("href") === `+"`"+href+"`"+`)`); !link {
		t.Errorf("no link of the table for %s", href)
	}
	p.Follow("#chart rect.failed")
	if q := sent(t, p, "q"); q != "code:>=300 -code:487" || sent(t, p, "from") == "" {
		t.Errorf("at %s", p.URL())
	}
	p.Until(`document.querySelectorAll("[data-row]").length === 1`)
}

// Requirements: 005/FR-010, 005/FR-028
func TestLiveFilterAndKeyboard(t *testing.T) {
	r := quick(t)
	ring(r, "one@example.com")
	two := ring(r, "two@example.com")
	reply(r, "two@example.com", "SIP/2.0 180 Ringing", "1 INVITE")
	r.Live("two@example.com", 2)
	p := watching(t, r, browser.Options{})
	p.Press("/")
	p.Type("#q", "state:early"+kb.Enter)
	p.Until(`location.search.includes("state") && ` + connected)
	p.Until(rowsNow + `.join() === "` + two + `"`)
	if n := p.Text("#active"); n != "2" {
		t.Errorf("%s in progress", n)
	}
	p.Do(focusOn(`[data-row="` + two + `"]`))
	p.Press(kb.Enter)
	p.Until(`location.pathname.startsWith("/calls/")`)
	p.Go(r.URL + "/live?q=stat:early")
	browser.Accessible(t, p)
	if !strings.Contains(p.Text("#why"), "AZ-") || p.Text("#mistake") == "" {
		t.Error("the mistake is not shown")
	}
}

// Requirements: 005/FR-003, 005/FR-023
func TestLiveStates(t *testing.T) {
	r := quick(t)
	ring(r, "one@example.com")
	id, secret := r.Token("leaves", nil)
	p := browser.Open(t, browser.Options{})
	p.Go(r.URL + "/live")
	signIn(p, secret)
	p.Until(connected)
	first := browser.Eval[string](p, `document.querySelector("#rows tr").cells[4].textContent`)
	p.Until(`document.querySelector("#rows tr").cells[4].textContent !== "` + first + `"`)
	if _, _, err := r.APITokens.Revoke(id, operator, nil); err != nil {
		t.Fatal(err)
	}
	p.Until(`location.pathname === "/sign-in"`)
}

// Requirements: 005/FR-022, 005/FR-028
func TestLiveOnOtherScreens(t *testing.T) {
	r := quick(t)
	one := ring(r, "one@example.com")
	t.Run("no script", func(t *testing.T) {
		p := watching(t, r, browser.Options{NoScript: true})
		if !strings.Contains(p.Text("#rows"), "5550001") || p.Text("#active") != "1" {
			t.Error("the page without the script has no calls")
		}
		shot(p, "live-no-script")
	})
	p := watching(t, r, browser.Options{Width: 390, Height: 844, Calm: true})
	p.Until(row(one))
	if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
		t.Errorf("wider than the window: %q", wide)
	}
	if !browser.Eval[bool](p, `document.getElementById("nodes").getClientRects().length > 0`) {
		t.Error("the nodes are not visible")
	}
	browser.Accessible(t, p)
	shot(p, "live-small")
}

// Requirements: 005/FR-003, 005/FR-030
func TestLiveTabThatNobodySees(t *testing.T) {
	r := quick(t)
	ring(r, "one@example.com")
	p := watching(t, r, browser.Options{})
	seen := func(hidden string) {
		browser.Eval[bool](p, `Object.defineProperty(document, "hidden", { configurable: true, get: () => `+hidden+` }), document.dispatchEvent(new Event("visibilitychange"))`)
	}
	seen("true")
	r.Until("the stream to end", func() bool { return r.Metrics.Gauge("collector_api_streams").Value() == 0 })
	p.Until(`!document.getElementById("current").hidden && !document.getElementById("moving").classList.contains("live")`)
	browser.Accessible(t, p)
	shot(p, "live-old")

	// Meanwhile the collector was replaced by one of another version.
	browser.Eval[bool](p, `(window.before = true, document.getElementById("live").dataset.version = "older", true)`)
	seen("false")
	p.Until(`!window.before && ` + connected)
}

// Requirements: 005/FR-003, 005/FR-010
func TestLiveInFiveTabs(t *testing.T) {
	r := quick(t)
	one := ring(r, "one@example.com")
	p := watching(t, r, browser.Options{})
	// A browser shares its connections among the tabs of a site.
	browser.Eval[bool](p, `(window.more = [1, 2, 3].map(() => new EventSource("/live/panel")), true)`)
	p.Until(`window.more.every((x) => x.readyState === EventSource.OPEN)`)
	r.Until("four streams", func() bool { return r.Metrics.Gauge("collector_api_streams").Value() == 4 })
	p.Allow("429")
	browser.Eval[bool](p, `(fetch("/live/panel").then((x) => (window.answer = x.status)), true)`)
	p.Until(`window.answer === 429`)
	browser.Eval[bool](p, `(fetch("/live").then((x) => x.text()).then((x) => (window.text = x)), true)`)
	p.Until(`window.text?.includes("` + one + `")`)
}

// Requirements: 005/FR-003, 005/FR-023
func TestLivePastTheIdleTime(t *testing.T) {
	r := quick(t)
	ring(r, "one@example.com")
	_, secret := r.Token("wall", nil)
	open := func(monitoring bool) *browser.Page {
		p := browser.Open(t, browser.Options{})
		p.Go(r.URL + "/live")
		if monitoring {
			p.Click(`[name="monitoring"]`)
		}
		signIn(p, secret)
		p.Until(connected)
		return p
	}
	wall, desk := open(true), open(false)
	r.Clock.Forward(12*time.Hour + time.Minute)
	desk.Until(`location.pathname === "/sign-in"`)
	two := ring(r, "two@example.com")
	wall.Until(rowsNow + `.includes("` + two + `")`)
	wall.Go(r.URL + "/search")
	if got := wall.Text("main"); !strings.Contains(got, "AZ-1402") || strings.Contains(got, "Period") {
		t.Errorf("a monitoring screen opened %q", got)
	}
	if !browser.Eval[bool](wall, `document.querySelector('main a[href^="/sign-in"]') !== null`) {
		t.Error("it does not offer to sign in")
	}
}
