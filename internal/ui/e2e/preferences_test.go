// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/i18n"
	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/testkit/webrig"
)

const (
	page       = `[document.documentElement.lang, getComputedStyle(document.documentElement).colorScheme].join(" ")`
	dialogOpen = `document.getElementById("help").open`
)

// prefer sends the form of the preferences. The fields that v does not name
// keep what they have.
func prefer(p *browser.Page, r *webrig.Rig, v map[string]string) {
	r.Clock.Forward(5 * time.Second) // below the rate of the API
	p.Go(r.URL + "/preferences")
	for id, x := range v {
		browser.Eval[bool](p, fmt.Sprintf(`document.getElementById(%q).value = %q, true`, id, x))
	}
	p.Follow("#preferences button.primary")
}

// The three scenarios of the story.
//
// Requirements: 005/FR-005, 005/FR-008, 005/FR-028, 005/FR-032
func TestPreferences(t *testing.T) {
	r := withCalls(t)
	uuid := r.Calls["basic-call"][0].String()

	// 2: without a preference, the language and the theme of the browser.
	for lang, want := range map[string]string{"es-AR": "es", "fr": "en"} {
		p := browser.Open(t, browser.Options{Lang: lang, Dark: lang == "fr"})
		p.Go(r.URL + "/")
		if got := browser.Eval[string](p, page); got != want+" light dark" {
			t.Errorf("%s: %q", lang, got)
		}
	}

	id, secret := r.Token("ana", nil)
	ana := browser.Open(t, browser.Options{Lang: "en", Zone: "Asia/Tokyo"})
	ana.Go(r.URL + "/preferences")
	signIn(ana, secret)
	at(t, ana, r.URL+"/preferences")
	ana.Until(`document.querySelectorAll("#zones option").length > 300`)
	browser.Accessible(t, ana)
	shot(ana, "preferences-en-light")
	if got := ana.Text("#example"); !strings.Contains(got, "12,345.6") || !strings.Contains(got, "UTC+09:00") {
		t.Errorf("without a choice: %q", got)
	}

	// 1: Spanish everywhere, and SIP as it is.
	prefer(ana, r, map[string]string{"language": "es", "theme": "dark", "zone": "America/Buenos_Aires"})
	if got := browser.Eval[string](ana, page); got != "es dark" {
		t.Errorf("after the change: %q", got)
	}
	if got := ana.Text("#example"); !strings.Contains(got, "12.345,6") || !strings.Contains(got, "UTC-03:00") {
		t.Errorf("after the change: %q", got)
	}
	browser.Accessible(t, ana)
	shot(ana, "preferences-es-dark")

	// 3: another person, another time zone, and a link between them.
	_, other := r.Token("luis", nil)
	luis := browser.Open(t, browser.Options{Lang: "en", Zone: "Europe/Madrid"})
	luis.Go(r.URL + "/calls/" + uuid)
	signIn(luis, other)
	luis.Until(drawn)
	open(ana, r, uuid)
	clock := `document.querySelector(".ladder").parentElement.textContent.match(/UTC([+-]\d\d:\d\d)?/)[0]`
	if a, b := browser.Eval[string](ana, clock), browser.Eval[string](luis, clock); a != "UTC-03:00" || b == a || b == "UTC" {
		t.Errorf("the zones are %q and %q", a, b)
	}
	if got := ana.Text(".ladder"); !strings.Contains(got, "INVITE") {
		t.Errorf("the ladder has %q", got)
	}
	ana.Go(everything(r, ""))
	luis.Go(ana.URL())
	if a, b := sent(t, ana, "from")+sent(t, ana, "to"), sent(t, luis, "from")+sent(t, luis, "to"); a == "" || a != b {
		t.Errorf("the periods are %q and %q", a, b)
	}
	ids := `[...document.querySelectorAll("[data-row]")].map((x) => x.dataset.row).join()`
	if a, b := browser.Eval[string](ana, ids), browser.Eval[string](luis, ids); a == "" || a != b {
		t.Error("the link shows other calls")
	}

	// After a renewal, in another browser.
	_, renewed, _, err := r.APITokens.Renew(id, 0, operator, nil)
	if err != nil {
		t.Fatal(err)
	}
	again := browser.Open(t, browser.Options{Lang: "en"})
	again.Go(r.URL + "/live")
	signIn(again, renewed)
	if got := browser.Eval[string](again, page); got != "es dark" {
		t.Errorf("after the renewal: %q", got)
	}
}

