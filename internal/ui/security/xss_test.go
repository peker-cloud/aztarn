// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build security

// Package security sends hostile texts through everything that the screens
// show.
package security

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/chromedp/chromedp"

	"github.com/peker-cloud/aztarn/internal/access"
	"github.com/peker-cloud/aztarn/internal/accounts"
	"github.com/peker-cloud/aztarn/internal/collector/config"
	"github.com/peker-cloud/aztarn/internal/collector/state"
	"github.com/peker-cloud/aztarn/internal/collector/writeq"
	"github.com/peker-cloud/aztarn/internal/correlation"
	"github.com/peker-cloud/aztarn/internal/definitions"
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

// addressTabs is for the addresses, which are thousands of small pages.
const addressTabs, formTabs = 4, 3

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

// signIn does not type: a browser with several tabs can leave the keys of one
// that is behind the others waiting.
func signIn(p *browser.Page, r *webrig.Rig, secret string) {
	p.Go(r.URL + "/sign-in")
	p.Leave(fmt.Sprintf(`(() => { const x = document.getElementById("token"); x.value = %q; x.form.requestSubmit(); })()`, secret))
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
	// The text around a match, written by the server and by the script, which
	// writes what is found while the page is open.
	for _, byScript := range []bool{false, true} {
		r.Clock.Forward(10 * time.Second) // under the 30 s after which a drop has no known time
		if byScript {
			r.Metrics.Counter("collector_drops_total", writeq.ReasonQueueFull).Inc() // it is paused
		}
		p.Go(r.URL + "/deep-searches?" + url.Values{"text": {"x-text"}, "method": {"BYE"}, "last": {"1h"}}.Encode())
		p.Follow("#deep-form button.primary")
		if byScript {
			if n := browser.Eval[int](p, `document.querySelectorAll("#matches tr").length`); n != 0 {
				t.Errorf("%d matches before the script", n)
			}
		}
		for !browser.Eval[bool](p, fmt.Sprintf(`document.querySelectorAll("#matches tr").length >= Math.min(%d, 100)`, len(texts))) {
			r.Clock.Forward(11 * time.Second)
			if !byScript {
				p.Go(p.URL())
			}
			browser.Eval[bool](p, `new Promise((done) => setTimeout(() => done(true), 500))`)
		}
		clean(t, p, fmt.Sprintf("the matches of a deep search, by script: %t", byScript))
	}
	each("stored", func(t *testing.T, p *browser.Page, i int, x string) {
		p.Go(r.URL + "/calls/" + uuids[i])
		p.Until(`document.querySelectorAll(".hop").length === 4`)
		clean(t, p, fmt.Sprintf("%q in a stored call", x))
		p.Go(r.URL + "/compare?" + url.Values{"a": {uuids[i]}, "b": {uuids[(i+1)%len(uuids)]}, "all": {"1"}}.Encode())
		if browser.Eval[int](p, `document.querySelectorAll("#aligned .difference").length`) == 0 {
			t.Errorf("%q: nothing to compare", x)
		}
		clean(t, p, fmt.Sprintf("%q in a comparison", x))
	})
}

