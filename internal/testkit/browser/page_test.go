// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build e2e

package browser

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chromedp/chromedp/kb"
)

func TestMain(m *testing.M) { Main(m) }

// site serves pages with the content policy of the UI.
func site(t *testing.T, pages map[string]string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; img-src 'self'; form-action 'self'")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript")
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

// The harness sees everything that a page of the UI must never do.
//
// Requirements: 012/FR-001, 005/FR-004
func TestPageReportsTrouble(t *testing.T) {
	const head = `<!doctype html><html lang="en"><title>x</title>`
	url := site(t, map[string]string{
		"/dialog": head + `<script src="/dialog.js"></script>`, "/dialog.js": `alert("ran")`,
		"/error": head + `<script src="/error.js"></script>`, "/error.js": `null.x`,
		"/console": head + `<script src="/console.js"></script>`, "/console.js": `console.error("said")`,
		"/inline": head + `<script>window.ran = 1</script>`,
		"/style":  head + `<p style="color: red">x</p>`,
		"/other":  head + `<img src="http://other.example.com/x.png" alt="">`,
		"/clean":  head + `<p>x</p><script src="/clean.js"></script>`, "/clean.js": `document.title = "ran"`,
	})
	for path, want := range map[string]string{
		"/dialog": "opened a dialog: ran", "/error": "uncaught error", "/console": "said", "/inline": "Content Security Policy",
		"/style": "Content Security Policy", "/other": "Content Security Policy", "/clean": "",
	} {
		p := Open(t, Options{})
		p.Go(url + path)
		p.Until(`document.readyState === "complete"`)
		if path == "/clean" {
			p.Until(`document.title === "ran"`)
		}
		got := strings.Join(p.Trouble(), "\n")
		if want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

// Requirements: 012/FR-001
func TestPageOptionsAndSteps(t *testing.T) {
	url := site(t, map[string]string{
		"/":  `<!doctype html><html lang="en"><title>x</title><form action="/2"><label>Q <input name="q"></label><button>Go</button></form><noscript>none</noscript><script src="/a.js"></script>`,
		"/2": `<!doctype html><html lang="en"><title>two</title><h1>Two</h1>`, "/a.js": `document.documentElement.dataset.ran = "1"`,
	})
	p := Open(t, Options{Lang: "es", Dark: true, Width: 1024, Zone: "America/Argentina/Buenos_Aires", Calm: true})
	p.Go(url + "/")
	got := Eval[[]string](p, `[navigator.language, String(matchMedia("(prefers-color-scheme: dark)").matches), String(innerWidth),
		String(matchMedia("(prefers-reduced-motion: reduce)").matches), Intl.DateTimeFormat().resolvedOptions().timeZone, String(document.documentElement.dataset.ran)]`)
	if want := []string{"es", "true", "1024", "true", "America/Buenos_Aires", "1"}; !slices.Equal(got, want) && got[4] != "America/Argentina/Buenos_Aires" {
		t.Errorf("%q, want %q", got, want)
	}
	p.Type("input", "to:5550002")
	p.Press(kb.Enter)
	p.Until(`document.title === "two"`)
	if p.Text("h1") != "Two" || !strings.HasSuffix(p.URL(), "/2?q=to%3A5550002") {
		t.Errorf("%s: %s", p.URL(), p.Text("h1"))
	}

	p = Open(t, Options{NoScript: true})
	p.Go(url + "/")
	if Eval[string](p, `String(document.documentElement.dataset.ran)`) != "undefined" {
		t.Error("a script of the page ran")
	}
	p.Follow("button")
	if p.Text("h1") != "Two" {
		t.Error("no form without JavaScript")
	}
}

// Requirements: 005/FR-006
func TestAxe(t *testing.T) {
	url := site(t, map[string]string{
		"/ok":  `<!doctype html><html lang="en"><title>x</title><main><h1>Calls</h1><label>Q <input></label></main>`,
		"/not": `<!doctype html><html lang="en"><title>x</title><main><h1>Calls</h1><input><button></button></main>`,
	})
	p := Open(t, Options{})
	p.Go(url + "/ok")
	Accessible(t, p)
	p.Go(url + "/not")
	var rules []string
	for _, v := range p.Violations() {
		rules = append(rules, v.Rule)
	}
	if !slices.Contains(rules, "label") || !slices.Contains(rules, "button-name") {
		t.Errorf("rules that failed: %q", rules)
	}
}

// Requirements: 012/FR-015
func TestImageWithoutAddresses(t *testing.T) {
	im := image.NewGray(image.Rect(0, 0, 64, 1))
	copy(im.Pix, "person@example.com") // without compression the pixels are in the file as they are
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&b, im); err != nil || !address.Match(b.Bytes()) {
		t.Fatalf("not an image with an address: %v", err)
	}
	got, err := plain(b.Bytes())
	if err != nil || address.Match(got) {
		t.Fatalf("%q %v", got, err)
	}
	again, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	for x := range 64 {
		if again.At(x, 0) != im.At(x, 0) {
			t.Fatalf("pixel %d changed", x)
		}
	}
	if same, err := plain(got); err != nil || !bytes.Equal(same, got) {
		t.Errorf("a plain image changed: %v", err)
	}
}
