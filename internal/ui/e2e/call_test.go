// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accesslog"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const (
	drawn = `document.querySelector(".hop")`
	// what names the messages that are drawn, in their order
	hops     = `[...document.querySelectorAll(".hop")].map((x) => x.querySelector(".name").textContent)`
	selected = `(document.querySelector('.hop[aria-selected="true"] .unseen')?.textContent ?? "")`
	// messages whose color is not that of their code
	notRed = `[...document.querySelectorAll(".hop:not(.more)")].filter((x) => /^[4-6]\d\d /.test(x.querySelector(".name").textContent) !== (getComputedStyle(x.querySelector(".arrow")).stroke !== getComputedStyle(document.querySelector(".hop .arrow")).stroke)).map((x) => x.textContent)`
	// each message as the API has it, in the words of the ladder
	expected = `fetch("/api/v1/calls/" + document.getElementById("call").dataset.uuid + "?raw=false").then((x) => x.json()).then((c) => c.messages.map((m) => m.method ?? m.status + " (" + m.cseq_method + ")"))`
)

// readings counts the records of captured text that was read.
func readings(r *webrig.Rig) (n int) {
	files, _ := filepath.Glob(filepath.Join(r.Config().State.Dir, accesslog.Dir, "*"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		n += strings.Count(string(b), `"call.read_raw"`)
	}
	return n
}

// used is when the session of a page was used last.
func used(t *testing.T, p *browser.Page, r *webrig.Rig) time.Time {
	t.Helper()
	found, err := chromedp.Call(p.Context(), network.GetCookies, network.GetCookiesParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range found.Cookies {
		if s, _, ok := r.Sessions.Find(c.Value, false); ok {
			return s.LastUsedAt
		}
	}
	t.Fatal("no session")
	return time.Time{}
}

func open(p *browser.Page, r *webrig.Rig, uuid string) {
	p.Go(r.URL + "/calls/" + uuid)
	p.Until(drawn)
	r.Clock.Forward(5 * time.Second) // below the rate of the API
}

// Requirements: 005/FR-005, 005/FR-006, 005/FR-011, 005/FR-029
func TestCall(t *testing.T) {
	r := withCalls(t)
	for _, x := range []struct {
		lang                                string
		dark                                bool
		estimated, again, announced, noRTCP string
	}{
		{"en", false, "estimated (", "Retransmission", "Announced", "Not observed"},
		{"en", true, "estimated (", "Retransmission", "Announced", "Not observed"},
		{"es", false, "estimado (", "Retransmisión", "Anunciada", "No se observó"},
		{"es", true, "estimado (", "Retransmisión", "Anunciada", "No se observó"},
	} {
		name := fmt.Sprintf("%s-%s", x.lang, map[bool]string{false: "light", true: "dark"}[x.dark])
		t.Run(name, func(t *testing.T) {
			p := searching(t, r, browser.Options{Lang: x.lang, Dark: x.dark})
			for _, golden := range []string{"basic-call", "busy", "forked-invite", "one-way-media", "partial-call", "hep-node-estimated", "three-node-skew-50ms", "retransmissions-vs-duplicates", "nat-mismatch"} {
				open(p, r, r.Calls[golden][0].String())
				want := browser.Eval[[]string](p, expected)
				if got := browser.Eval[[]string](p, hops); !slices.Equal(got, want) {
					t.Errorf("%s: %q, want %q", golden, got, want)
				}
				if wide := browser.Eval[[]string](p, strings.Replace(inside, ".scroll *", ".scroll *, .ladder *", 1)); len(wide) != 0 {
					t.Errorf("%s: wider than the window: %q", golden, wide)
				}
				browser.Accessible(t, p)
				shot(p, "call-"+golden+"-"+name)
				all := p.Text("#flow")
				if odd := browser.Eval[[]string](p, notRed); len(odd) != 0 {
					t.Errorf("%s: red is for error codes: %q", golden, odd)
				}
				switch golden {
				case "hep-node-estimated":
					if !strings.Contains(all, x.estimated) {
						t.Errorf("no estimated correction in %q", all)
					}
				case "three-node-skew-50ms":
					if n := browser.Eval[int](p, `document.querySelectorAll(".lane.first").length`); n < 2 {
						t.Errorf("%d nodes with lanes", n)
					}
				case "retransmissions-vs-duplicates":
					if !strings.Contains(all, x.again) {
						t.Errorf("no retransmission in %q", all)
					}
				case "nat-mismatch":
					if !strings.Contains(p.Text("#streams"), x.announced) {
						t.Errorf("media %q", p.Text("#streams"))
					}
				}
				if browser.Eval[int](p, `document.querySelectorAll("#streams tr").length`) > 0 && !browser.Eval[bool](p, fmt.Sprintf(`[...document.querySelectorAll("#streams td")].every((x) => x.textContent !== "–" || x.querySelector("[title]").title.startsWith(%q))`, x.noRTCP)) {
					t.Errorf("%s: a value that was not observed does not say so", golden)
				}
			}

			// One reading for all the messages of a visit, and none before.
			open(p, r, r.Calls["three-node-skew-50ms"][0].String())
			n := readings(r)
			p.Click(".hop .way")
			p.Until(`document.querySelector("#raw pre")?.textContent.startsWith("INVITE sip:")`)
			browser.Accessible(t, p)
			shot(p, "call-raw-"+name)
			p.Press("jj")
			p.Until(fmt.Sprintf(`document.activeElement.ariaSelected === "true" && document.activeElement.ariaRowIndex === "4" && document.querySelector("#raw h3").textContent === %s[2]`, hops))
			if got := readings(r) - n; got != 1 {
				t.Errorf("%d readings", got)
			}
			if got := sent(t, p, "m"); got != "3" {
				t.Errorf("the address has the message %q", got)
			}
			p.Click("#raw .switch")
			p.Until(`document.querySelector("#raw pre.bytes")?.textContent.startsWith("00000000  ")`)

			// A link to a message leads to it, without reading it.
			n = readings(r)
			p.Go(p.URL())
			p.Until(`document.activeElement.ariaRowIndex === "4"`)
			if readings(r) != n || !browser.Eval[bool](p, `document.getElementById("raw").hidden`) {
				t.Error("a link reads the message")
			}
		})
	}
}

// Everything can be done without a mouse, and Escape goes back to the list
// as it was.
//
// Requirements: 005/FR-012, 005/FR-020
func TestCallKeyboard(t *testing.T) {
	r := withCalls(t)
	p := searching(t, r, browser.Options{Height: 500})
	p.Go(everything(r, ""))
	list := p.URL() // with its dates
	p.Press("jjjjjjjjjjjjj")
	row := browser.Eval[string](p, focused)
	top := browser.Eval[float64](p, `scrollY`)
	if top == 0 {
		t.Fatal("the list does not scroll")
	}
	p.Press(kb.Enter)
	p.Until(`document.getElementById("call")?.dataset.uuid === "` + row + `"`)
	p.Until(drawn)
	p.Press(kb.Escape)
	p.Until(`location.pathname === "/search" && document.querySelector("[data-row]")`)
	p.Until(fmt.Sprintf(`Math.abs(scrollY - %f) < 2`, top))
	if p.URL() != list {
		t.Errorf("back at %s", p.URL())
	}

	open(p, r, r.Calls["three-node-skew-50ms"][0].String())
	n := readings(r)
	p.Press("j")
	p.Until(`document.activeElement.ariaRowIndex === "2"`)
	p.Press(kb.ArrowDown + kb.ArrowDown + kb.ArrowUp)
	p.Until(`document.activeElement.ariaRowIndex === "3"`)
	if browser.Eval[string](p, selected) != "" || readings(r) != n {
		t.Error("moving selects")
	}
	before := browser.Eval[int](p, `Number(document.querySelector(".ladder").ariaRowCount)`)
	p.Press(kb.Home + "jj") // the first that two nodes saw
	p.Press(kb.ArrowRight)
	p.Until(fmt.Sprintf(`Number(document.querySelector(".ladder").ariaRowCount) > %d && document.querySelector(".hop.more") && document.activeElement.ariaRowIndex === "4"`, before))
	shot(p, "call-unfolded")
	browser.Accessible(t, p)
	p.Press(kb.ArrowLeft)
	p.Until(fmt.Sprintf(`Number(document.querySelector(".ladder").ariaRowCount) === %d`, before))
	p.Press(kb.Enter)
	p.Until(`document.querySelector("#raw pre")`)
	p.Press(kb.Escape)
	p.Until(`document.getElementById("raw").hidden && document.activeElement.matches(".hop")`)
	p.Press("r")
	p.Until(`!document.getElementById("raw").hidden && document.getElementById("raw-button").ariaExpanded === "true"`)
	p.Press("r")
	p.Until(`document.getElementById("raw").hidden`)
	if got := readings(r) - n; got != 1 {
		t.Errorf("%d readings", got)
	}
}

// Requirements: 005/FR-011, 005/FR-022
func TestCallWithoutThePermission(t *testing.T) {
	r := withCalls(t)
	_, secret := r.Token("limited", []access.Permission{access.ViewCalls})
	p := browser.Open(t, browser.Options{})
	p.Go(r.URL + "/calls/" + r.Calls["one-way-media"][0].String())
	signIn(p, secret)
	p.Until(drawn)
	n := readings(r)
	p.Click(".hop .way")
	p.Until(selected + ` !== ""`)
	if !strings.Contains(p.Text("#flow"), "does not have the permission to read raw SIP") || browser.Eval[bool](p, `!!document.getElementById("raw")`) || readings(r) != n {
		t.Error("no notice, or a reading")
	}
	if browser.Eval[int](p, `document.querySelectorAll("#streams tr").length`) == 0 {
		t.Error("no measurements")
	}
	browser.Accessible(t, p)
	shot(p, "call-no-permission")
}

// Requirements: 005/FR-002, 005/FR-011
func TestCallWithoutScript(t *testing.T) {
	r := withCalls(t)
	p := searching(t, r, browser.Options{NoScript: true})
	p.Go(everything(r, "code:486"))
	p.Follow("tbody tr a")
	if !strings.Contains(p.Text("#list"), "486 (INVITE)") {
		t.Errorf("messages %q", p.Text("#list"))
	}
	n := readings(r)
	p.Follow("#list tbody a")
	if !strings.HasPrefix(p.Text("pre.raw"), "INVITE sip:") || readings(r) != n+1 {
		t.Errorf("a message %q, %d readings", p.Text("pre.raw"), readings(r)-n)
	}
	shot(p, "call-message-noscript")
	p.Follow(`a[data-key="j"]`)
	if !strings.HasPrefix(p.Text("pre.raw"), "SIP/2.0 ") {
		t.Errorf("the next message %q", p.Text("pre.raw"))
	}
	p.Follow(`a[data-key="Escape"]`)
	if browser.Eval[int](p, `document.querySelectorAll("#list tr[aria-current]").length`) != 1 {
		t.Error("the message is not marked")
	}
	shot(p, "call-noscript")
}

// quick is a collector where a call ends soon after its BYE.
func quick(t *testing.T) *webrig.Rig {
	return webrig.Start(t, "", func(c *config.Config) {
		c.Timeouts.CloseGrace = config.Duration(time.Second)
		c.Limits.HopsPerCall, c.Limits.RawBytesPerCall = 10_000, 16<<20
	})
}

// Requirements: 005/FR-003, 005/FR-011, 005/FR-023
func TestCallInProgress(t *testing.T) {
	r := quick(t)
	const id = `live"1\@example.com`
	at := r.Clock.Now()
	play := func(first, cseq string, back bool) {
		at = at.Add(20 * time.Millisecond)
		m := webrig.Message{At: at, First: first, CallID: id, CSeq: cseq}
		if back {
			m.Src, m.Dst = webrig.Bob, webrig.Alice
		}
		r.Play(m)
	}
	play("INVITE sip:5550002@example.com SIP/2.0", "1 INVITE", false)
	play("SIP/2.0 180 Ringing", "1 INVITE", true)
	uuid := r.Live(id, 2)
	p := searching(t, r, browser.Options{})
	open(p, r, uuid)
	p.Until(`document.getElementById("live").textContent.startsWith("In progress")`)
	p.Click(`.hop:nth-of-type(2) .way`)
	p.Until(`document.querySelector("#raw pre")?.textContent.startsWith("SIP/2.0 180")`)
	n := readings(r)
	before := used(t, p, r)

	r.Clock.Forward(time.Minute)
	at = r.Clock.Now()
	play("SIP/2.0 200 OK", "1 INVITE", true)
	play("ACK sip:5550002@example.com SIP/2.0", "1 ACK", false)
	r.PlayMedia(webrig.Media{Node: "node-a", CallID: id, Src: "192.0.2.10:4000", Dst: "198.51.100.20:4000", At: at, SSRC: 0xABCD, Packets: 1234, CNAME: "a@example.com"})
	p.Until(hops + `.join() === "INVITE,180 (INVITE),200 (INVITE),ACK"`)
	p.Until(`document.querySelector("[data-value=answered_at]").textContent !== "–" && document.getElementById("streams").textContent.includes("1,234")`)
	if got := browser.Eval[string](p, selected); !strings.HasPrefix(got, "180 (INVITE)") {
		t.Errorf("selected %q", got)
	}
	browser.Accessible(t, p)
	shot(p, "call-live")
	if after := used(t, p, r); !after.Equal(before) {
		t.Errorf("following a call is use of the session: %v, then %v", before, after)
	}
	// A message that came later has its text in the same visit.
	p.Press("j")
	p.Until(`document.querySelector("#raw pre")?.textContent.startsWith("SIP/2.0 200")`)
	if readings(r) != n {
		t.Error("one more reading")
	}

	play("BYE sip:5550002@example.com SIP/2.0", "2 BYE", false)
	play("SIP/2.0 200 OK", "2 BYE", true)
	p.Until(hops + `.length === 6`)
	r.Clock.Forward(5 * time.Second)
	p.Until(`document.getElementById("live").textContent === "The call ended." && document.querySelector("[data-value=state]").textContent === "Ended"`)
	p.Until(`document.querySelector("[data-value=close_reason]").textContent === "With a BYE"`)
	if got := browser.Eval[string](p, selected); !strings.HasPrefix(got, "200 (INVITE)") {
		t.Errorf("at the end, selected %q", got)
	}
	shot(p, "call-ended")
}

// An error code that arrives while somebody looks gets its color too.
//
// Requirements: 005/FR-006, 005/FR-011
func TestErrorCodeInProgress(t *testing.T) {
	r := quick(t)
	at := r.Clock.Now()
	r.Play(webrig.Message{At: at, First: "INVITE sip:5550002@example.com SIP/2.0", CallID: "refused@example.com", CSeq: "1 INVITE"})
	uuid := r.Live("refused@example.com", 1)
	p := searching(t, r, browser.Options{})
	open(p, r, uuid)
	p.Until(`document.getElementById("live").textContent.startsWith("In progress") && !document.querySelector(".error-code")`)
	r.Play(webrig.Message{At: at.Add(20 * time.Millisecond), First: "SIP/2.0 486 Busy Here", CallID: "refused@example.com", CSeq: "1 INVITE", Src: webrig.Bob, Dst: webrig.Alice})
	p.Until(hops + `.join() === "INVITE,486 (INVITE)"`)
	if odd := browser.Eval[[]string](p, notRed); len(odd) != 0 {
		t.Errorf("red is for error codes: %q", odd)
	}
	r.Clock.Forward(40 * time.Second)
	p.Until(`document.querySelector("[data-value=outcome].error-code")?.textContent === "486"`)
	browser.Accessible(t, p)
}

// SC-003: the first messages within a second, and no pause over 100 ms.
//
// Requirements: 005/FR-011, 005/FR-020
func TestCallOfFiveThousandMessages(t *testing.T) {
	r := quick(t)
	const id, count = "long@example.com", 5000
	at := r.Clock.Now()
	list := []webrig.Message{{At: at, First: "INVITE sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE"}}
	for i := 1; i < count; i++ {
		list = append(list, webrig.Message{At: at.Add(time.Duration(i) * time.Millisecond), First: "INFO sip:5550002@example.com SIP/2.0", CallID: id, CSeq: fmt.Sprintf("%d INFO", i+1)})
	}
	r.Play(list...)
	uuid := r.Live(id, count)
	p := searching(t, r, browser.Options{})
	open(p, r, uuid)
	// The browser writes the entry some time after it paints.
	p.Until(`performance.getEntriesByName("first-contentful-paint").length > 0`)
	paint := browser.Eval[float64](p, `performance.getEntriesByName("first-contentful-paint")[0].startTime`)
	ready := browser.Eval[float64](p, `performance.getEntriesByName("ladder")[0].startTime`)
	t.Logf("the first messages after %.0f ms, the ladder after %.0f ms", paint, ready)
	if paint > 1000 || ready > 1000 {
		t.Errorf("the first messages after %.0f ms, the ladder after %.0f ms", paint, ready)
	}
	longest := browser.Eval[float64](p, `new Promise((done) => {
  const place = document.querySelector(".ladder");
  let last = 0, longest = 0, n = 0;
  const step = (now) => {
    if (last) longest = Math.max(longest, now - last);
    last = now;
    if (++n > 240) return done(longest);
    if (n < 120) place.scrollTop += 700;
    else {
      if (n === 120) document.querySelector('.hop[tabindex="0"]').focus();
      document.activeElement.dispatchEvent(new KeyboardEvent("keydown", { key: n % 40 ? "PageDown" : "End", bubbles: true, cancelable: true }));
    }
    requestAnimationFrame(step);
  };
  requestAnimationFrame(step);
})`)
	t.Logf("the longest pause: %.0f ms", longest)
	if longest > 100 {
		t.Errorf("a pause of %.0f ms", longest)
	}
	p.Until(`document.activeElement.ariaRowIndex === "5001"`)
	if n := browser.Eval[int](p, `document.querySelectorAll(".hop").length`); n > 100 {
		t.Errorf("%d rows are elements", n)
	}
	browser.Accessible(t, p)
	p.Press(kb.Enter)
	p.Until(`document.querySelector("#raw pre")?.textContent.includes("CSeq: 5000 INFO")`)
	shot(p, "call-long")
}

// Requirements: 005/FR-006, 005/FR-011
func TestCallWithManyNodesAndLongHeaders(t *testing.T) {
	r := quick(t)
	const id = "wide@example.com"
	at := r.Clock.Now()
	long := strings.Repeat("0123456789", 800)
	for i := range 12 {
		m := webrig.Message{
			Node: fmt.Sprintf("node-with-a-long-name-%02d", i), At: at.Add(time.Duration(i) * time.Millisecond), First: fmt.Sprintf("INVITE sip:555%04d@example.com SIP/2.0", i), CallID: id, CSeq: "1 INVITE", Branch: fmt.Sprint(i),
			Src: fmt.Sprintf("192.0.2.%d:5060", i+1), Dst: fmt.Sprintf("192.0.2.%d:5060", i+2), From: `"` + strings.Repeat("Name ", 60) + `" <sip:` + strings.Repeat("5", 300) + `@example.com>;tag=a`,
			More: []string{"X-Long: " + long, "X-Long: " + long, "X-Long: " + long, "X-Bytes: \xff\xfe\x01"},
		}
		r.Play(m)
	}
	uuid := r.Live(id, 12)
	for _, width := range []int{390, 1024, 1440, 1920} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			p := searching(t, r, browser.Options{Width: width, Lang: "es"})
			open(p, r, uuid)
			p.Click(".hop .time") // the arrow can be out of sight
			p.Until(`document.querySelector("#raw pre")?.textContent.length === 16384`)
			if wide := browser.Eval[[]string](p, strings.Replace(inside, ".scroll *", ".scroll *, .ladder *", 1)); len(wide) != 0 {
				t.Errorf("%d: wider than the window: %q", width, wide)
			}
			browser.Accessible(t, p)
			shot(p, fmt.Sprintf("call-wide-%d", width))
			p.Click("#raw pre + button")
			p.Until(`document.querySelector("#raw pre").textContent.includes("X-Bytes: \\xff\\xfe␁")`)
			script := browser.Eval[string](p, `document.querySelector("#raw pre").textContent`)
			// The page of the server shows the same characters.
			p.Go(r.URL + "/calls/" + uuid + "/messages/1")
			if page := browser.Eval[string](p, `document.querySelector("pre.raw").textContent`); page != script {
				t.Errorf("the page and the script differ: %d and %d characters, %q and %q", len(page), len(script), page[len(page)-80:], script[len(script)-80:])
			}
			r.Clock.Forward(10 * time.Second)
		})
	}
}