// created makes something with the API and returns its ID.
func created(t *testing.T, r *webrig.Rig, secret, what, body string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, r.URL+"/api/v1/"+what, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var x struct{ ID string }
	if err := json.NewDecoder(res.Body).Decode(&x); err != nil || x.ID == "" {
		t.Fatalf("%s: %s, %v", what, res.Status, err)
	}
	return x.ID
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
	saved := created(t, r, secret, "saved-searches", `{"name": "One", "query": "code:200", "last": "1h"}`)
	job := created(t, r, secret, "deep-searches", `{"text": "example", "last": "1h"}`)
	if err := r.NodeStore.Enroll("edge-x", state.Cert{Serial: "01", NotAfter: r.Clock.Now().Add(time.Hour)}, r.Clock.Now()); err != nil {
		t.Fatal(err)
	}
	// Forms can delete them, so those of the addresses are asked first.
	by := accounts.By{Actor: state.Actor{User: "root"}}
	who, _, err := r.Accounts.CreateUser(t.Context(), by, accounts.UserValues{Name: "bob", Roles: []string{accounts.RoleViewer}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	role, err := r.Accounts.CreateRole(by, accounts.RoleValues{Name: "One", Permissions: []access.Permission{access.ViewCalls}}, func(accounts.ChangedRole) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := r.Accounts.CreateMapping(by, accounts.MappingValues{Provider: webrig.OIDC, Group: "one", Roles: []string{role.ID}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	token, _ := r.Token("another", nil)
	var addresses, streams []string
	address := strings.NewReplacer("/users/{id}", "/users/"+who.ID, "/roles/{id}", "/roles/"+role.ID, "/sso-mappings/{id}", "/sso-mappings/"+mapping.ID, "/tokens/{id}", "/tokens/"+token, "/nodes/{id}", "/nodes/edge-x", "{uuid}", uuid, "{seq}", "1", "{rule}", "media.loss", "/saved-searches/{id}", "/saved-searches/"+saved, "/deep-searches/{id}", "/deep-searches/"+job).Replace
	for _, row := range ui.List() {
		// The answers of files that do not exist have no body.
		if row.Method != "GET" || strings.HasPrefix(row.Path, "/assets/") {
			continue
		}
		if row.Path == "/alerts/live" { // it does not end: a browser would wait for the rest
			streams = append(streams, row.Params...)
			continue
		}
		for i, x := range corpus(t) {
			// Like a form with many fields: every text in all the parameters
			// at once, and a third of them in each one alone.
			many := len(row.Params) > 4
			if many {
				all := url.Values{}
				for _, name := range row.Params {
					all.Set(name, x)
				}
				addresses = append(addresses, address(row.Path)+"?"+all.Encode())
			}
			for k, name := range row.Params {
				if many && (i+k)%3 != 0 {
					continue
				}
				if name == "q" { // also as a condition, where it is valid
					addresses = append(addresses, address(row.Path)+"?"+url.Values{"q": {`ua:"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(x) + `"`}}.Encode())
				}
				addresses = append(addresses, address(row.Path)+"?"+url.Values{name: {x}}.Encode())
			}
			for _, part := range strings.Split(row.Path, "/") {
				if strings.HasPrefix(part, "{") {
					addresses = append(addresses, address(strings.Replace(row.Path, part, url.PathEscape(x), 1)))
				}
			}
			if row.Path == "/" {
				addresses = append(addresses, "/"+url.PathEscape(x), "/?"+url.QueryEscape(x)+"=1")
			}
		}
	}
	for tab := range addressTabs {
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
			for i := tab; i < len(addresses); i += addressTabs {
				here = addresses[i]
				p.Go(r.URL + here)
				clean(t, p, here)
				r.Clock.Forward(2 * time.Second)
			}
		})
	}
	// The page of the same address reads the stream. What it answers here must
	// never be a document.
	t.Run("streams", func(t *testing.T) {
		t.Parallel()
		if len(streams) == 0 {
			t.Fatal("there is no stream of alerts")
		}
		c := &client{t: t, url: r.URL}
		c.ask(http.MethodPost, "/sign-in", url.Values{"token": {secret}})
		for _, x := range corpus(t) {
			for _, name := range streams {
				at := "/alerts/live?" + url.Values{name: {x}}.Encode()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, r.URL+at, nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Cookie", c.cookie)
				res, err := http.DefaultClient.Do(req)
				// The collector notices a moment later that the stream before was left.
				for range 100 {
					if err != nil || res.StatusCode != http.StatusTooManyRequests {
						break
					}
					_ = res.Body.Close()
					time.Sleep(10 * time.Millisecond) //aztarn:allow-sleep waits for another goroutine or program
					res, err = http.DefaultClient.Do(req)
				}
				if err != nil {
					t.Fatal(err)
				}
				_ = res.Body.Close()
				if kind := res.Header.Get("Content-Type"); res.StatusCode == http.StatusOK && !strings.HasPrefix(kind, "text/event-stream") || res.Header.Get("X-Content-Type-Options") != "nosniff" || res.StatusCode != http.StatusOK && res.StatusCode != http.StatusBadRequest {
					t.Errorf("%s answers %d, %s", at, res.StatusCode, kind)
				}
				r.Clock.Forward(2 * time.Second)
			}
		}
	})
	// A form that this site sends itself, with what a person can put in it:
	// every text in all its fields at once, which a refused form shows again,
	// and a third of them in each field alone, for what is said about it;
	// fewer in a form with many fields, where each text is still alone in some.
	type sending struct {
		path  string
		names []string
		text  string
	}
	var forms []sending
	for _, row := range ui.List() {
		if len(row.Form) == 0 {
			continue
		}
		for i, x := range corpus(t) {
			forms = append(forms, sending{address(row.Path), row.Form, x})
			for k, name := range row.Form {
				if (i+k)%max(3, len(row.Form)/3) == 0 {
					forms = append(forms, sending{address(row.Path), []string{name}, x})
				}
			}
		}
	}
	for tab := range formTabs {
		t.Run(fmt.Sprintf("forms-%d", tab+1), func(t *testing.T) {
			t.Parallel()
			p := browser.Open(t, browser.Options{})
			signIn(p, r, secret)
			for i := tab; i < len(forms); i += formTabs {
				f := forms[i]
				text, _ := json.Marshal(f.text)
				names, _ := json.Marshal(f.names)
				p.Leave(fmt.Sprintf(`(() => {
  const f = document.createElement("form");
  f.method = "post"; f.action = %q; f.id = "sent";
  for (const name of %s) {
    const i = document.createElement("input");
    i.name = name; i.value = %s;
    f.append(i);
  }
  document.querySelector("main").prepend(f);
  f.requestSubmit();
})()`, f.path, names, text))
				if strings.HasPrefix(p.URL(), r.URL+"/sign-in") && !strings.HasPrefix(f.path, "/sign-in") {
					t.Fatalf("%+v: signed out", f)
				}
				clean(t, p, fmt.Sprintf("%+v", f))
				if f.path == "/sign-in" {
					signIn(p, r, secret)
				}
				r.Clock.Forward(20 * time.Second)
			}
		})
	}
}

// Every text as the name of a saved search, which every screen shows, and as
// what a deep search looks for.
//
// Requirements: 005/FR-004
func TestNames(t *testing.T) {
	r, secret := start(t)
	p := browser.Open(t, browser.Options{})
	signIn(p, r, secret)
	for _, x := range corpus(t) {
		r.Clock.Forward(10 * time.Second)
		p.Go(r.URL + "/search?q=code:200&last=1h")
		p.Click("#save summary")
		name, _ := json.Marshal(x)
		p.Do(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`document.getElementById("new-name").value = %s; undefined`, name)))
		p.Follow("#save button")
		// A name with characters that are not seen is refused.
		seen := !strings.ContainsFunc(x, func(c rune) bool { return !unicode.IsPrint(c) }) && strings.TrimSpace(x) == x
		if browser.Eval[bool](p, `document.querySelector("#saved-search h2") !== null`) != seen {
			t.Errorf("%q: saved: %t: %s", x, !seen, p.Text("main"))
		}
		clean(t, p, fmt.Sprintf("%q as a name", x))
		p.Go(r.URL + "/deep-searches?" + url.Values{"text": {x}, "last": {"1h"}}.Encode())
		p.Follow("#deep-form button.primary")
		if !strings.HasPrefix(p.URL(), r.URL+"/deep-searches/") {
			t.Errorf("%q: not started: %s", x, p.Text("main"))
		}
		clean(t, p, fmt.Sprintf("%q in a deep search", x))
	}
	for _, path := range []string{"/search", "/deep-searches"} {
		p.Go(r.URL + path)
		clean(t, p, path)
	}
}

// Every text as the label of a trunk, which its page, the calls and the panel
// show, and as the value of a header, which a form writes again.
//
// Requirements: 005/FR-004, 006/FR-022
func TestTrunkNames(t *testing.T) {
	r, secret := start(t)
	p := browser.Open(t, browser.Options{})
	signIn(p, r, secret)
	for i, x := range corpus(t) {
		if strings.ContainsFunc(x, unicode.IsControl) || len([]rune(x)) > definitions.MaxLabel || strings.TrimSpace(x) != x {
			continue // refused, which the forms of TestParameters show
		}
		r.Clock.Forward(20 * time.Second)
		label, _ := json.Marshal(x)
		p.Go(r.URL + "/trunks/edit")
		p.Do(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`document.getElementById("name").value = "one"; document.getElementById("label").value = %[1]s; document.getElementById("addresses").value = "192.0.2.0/24\n203.0.113.0/24 header=X-Text:" + %[1]s; undefined`, label)))
		p.Follow("#see")
		clean(t, p, fmt.Sprintf("%q in a preview", x))
		p.Follow("#save")
		if !strings.Contains(p.URL(), "saved=1") {
			t.Errorf("%q: not saved: %s", x, p.Text("main"))
		}
		clean(t, p, fmt.Sprintf("%q as a label", x))
		id := fmt.Sprintf("trunk-%d@example.com", i)
		p.Go(r.URL + "/live")
		r.Play(webrig.Message{At: r.Clock.Now(), First: "INVITE sip:5550002@example.com SIP/2.0", CallID: id, CSeq: "1 INVITE"})
		uuid := r.Live(id, 1)
		p.Until(fmt.Sprintf(`document.querySelector('#rows tr[data-row="%s"]') !== null`, uuid))
		clean(t, p, fmt.Sprintf("%q in the panel", x))
		p.Go(r.URL + "/calls/" + uuid)
		clean(t, p, fmt.Sprintf("%q in a call", x))
		p.Go(r.URL + "/trunks/edit?trunk=one")
		clean(t, p, fmt.Sprintf("%q in the form", x))
		p.Follow("#remove button")
	}
}

// Every text as the note of an acknowledgement and as the reason of a
// suppression, which the list, the call and the rules show.
//
// Requirements: 005/FR-004, 006/FR-015, 006/FR-016
func TestNotes(t *testing.T) {
	r := webrig.Start(t, "../../../testdata/golden")
	_, secret := r.Token("person", nil)
	uuid := r.Calls["two-points-loss-between"][0].String()
	p := browser.Open(t, browser.Options{Height: 2000})
	signIn(p, r, secret)
	fill := func(id, text string) {
		b, _ := json.Marshal(text)
		p.Do(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`document.getElementById(%q).value = %s; undefined`, id, b)))
	}
	for _, x := range corpus(t) {
		if strings.ContainsFunc(x, unicode.IsControl) || len([]rune(x)) > definitions.MaxReason || strings.TrimSpace(x) != x {
			continue // refused, which the forms of TestParameters show
		}
		r.Clock.Forward(20 * time.Second)
		p.Go(r.URL + "/calls/" + uuid)
		p.Click(".acknowledge summary")
		fill("note-media.loss", x)
		p.Follow(".acknowledge button")
		if browser.Eval[int](p, `document.querySelectorAll(".acknowledged").length`) != 1 {
			t.Errorf("%q: not acknowledged", x)
		}
		clean(t, p, fmt.Sprintf("%q as a note", x))
		p.Go(r.URL + "/findings?last=7d&state=all")
		clean(t, p, fmt.Sprintf("%q in the list", x))
		p.Go(r.URL + "/calls/" + uuid)
		p.Follow("form.acknowledge button")
		p.Go(r.URL + "/calls/" + uuid)
		p.Click(".suppress summary")
		fill("suppress-reason-media.loss", x)
		p.Follow(".suppress button")
		if browser.Eval[int](p, `document.querySelectorAll('tr[data-state="active"]').length`) != 1 {
			t.Errorf("%q: not suppressed: %s", x, p.Text("main"))
		}
		clean(t, p, fmt.Sprintf("%q as a reason", x))
		p.Follow(`tr[data-state="active"] button`)
	}
}