// Requirements: 005/FR-008, 005/FR-028
func TestDisplayBeforeSigningIn(t *testing.T) {
	r := webrig.Start(t, "")
	for _, noScript := range []bool{false, true} {
		p := browser.Open(t, browser.Options{Lang: "en", NoScript: noScript})
		p.Go(r.URL + "/search")
		browser.Eval[bool](p, `document.getElementById("language").value = "es", document.getElementById("theme").value = "dark", true`)
		p.Follow("#display button")
		at(t, p, r.URL+"/sign-in?next=%2Fsearch")
		if got := browser.Eval[string](p, page); got != "es dark" {
			t.Errorf("without script %t: %q", noScript, got)
		}
		if !noScript { // axe is a script
			browser.Accessible(t, p)
		}
		shot(p, "display-es-dark")
	}
}

// on are the addresses of the rows of the contract that show a page.
func on(t *testing.T, r *webrig.Rig, p *browser.Page) (out []string) {
	t.Helper()
	call := "/calls/" + r.Calls["basic-call"][0].String()
	job := strings.TrimPrefix(startDeep(t, p, r, url.Values{"text": {"INVITE"}, "last": {"399d"}}), r.URL)
	agent(t, r, "edge-1")
	is := map[string][]string{
		"/":        nil, // leads to the first page
		"/sign-in": {"/sign-in"}, "/live": {"/live"}, "/search": {"/search", strings.TrimPrefix(everything(r, ""), r.URL), "/search?q=code:"}, "/calls/{uuid}": {call}, "/compare": {"/compare?all=1&a=" + r.Calls["busy"][0].String() + "&b=" + r.Calls["early-media"][0].String()},
		"/calls/{uuid}/messages/{seq}": {call + "/messages/1"}, "/deep-searches": {"/deep-searches"}, "/deep-searches/{id}": {job}, "/nodes": {"/nodes"},
		"/nodes/hep-source": {"/nodes/hep-source", "/nodes/hep-source?name=proxy&addresses=192.0.2.10"}, "/nodes/{id}/revoke": {"/nodes/edge-1/revoke"}, "/system": {"/system"}, "/preferences": {"/preferences?saved=1"},
		// Not pages: a stream, JSON and files.
		"/live/panel": nil, "/calls/{uuid}/state": nil, "/calls/{uuid}/raw": nil, "/deep-searches/{id}/state": nil, "/license": nil, "/assets/{hash}/{file}": nil,
		// Not in this version yet.
		"/about": {"/about"},
	}
	b, err := os.ReadFile("../../../specs/005-web-ui/contracts/pages.md")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, m := range regexp.MustCompile("(?m)^\\| `GET ([^`]+)`").FindAllStringSubmatch(string(b), -1) {
		list, ok := is[m[1]]
		if !ok {
			t.Errorf("no example of %s", m[1])
		}
		n++
		out = append(out, list...)
	}
	if n != len(is) {
		t.Errorf("%d rows, want %d", n, len(is))
	}
	return append(out, "/unknown")
}

// texts are those that a person reads or hears, without what was captured.
const texts = `(() => {
  const out = new Set(), skip = "script, style, code, pre, kbd, [lang]:not(html), .hop, #zones";
  const walk = document.createTreeWalker(document.documentElement, NodeFilter.SHOW_TEXT);
  while (walk.nextNode()) if (!walk.currentNode.parentElement.closest(skip)) out.add(walk.currentNode.data.trim());
  for (const el of document.querySelectorAll("*")) for (const a of ["aria-label", "title", "placeholder", "alt", "data-label"]) if (el.hasAttribute(a) && !el.closest(skip)) out.add(el.getAttribute(a).trim());
  return [...out].filter((x) => /\p{L}{2}/u.test(x));
})()`

