// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp/kb"

	"github.com/peker-cloud/aztarn/internal/testkit/browser"
	"github.com/peker-cloud/aztarn/internal/ui/assets"
)

func TestMain(m *testing.M) { browser.Main(m) }

const policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// site serves one page with the files of the UI, and what handle answers.
func site(t *testing.T, lang, body, script string, handle http.HandlerFunc) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutPrefix(r.URL.Path, "/a/"); ok && name != "test.js" {
			assets.Serve(w, assets.Hash(), name, false)
			return
		}
		w.Header().Set("Content-Security-Policy", policy)
		switch r.URL.Path {
		case "/a/test.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, script)
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html lang="%s"><title>x</title><link rel="icon" href="/a/favicon.svg"><link rel="stylesheet" href="/a/app.css"><script type="module" src="/a/test.js"></script>%s`, lang, body)
		default:
			handle(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s.URL + "/"
}

// The browser writes what the server writes.
//
// Requirements: 005/FR-005, 005/FR-029
func TestFormatOfTheBrowser(t *testing.T) {
	examples, err := os.ReadFile("../format/testdata/examples.json")
	if err != nil {
		t.Fatal(err)
	}
	p := browser.Open(t, browser.Options{Lang: "en", Zone: "Asia/Tokyo"})
	p.Go(site(t, "en", "", `
import { Format } from "./format.js";
const texts = { en: (await import("./text-en.js")).default, es: (await import("./text-es.js")).default };
const examples = await (await fetch("/examples")).json();
window.wrong = [];
window.ran = 0;
for (const { f, lang, zone, in: v, out } of examples) {
  const format = new Format(lang, texts[lang]["ui.js.months"], zone);
  const got = f === "cell" ? format.over(v[0], v[1]).cell(v[2]) : f === "heading" ? format.over(v[0], v[1]).heading() : format[f](...v);
  window.ran++;
  if (got !== out) window.wrong.push(JSON.stringify([f, lang, zone, v, got, out]));
}
window.done = true;`, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(examples) }))
	p.Until("window.done")
	for _, x := range browser.Eval[[]string](p, "window.wrong") {
		t.Error(x)
	}
	var all []json.RawMessage
	if err := json.Unmarshal(examples, &all); err != nil || browser.Eval[int](p, "window.ran") != len(all) {
		t.Error("not every example ran", err)
	}
}

// The scripts divide a query as the collector does.
//
// Requirements: 005/FR-012
func TestPartsOfTheBrowser(t *testing.T) {
	examples, err := os.ReadFile("../../query/testdata/parts.json")
	if err != nil {
		t.Fatal(err)
	}
	p := browser.Open(t, browser.Options{})
	p.Go(site(t, "en", "", `
import { parts } from "./parts.js";
const same = (text) => parts(text).map(([from, to]) => text.slice(from, to));
const examples = await (await fetch("/examples")).json();
window.ran = examples.length;
window.wrong = examples.filter((x) => JSON.stringify(same(x.text)) !== JSON.stringify(x.parts)).map((x) => JSON.stringify([x, same(x.text)]));`,
		func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(examples) }))
	p.Until("window.wrong")
	if wrong := browser.Eval[[]string](p, "window.wrong"); len(wrong) != 0 || browser.Eval[int](p, "window.ran") < 10 {
		t.Error(wrong)
	}
}

// Requirements: 005/FR-007
func TestShortcutsAndLists(t *testing.T) {
	const body = `<a href="#live" data-key="g l">Live</a> <label>Query <input id="q" data-key="/"></label> <button data-dialog="help" data-key="?">Help</button>
<dialog id="help"><button data-close>Close</button></dialog><button id="c" data-copy="q">Copy</button><p id="said"></p>
<table><tbody data-list><tr data-row id="r1"><td><a href="#one">1</a><tr data-row id="r2"><td><a href="#two">2</a><tr data-row id="r3"><td><a href="#three">3</a></table>`
	p := browser.Open(t, browser.Options{})
	url := site(t, "es", body, `import "./app.js"; window.done = true;`, http.NotFound)
	p.Go(url)
	p.Until("window.done")
	focus := func(id string) {
		t.Helper()
		p.Until(`document.activeElement.id === "` + id + `"`)
	}
	at := func(hash string) { t.Helper(); p.Until(`location.hash === "` + hash + `"`) }

	p.Press("gl")
	at("#live")
	p.Press("j") // the first step goes to the first row
	focus("r1")
	p.Press("j")
	focus("r2")
	p.Press(kb.ArrowDown + kb.ArrowDown)
	focus("r3")
	p.Press("k" + kb.Enter)
	at("#two")
	p.Press(kb.Home)
	focus("r1")
	if n := browser.Eval[int](p, `document.querySelectorAll('[data-row][tabindex="0"]').length`); n != 1 {
		t.Errorf("%d rows are reached with Tab", n)
	}
	p.Click("#r3 td")
	at("#three")

	// While somebody writes, a letter is a letter.
	p.Press("/")
	focus("q")
	p.Press("gl?j")
	if v := browser.Eval[string](p, `document.getElementById("q").value`); v != "gl?j" {
		t.Errorf("the field has %q", v)
	}
	at("#three")

	p.Do(blur())
	p.Press("?")
	p.Until(`document.getElementById("help").open`)
	p.Press("gl")
	at("#three")
	p.Press(kb.Escape)
	p.Until(`!document.getElementById("help").open`)

	p.Click("#c")
	p.Until(`["Copiado.", "El navegador no permitió copiar. Seleccione el texto y cópielo."].includes(document.getElementById("said").textContent)`)

	// Turned off, they do nothing; the arrows of a list go on.
	p.Go(site(t, "en", body, `document.documentElement.dataset.shortcuts = "off"; await import("./app.js"); window.done = true;`, http.NotFound))
	p.Until("window.done")
	p.Press("gl?j")
	if got := browser.Eval[string](p, `location.hash + document.activeElement.id + document.getElementById("help").open`); got != "false" {
		t.Errorf("a shortcut worked: %q", got)
	}
	p.Do(focusOn("#r1"))
	p.Press(kb.ArrowDown)
	focus("r2")
}

// Requirements: 005/FR-003
func TestStreamConnectsAgain(t *testing.T) {
	var mu sync.Mutex
	asked, answer := 0, "events"
	set := func(s string) { mu.Lock(); answer = s; mu.Unlock() }
	count := func() int { mu.Lock(); defer mu.Unlock(); return asked }
	cut := make(chan struct{})
	url := site(t, "en", "", `
import { Stream } from "./stream.js";
window.got = [];
window.states = [];
window.loads = Number(sessionStorage.loads ?? 0);
sessionStorage.loads = window.loads + 1;
new Stream("/stream", { row: (v) => window.got.push(v.n) }, (state, last, code) => window.states.push([state, last instanceof Date, code ?? ""].join(" ")));`,
		func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			asked++
			now := answer
			mu.Unlock()
			switch now {
			case "refused":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"code":"AZ-1323"}}`)
				return
			case "over":
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: row\ndata: {\"n\": %d}\n\n", count())
			_ = http.NewResponseController(w).Flush()
			select {
			case <-cut:
			case <-r.Context().Done():
			}
		})
	p := browser.Open(t, browser.Options{})
	p.Go(url)
	p.Until(`window.got.length === 1 && window.states.at(-1).startsWith("current")`)
	cut <- struct{}{} // the connection is lost, and comes back
	p.Until(`window.got.length === 2`)
	set("refused")
	cut <- struct{}{}
	p.Until(`window.states.at(-1) === "refused true AZ-1323"`)
	p.Until(`window.states.at(-1) === "old true "`)
	if n := browser.Eval[int](p, "window.loads"); n != 0 {
		t.Errorf("the page was loaded again %d times", n)
	}

	// The session is over: the page asks again, and the server decides.
	set("over")
	p = browser.Open(t, browser.Options{})
	p.Go(url)
	p.Until("window.loads >= 1")
}