// Every text as the identifier that joins two legs, from another leg and
// from another node: in the call, in the whole call, and as the script adds
// what comes later.
//
// Requirements: 005/FR-004, 007/FR-024
func TestLegs(t *testing.T) {
	r, secret := start(t)
	p := browser.Open(t, browser.Options{Height: 3000})
	signIn(p, r, secret)
	for i, x := range corpus(t) {
		if len(x) > correlation.MaxValue-2 {
			continue // too long to identify anything
		}
		leg := func(n int) webrig.Message {
			who := `"` + x + `" <sip:x@example.com>`
			return webrig.Message{Node: fmt.Sprintf("node%d-%s", n, x), At: r.Clock.Now(), First: "INVITE sip:x@example.org SIP/2.0", CallID: fmt.Sprintf("%d-%d-%s", i, n, x), CSeq: "1 INVITE", From: who + ";tag=a", To: who, More: []string{fmt.Sprintf("X-CID: %d%s", i, x)}}
		}
		m := leg(1)
		r.Play(m)
		uuid := r.Live(m.CallID, 1)
		p.Go(r.URL + "/calls/" + uuid)
		p.Until(`document.querySelector(".hop") && !document.getElementById("live").hidden`)
		r.Play(leg(2))
		p.Until(`document.querySelectorAll("table.legs tbody tr").length === 2`)
		clean(t, p, fmt.Sprintf("%q in a leg that the script adds", x))
		p.Go(r.URL + "/calls/" + uuid)
		p.Until(`document.getElementById("evidence")?.textContent.includes("X-CID")`)
		clean(t, p, fmt.Sprintf("%q in a leg", x))
		p.Go(r.URL + "/calls/" + uuid + "/whole")
		p.Until(`document.querySelectorAll(".hop").length === 2`)
		clean(t, p, fmt.Sprintf("%q in the whole call", x))
		r.Clock.Forward(5 * time.Second)
	}
}