// says tells which texts are of a language only.
type says struct {
	exact map[string]string
	with  map[string]*regexp.Regexp // texts with arguments
}

var argument = regexp.MustCompile(`%(\[\d\])?[a-z]|\{\d\}`)

func sayings(lang string) says {
	s := says{map[string]string{}, map[string]*regexp.Regexp{}}
	for _, key := range i18n.Keys(lang) {
		text, _ := i18n.Lookup(lang, key)
		if !argument.MatchString(text) {
			s.exact[text] = key
			continue
		}
		parts := argument.Split(text, -1)
		if len(regexp.MustCompile(`\p{L}`).FindAllString(strings.Join(parts, ""), -1)) < 4 {
			continue // hardly a word: it would match anything
		}
		for i := range parts {
			parts[i] = regexp.QuoteMeta(parts[i])
		}
		s.with[key] = regexp.MustCompile(`^(?s:` + strings.Join(parts, `.*`) + `)$`)
	}
	return s
}

func (s says) key(text string) string {
	if k := s.exact[text]; k != "" {
		return k
	}
	for k, re := range s.with {
		if re.MatchString(text) {
			return k
		}
	}
	return ""
}

// Every page of the contract, in both languages: no text of the other one,
// and no key without its text.
//
// Requirements: 005/FR-005, 005/FR-028
func TestPagesInBothLanguages(t *testing.T) {
	r := deepRig(t)
	p := searching(t, r, browser.Options{Lang: "en"})
	list := on(t, r, p)
	of := map[string]says{"en": sayings("en"), "es": sayings("es")}
	if of["es"].key("Preferencias") == "" || of["es"].key("Abrir: Nodos") == "" || of["en"].key("Preferencias") != "" {
		t.Fatal("the languages are not told apart")
	}
	for lang, other := range map[string]string{"es": "en", "en": "es"} {
		prefer(p, r, map[string]string{"language": lang})
		n := 0
		for _, path := range list {
			r.Clock.Forward(10 * time.Second)
			if path == "/sign-in" { // signed in, it leads elsewhere
				q := browser.Open(t, browser.Options{Lang: lang})
				q.Go(r.URL + path)
				n += foreign(t, q, path, of[lang], of[other])
				continue
			}
			p.Go(r.URL + path)
			if strings.HasPrefix(path, "/calls/") && !strings.Contains(path, "/messages/") {
				p.Until(drawn)
			}
			if got := browser.Eval[string](p, "document.documentElement.lang"); got != lang {
				t.Errorf("%s is in %q", path, got)
			}
			n += foreign(t, p, path, of[lang], of[other])
		}
		if n < 200 {
			t.Errorf("%s: only %d texts", lang, n)
		}
	}
}

func foreign(t *testing.T, p *browser.Page, path string, own, other says) int {
	t.Helper()
	list := browser.Eval[[]string](p, texts)
	for _, x := range list {
		if key := other.key(x); key != "" && own.key(x) == "" {
			t.Errorf("%s: %q is %s of the other language", path, x, key)
		}
		if regexp.MustCompile(`^(ui|err|preferences)\.[\w.-]+$`).MatchString(x) {
			t.Errorf("%s: %q is a key", path, x)
		}
	}
	return len(list)
}