// A cable that is pulled closes nothing: the page notices the silence, says
// that its values are old, and connects again.
//
// Requirements: 005/FR-003, 005/FR-010
func TestStreamThatGoesSilent(t *testing.T) {
	var silent atomic.Bool
	var asked atomic.Int32
	url := site(t, "en", "", `
import { Stream } from "./stream.js";
window.states = [];
const began = performance.now();
new Stream("/stream", {}, (state) => window.states.push([state, performance.now() - began]));`,
		func(w http.ResponseWriter, r *http.Request) {
			asked.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_ = http.NewResponseController(w).Flush()
			for beat := time.NewTicker(2 * time.Second); r.Context().Err() == nil; {
				select {
				case <-beat.C:
				case <-r.Context().Done():
				}
				if !silent.Load() {
					_, _ = io.WriteString(w, "event: beat\ndata: {}\n\n")
					_ = http.NewResponseController(w).Flush()
				}
			}
		})
	p := browser.Open(t, browser.Options{})
	p.Go(url)
	p.Until(`window.states.length === 1 && window.states[0][0] === "current" && performance.now() > 7500`)
	if n := asked.Load(); n != 1 {
		t.Fatalf("%d connections while it beats", n)
	}
	silent.Store(true)
	from := browser.Eval[float64](p, "performance.now()")
	p.Until(`window.states[1]?.[0] === "old"`)
	if after := browser.Eval[float64](p, "performance.now()") - from; after > 5500 {
		t.Errorf("old after %.0f ms of silence", after)
	}
	silent.Store(false)
	p.Until(`window.states[2]?.[0] === "current"`)
	if n := asked.Load(); n < 2 {
		t.Error("it did not connect again")
	}
}