// Every text in the forms of the correlation, which write it again, and as
// the value of a header that is not used.
//
// Requirements: 005/FR-004, 007/FR-014, 007/FR-023
func TestCorrelationTexts(t *testing.T) {
	r, secret := start(t)
	p := browser.Open(t, browser.Options{})
	signIn(p, r, secret)
	n := 0
	for i, x := range corpus(t) {
		if strings.ContainsFunc(x, unicode.IsControl) || strings.TrimSpace(x) != x || x == "" {
			continue
		}
		n++
		for range 3 { // it comes back after its calls ended
			r.Play(
				webrig.Message{At: r.Clock.Now(), First: "INVITE sip:5550002@example.com SIP/2.0", CallID: fmt.Sprintf("value-%d-%d@example.com", i, r.Clock.Now().Unix()), CSeq: "1 INVITE", More: []string{"X-CID: " + x}},
				webrig.Message{At: r.Clock.Now().Add(time.Millisecond), First: "SIP/2.0 486 Busy Here", CallID: fmt.Sprintf("value-%d-%d@example.com", i, r.Clock.Now().Unix()), CSeq: "1 INVITE", Src: webrig.Bob, Dst: webrig.Alice},
			)
			r.Clock.Forward(10 * time.Second)
			r.Until("the end", func() bool {
				r.Clock.Forward(time.Second)
				return len(slices.Collect(r.Hub.Rows(access.Everything()))) == 0
			})
		}
		text, _ := json.Marshal(x)
		p.Go(r.URL + "/correlation/settings")
		p.Do(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`for (const id of ["headers", "fingerprint_threshold"]) document.getElementById(id).value = %[1]s; document.getElementById("hosts").value = %[1]s + ": " + %[1]s; undefined`, text)))
		p.Follow("#save")
		if browser.Eval[int](p, `document.querySelectorAll("#not-accepted li").length`) == 0 {
			t.Errorf("%q: accepted", x)
		}
		clean(t, p, fmt.Sprintf("%q in the settings", x))
	}
	p.Go(r.URL + "/correlation/settings")
	if got := browser.Eval[int](p, `document.querySelectorAll("#aside tbody tr").length`); got < n/2 {
		t.Errorf("%d values of %d", got, n)
	}
	clean(t, p, "the values that are not used")
}

