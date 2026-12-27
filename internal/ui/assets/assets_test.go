// SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package assets

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/peker-cloud/aztarn/internal/i18n"
)

// Requirements: 005/FR-001
func TestFingerprint(t *testing.T) {
	files := func() map[string][]byte { return map[string][]byte{"a.js": []byte("1"), "b.css": []byte("2")} }
	first := newSet(files()).hash
	if len(first) != 16 || newSet(files()).hash != first {
		t.Fatalf("not stable: %q", first)
	}
	for name, change := range map[string]func(map[string][]byte){
		"content":  func(m map[string][]byte) { m["b.css"] = []byte("3") },
		"name":     func(m map[string][]byte) { m["c.css"] = m["b.css"]; delete(m, "b.css") },
		"another":  func(m map[string][]byte) { m["c.js"] = nil },
		"boundary": func(m map[string][]byte) { m["a.js"], m["b.css"] = []byte("12"), nil },
	} {
		m := files()
		change(m)
		if newSet(m).hash == first {
			t.Errorf("%s: the same fingerprint", name)
		}
	}
}

// Requirements: 005/FR-001, 005/FR-019
func TestServe(t *testing.T) {
	s := served()
	for name, f := range s.files {
		if f.kind == "" {
			t.Errorf("%s has no type", name)
		}
		for _, compressed := range []bool{false, true} {
			w := httptest.NewRecorder()
			Serve(w, Hash(), name, compressed)
			body, h := w.Body.Bytes(), w.Header()
			if compressed {
				r, err := gzip.NewReader(bytes.NewReader(body))
				if err != nil || h.Get("Content-Encoding") != "gzip" {
					t.Fatal(name, err)
				}
				if body, err = io.ReadAll(r); err != nil {
					t.Fatal(name, err)
				}
			}
			if w.Code != 200 || !bytes.Equal(body, f.body) || h.Get("Cache-Control") != "public, max-age=31536000, immutable" || h.Get("Content-Type") != f.kind || h.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%s: %d %v", name, w.Code, h)
			}
		}
		if first, second := f.gzip(), f.gzip(); &first[0] != &second[0] {
			t.Errorf("%s is compressed twice", name)
		}
	}
	for _, x := range [][2]string{{"0123456789abcdef", "app.css"}, {Hash(), "other.js"}, {Hash(), "../assets.go"}, {"", "app.css"}} {
		w := httptest.NewRecorder()
		Serve(w, x[0], x[1], true)
		if w.Code != 404 || w.Header().Get("Cache-Control") != "no-store" || w.Body.Len() != 0 {
			t.Errorf("%v: %d", x, w.Code)
		}
	}
}

// Nothing is loaded from another server, and a script has no way to write
// markup or run a text.
//
// Requirements: 005/FR-001, 005/FR-004
func TestContents(t *testing.T) {
	other := regexp.MustCompile(`(?i)(https?:)?//[a-z0-9-]+\.[a-z]`)
	written := regexp.MustCompile(`innerHTML|outerHTML|insertAdjacentHTML|document\.write|\beval\(|new Function|setAttribute\(\s*["'](on|style|href|src)|\.style\b|createContextualFragment|DOMParser|srcdoc`)
	imports := regexp.MustCompile(`(?:from |import ?\(?)["']([^"']+)["']`)
	for name, f := range served().files {
		text := strings.ReplaceAll(string(f.body), "http://www.w3.org/2000/svg", "")
		if m := other.FindString(text); m != "" {
			t.Errorf("%s names another server: %s", name, m)
		}
		if strings.Contains(text, "@import") || strings.Contains(text, "url(") && !strings.HasSuffix(name, ".svg") {
			t.Errorf("%s loads a file by itself", name)
		}
		if !strings.HasSuffix(name, ".js") {
			continue
		}
		if m := written.FindString(text); m != "" {
			t.Errorf("%s uses %s", name, m)
		}
		for _, m := range imports.FindAllStringSubmatch(text, -1) {
			if _, ok := served().files[strings.TrimPrefix(m[1], "./")]; !ok || !strings.HasPrefix(m[1], "./") {
				t.Errorf("%s imports %s", name, m[1])
			}
		}
	}
}

// Requirements: 005/FR-005
func TestTexts(t *testing.T) {
	for _, lang := range i18n.Languages {
		s, ok := strings.CutPrefix(string(served().files["text-"+lang+".js"].body), "export default ")
		m := map[string]string{}
		if err := json.Unmarshal([]byte(strings.TrimSuffix(s, ";\n")), &m); !ok || err != nil {
			t.Fatal(lang, err)
		}
		for key, text := range m {
			if !strings.HasPrefix(key, "ui.js.") || text == "" || strings.Contains(text, "%") {
				t.Errorf("%s: %s: %q", lang, key, text)
			}
		}
		if len(m) < 3 {
			t.Errorf("%s: only %d texts", lang, len(m))
		}
	}
}

// The pictures of the brand are those of assets/brand.
//
// Requirements: 005/FR-008
func TestBrand(t *testing.T) {
	for _, name := range []string{"favicon.svg", "aztarn-icon.svg", "aztarn-mark.svg"} {
		want, err := os.ReadFile("../../../assets/brand/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(served().files[name].body, want) {
			t.Errorf("%s is another one: copy it from assets/brand", name)
		}
	}
}

// budget leaves the rest of the 300 KB of a page for its HTML.
const budget = 200 << 10

// Requirements: 005/FR-019
func TestWeight(t *testing.T) {
	total := 0
	var sizes []string
	for name, f := range served().files {
		if strings.HasPrefix(name, "text-") && name != "text-es.js" { // a page has one language
			continue
		}
		total += len(f.gzip())
		sizes = append(sizes, name)
	}
	slices.Sort(sizes)
	t.Logf("%d bytes compressed: %v", total, sizes)
	if total > budget {
		t.Errorf("all files are %d bytes compressed, more than %d", total, budget)
	}
}
