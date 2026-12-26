// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build security

// Package security sends hostile texts through everything that the screens
// show.
package security

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
	"github.com/peker-cloud/aztarn/internal/ui"
)

func TestMain(m *testing.M) { browser.Main(m) }

// added are elements and attributes that no page of Aztarn has. A script, a
// dialog, a violation of the policy or a request to another host is noticed
// by the browser kit itself.
const added = `document.contentType !== "text/html" ? [] : [...document.querySelectorAll("*")].filter((e) => e.matches("iframe, object, embed, base, math, style, img:not([src^='/assets/']), script:not([src^='/assets/']), meta[http-equiv], [style], [srcdoc], a[href^='javascript' i]") || [...e.attributes].some((a) => a.name.startsWith("on"))).map((e) => e.outerHTML.slice(0, 200))`

// tabs are open at the same time, so that the tests take less.
const tabs = 3

func corpus(t *testing.T) (out []string) {
	t.Helper()
	b, err := os.ReadFile("../../../testdata/security/xss/texts.txt")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		if line = strings.TrimRight(line, "\r\n"); line != "" && !strings.HasPrefix(line, "# ") {
			out = append(out, line)
		}
	}
	if len(out) < 30 {
		t.Fatalf("only %d texts", len(out))
	}
	return out
}

func clean(t *testing.T, p *browser.Page, what string) {
	t.Helper()
	if x := browser.Eval[[]string](p, added); len(x) != 0 {
		t.Errorf("%s: elements of a text: %q", what, x)
	}
	// What cannot be seen could change how the rest is read.
	if x := browser.Eval[string](p, `document.contentType !== "text/html" ? "" : (/.{0,40}[\u200b\u202a-\u202e].{0,40}/u.exec(document.body.textContent)?.[0] ?? "")`); x != "" {
		t.Errorf("%s: characters that are not seen: %q", what, x)
	}
	if x := p.Trouble(); len(x) != 0 {
		t.Errorf("%s: %q", what, x)
	}
}

func signIn(p *browser.Page, r *webrig.Rig, secret string) {
	p.Go(r.URL + "/sign-in")
	p.Type("#token", secret)
	p.Follow("form button.primary")
}

// start is a collector where a call ends soon after its BYE.
func start(t *testing.T) (r *webrig.Rig, secret string) {
	r = webrig.Start(t, "", func(c *config.Config) {
		c.Timeouts.CloseGrace = config.Duration(time.Second)
		// The tests move the clock, and the calls have to go on.
		c.Timeouts.NoMedia, c.Timeouts.Unanswered = config.Duration(2*time.Hour), config.Duration(2*time.Hour)
	})
	_, secret = r.Token("person", nil)
	return r, secret
}

// Every text through every captured field: of a call in progress, of a
// stored one, and of the list.
//
// Requirements: 005/FR-004
func TestCapturedText(t *testing.T) {
	r, secret := start(t)
	texts := corpus(t)
	message := func(at time.Time, i int, x, first, cseq string) webrig.Message {
		uri := func(host string) string {
			user := strings.NewReplacer("<", "%3C", ">", "%3E", " ", "%20", `"`, "%22").Replace(x)
			if i%2 == 0 {
				user = x // as somebody who does not follow the rules writes it
			}
			return `"` + x + `" <sip:` + user + "@" + host + ">;tag=" + host[:7]
		}
		return webrig.Message{
			Node: "node-" + x, At: at, First: first, CallID: fmt.Sprintf("%d-%s", i, x), CSeq: cseq, From: uri("example.com"), To: uri("example.org"),
			More: []string{"User-Agent: " + x, "Server: " + x, `Reason: Q.850;cause=16;text="` + x + `"`, "Subject: " + x, "X-Text: " + x, "Content-Type: application/sdp"},
			Body: "v=0\r\no=" + x + " 1 1 IN IP4 192.0.2.10\r\ns=" + x + "\r\nc=IN IP4 192.0.2.10\r\nt=0 0\r\nm=audio 4000 RTP/AVP 0 96\r\na=rtpmap:96 " + x + "/8000\r\n",
		}
	}
	uuids := make([]string, len(texts))
	for i, x := range texts {
		m := message(r.Clock.Now(), i, x, "INVITE sip:"+strings.ReplaceAll(x, " ", "%20")+"@example.org SIP/2.0", "1 INVITE")
		r.Play(m)
		uuids[i] = r.Live(m.CallID, 1)
	}
	each := func(name string, do func(t *testing.T, p *browser.Page, i int, x string)) {
		t.Run(name, func(t *testing.T) {
			for tab := range tabs {
				t.Run(fmt.Sprint(tab+1), func(t *testing.T) {
					t.Parallel()
					p := browser.Open(t, browser.Options{Height: 3000})
					signIn(p, r, secret)
					for i := tab; i < len(texts); i += tabs {
						do(t, p, i, texts[i])
						r.Clock.Forward(5 * time.Second) // below the rate of the API
					}
				})
			}
		})
	}
	each("in progress", func(t *testing.T, p *browser.Page, i int, x string) {
		p.Go(r.URL + "/calls/" + uuids[i])
		p.Until(`document.querySelector(".hop") && !document.getElementById("live").hidden`)
		p.Click(".hop .way")
		p.Until(`document.querySelector("#raw pre")`)
		if !browser.Eval[bool](p, fmt.Sprintf(`document.querySelector("#raw pre").textContent.includes("Call-ID: %d-")`, i)) {
			t.Errorf("%q: the captured text is not shown", x)
		}
		// What comes while the page is open is written by the scripts.
		at := r.Clock.Now()
		r.PlayMedia(webrig.Media{Node: "node-" + x, CallID: fmt.Sprintf("%d-%s", i, x), Src: "192.0.2.10:4000", Dst: "198.51.100.20:4000", At: at, SSRC: uint32(i + 1), Packets: 10, CNAME: x})
		r.Play(message(at, i, x, "SIP/2.0 200 "+x, "1 INVITE"))
		p.Until(`document.querySelectorAll(".hop").length === 2 && document.querySelector("#streams tr")`)
		clean(t, p, fmt.Sprintf("%q in a call in progress", x))
		p.Go(r.URL + "/calls/" + uuids[i] + "/messages/1")
		clean(t, p, fmt.Sprintf("%q in a message", x))
	})
	at := r.Clock.Now()
	for i, x := range texts {
		r.Play(message(at, i, x, "BYE sip:x@example.org SIP/2.0", "2 BYE"), message(at.Add(time.Millisecond), i, x, "SIP/2.0 200 "+x, "2 BYE"))
	}
	p := browser.Open(t, browser.Options{Height: 3000})
	signIn(p, r, secret)
	r.Until("the end of the calls", func() bool {
		r.Clock.Forward(5 * time.Second)
		p.Go(r.URL + "/search?last=1h")
		return browser.Eval[int](p, `document.querySelectorAll("tbody tr[data-row]").length`) == len(texts)
	})
	clean(t, p, "the list")
	each("stored", func(t *testing.T, p *browser.Page, i int, x string) {
		p.Go(r.URL + "/calls/" + uuids[i])
		p.Until(`document.querySelectorAll(".hop").length === 4`)
		clean(t, p, fmt.Sprintf("%q in a stored call", x))
	})
}