// Every text as the note of a review of a link.
//
// Requirements: 005/FR-004, 007/FR-006
func TestReviewNotes(t *testing.T) {
	r, secret := start(t)
	at := r.Clock.Now()
	legs := webrig.Transferred("moved")
	ids := r.PlayLegs(at, legs)
	r.EndLegs(at, legs)
	p := browser.Open(t, browser.Options{Height: 2000})
	signIn(p, r, secret)
	for _, x := range corpus(t) {
		if strings.ContainsFunc(x, unicode.IsControl) || strings.TrimSpace(x) != x {
			continue
		}
		r.Clock.Forward(20 * time.Second)
		p.Go(r.URL + "/calls/" + ids[0])
		b, _ := json.Marshal(x)
		p.Do(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`for (const x of document.querySelectorAll("#legs details")) x.open = true; document.querySelector("#evidence textarea").value = %s; undefined`, b)))
		p.Follow(`#evidence button[value="rejected"]`)
		if browser.Eval[int](p, `document.querySelectorAll("#rejected .acknowledged").length`) != 1 {
			t.Errorf("%q: not rejected", x)
		}
		clean(t, p, fmt.Sprintf("%q as a note", x))
		p.Go(r.URL + "/correlation?last=7d&state=all")
		clean(t, p, fmt.Sprintf("%q in the list", x))
		p.Go(r.URL + "/calls/" + ids[0])
		p.Do(chromedp.Evaluate[chromedp.Void](`document.getElementById("rejected").open = true; undefined`))
		p.Follow(`#rejected form:not(.form) button`)
	}
}