// Each shortcut does what a control that can be seen does.
//
// Requirements: 005/FR-007
func TestShortcuts(t *testing.T) {
	r := deepRig(t)
	p := searching(t, r, browser.Options{})
	call := r.URL + "/calls/" + r.Calls["three-node-skew-50ms"][0].String()
	visible := func(keys string) {
		t.Helper()
		if !browser.Eval[bool](p, fmt.Sprintf(`[...document.querySelectorAll('[data-key="%s"]')].some((x) => x.checkVisibility())`, keys)) {
			t.Errorf("no visible control for %q at %s", keys, p.URL())
		}
	}
	for keys, path := range map[string]string{"g l": "/live", "g s": "/search", "g d": "/deep-searches", "g n": "/nodes"} {
		r.Clock.Forward(10 * time.Second)
		p.Go(r.URL + "/preferences")
		visible(keys)
		p.Press(strings.ReplaceAll(keys, " ", ""))
		p.Until(`location.pathname === "` + path + `" && document.readyState === "complete"`)
	}
	p.Go(everything(r, ""))
	visible("/")
	p.Do(blur())
	p.Press("/")
	p.Until(`document.activeElement.closest("form")`)
	p.Do(blur())
	p.Press("jj")
	row := browser.Eval[string](p, focused)
	p.Press("k")
	first := browser.Eval[string](p, focused)
	if row == first || browser.Eval[string](p, `document.querySelector("[data-row]").dataset.row`) != first {
		t.Errorf("j and k lead to %q and %q", row, first)
	}
	p.Press(kb.Enter)
	p.Until(`document.getElementById("call")?.dataset.uuid === "` + first + `"`)
	r.Clock.Forward(10 * time.Second)

	open(p, r, uuidOf(call))
	p.Until(`!document.getElementById("raw-button").hidden`)
	visible("r")
	visible("Escape")
	if !browser.Eval[bool](p, `document.querySelector("button.fold").checkVisibility()`) {
		t.Error("no visible control to unfold")
	}
	p.Press("r")
	p.Until(`!document.getElementById("raw").hidden`)
	p.Press(kb.Escape)
	p.Until(`document.getElementById("raw").hidden`)

	// The help, by its key and by its control, and nothing behind it.
	p.Go(r.URL + "/live")
	visible("?")
	p.Press("?")
	p.Until(dialogOpen)
	browser.Accessible(t, p)
	shot(p, "help")
	p.Press("gs")
	p.Press(kb.Escape)
	p.Until("!" + dialogOpen)
	at(t, p, r.URL+"/live")
	p.Click("#open-help")
	p.Until(dialogOpen)
	p.Click("#help [data-close]")
	p.Until("!" + dialogOpen)

	// Off: only the controls.
	p.Go(r.URL + "/preferences")
	p.Click("[name=shortcuts]")
	p.Follow("#preferences button.primary")
	p.Do(blur())
	p.Press("?gs")
	if browser.Eval[bool](p, dialogOpen) || !strings.HasPrefix(p.URL(), r.URL+"/preferences") {
		t.Error("a shortcut works although they are off")
	}
	p.Click("#open-help")
	p.Until(dialogOpen)
}

func uuidOf(address string) string { return address[strings.LastIndex(address, "/")+1:] }

// Requirements: 005/FR-006, 005/FR-007, 005/FR-028
func TestPreferencesOnSmallScreensAndWithoutScript(t *testing.T) {
	r := webrig.Start(t, "")
	for _, lang := range []string{"en", "es"} {
		for _, width := range []int{390, 1024, 1920} {
			t.Run(fmt.Sprintf("%s-%d", lang, width), func(t *testing.T) {
				p := searching(t, r, browser.Options{Lang: lang, Width: width, NoScript: width == 1024})
				p.Go(r.URL + "/preferences")
				if wide := browser.Eval[[]string](p, inside); len(wide) != 0 {
					t.Errorf("wider than the window: %q", wide)
				}
				shot(p, fmt.Sprintf("preferences-%s-%d", lang, width))
				if width == 1024 {
					p.Click("#open-help")
					p.Until(`location.hash === "#keys"`)
				} else {
					browser.Accessible(t, p)
					p.Click("#open-help")
					p.Until(dialogOpen)
					browser.Accessible(t, p)
					shot(p, fmt.Sprintf("help-%s-%d", lang, width))
				}
				r.Clock.Forward(10 * time.Second)
			})
		}
	}
}