// Every text through every part of every address, and every field of every
// form.
//
// Requirements: 005/FR-004
func TestParameters(t *testing.T) {
	r, secret := start(t)
	const id = "one@example.com"
	r.Play(webrig.Message{At: r.Clock.Now(), First: "INVITE sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE"})
	uuid := r.Live(id, 1)
	var addresses []string
	real := strings.NewReplacer("{uuid}", uuid, "{seq}", "1")
	for _, row := range ui.List() {
		// The answers of files that do not exist have no body.
		if row.Method != "GET" || strings.HasPrefix(row.Path, "/assets/") {
			continue
		}
		for _, x := range corpus(t) {
			for _, name := range row.Params {
				if name == "q" { // also as a condition, where it is valid
					addresses = append(addresses, real.Replace(row.Path)+"?"+url.Values{"q": {`ua:"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(x) + `"`}}.Encode())
				}
				addresses = append(addresses, real.Replace(row.Path)+"?"+url.Values{name: {x}}.Encode())
			}
			for _, part := range strings.Split(row.Path, "/") {
				if strings.HasPrefix(part, "{") {
					addresses = append(addresses, real.Replace(strings.Replace(row.Path, part, url.PathEscape(x), 1)))
				}
			}
			if row.Path == "/" {
				addresses = append(addresses, "/"+url.PathEscape(x), "/?"+url.QueryEscape(x)+"=1")
			}
		}
	}
	for tab := range tabs {
		t.Run(fmt.Sprintf("addresses-%d", tab+1), func(t *testing.T) {
			t.Parallel()
			p := browser.Open(t, browser.Options{})
			signIn(p, r, secret)
			here := ""
			defer func() {
				if t.Failed() {
					t.Log("the last address:", here)
				}
			}()
			for i := tab; i < len(addresses); i += tabs {
				here = addresses[i]
				p.Go(r.URL + here)
				clean(t, p, here)
				r.Clock.Forward(2 * time.Second)
			}
		})
	}
	// A form that this site sends itself, with what a person can put in it.
	t.Run("forms", func(t *testing.T) {
		t.Parallel()
		p := browser.Open(t, browser.Options{})
		for _, row := range ui.List() {
			for _, name := range row.Form {
				for _, x := range corpus(t) {
					p.Go(r.URL + "/sign-in")
					text, _ := json.Marshal(x)
					p.Do(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`(() => {
  const f = document.createElement("form");
  f.method = "post"; f.action = %q; f.id = "sent";
  const i = document.createElement("input");
  i.name = %q; i.value = %s;
  const b = document.createElement("button");
  b.textContent = "send";
  f.append(i, b);
  document.querySelector("main").prepend(f);
})()`, real.Replace(row.Path), name, text)))
					p.Follow("#sent button")
					clean(t, p, row.Path+" "+name+" "+x)
					r.Clock.Forward(time.Minute)
				}
			}
		}
	})
}
